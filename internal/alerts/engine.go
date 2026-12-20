// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package alerts

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/edition"
	"github.com/reallysec/rst-ai-fabric/internal/gateway"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

const settingRules = "alert_rules"

// Rules toggles the built-in alerts.
type Rules struct {
	BudgetWarnPercent   int     `json:"budget_warn_percent"`
	BudgetExhausted     bool    `json:"budget_exhausted"`
	UpstreamDown        bool    `json:"upstream_down"`
	LicenseExpiringDays int     `json:"license_expiring_days"`
	LicenseInvalid      bool    `json:"license_invalid"`
	NodeOffline         bool    `json:"node_offline"`     // GPU node agent stopped reporting
	GPUTempCelsius      int     `json:"gpu_temp_celsius"` // alert when a GPU reaches this temperature; 0 = off
	BalanceLowCNY       float64 `json:"balance_low_cny"`  // prepaid balance warning threshold in CNY; 0 = off
	BatchEnded          bool    `json:"batch_ended"`      // a batch completed, failed or expired
	StandbyOffline      bool    `json:"standby_offline"`  // active/standby pair without a standby
}

func DefaultRules() Rules {
	return Rules{BudgetWarnPercent: 80, BudgetExhausted: true, UpstreamDown: true, LicenseExpiringDays: 15, LicenseInvalid: true,
		NodeOffline: true, GPUTempCelsius: 85, BalanceLowCNY: 100, StandbyOffline: true}
}

// Engine evaluates rules every minute and delivers deduplicated alerts.
type Engine struct {
	Store   *store.Store
	Gateway *gateway.Gateway
	License edition.License
	SMTP    func() SMTP
	// Checks are further rules (ee/ha), evaluated with the others. Set before Run.
	Checks []func(ctx context.Context, rules Rules, now time.Time)

	mu       sync.Mutex
	upHealth map[string]bool // upstream id -> last seen healthy
	downAt   map[string]time.Time
	nodeUp   map[string]bool // node id -> last seen online
}

func NewEngine(s *store.Store, g *gateway.Gateway, lic edition.License, smtpCfg func() SMTP) *Engine {
	return &Engine{Store: s, Gateway: g, License: lic, SMTP: smtpCfg, upHealth: map[string]bool{}, downAt: map[string]time.Time{}, nodeUp: map[string]bool{}}
}

func (e *Engine) Rules(ctx context.Context) (Rules, error) {
	r := DefaultRules()
	err := e.Store.GetSetting(ctx, settingRules, &r)
	return r, err
}

func (e *Engine) SaveRules(ctx context.Context, r Rules) error {
	return e.Store.PutSetting(ctx, settingRules, r)
}

func (e *Engine) Run(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			e.evaluate(ctx, time.Now())
		}
	}
}

func (e *Engine) evaluate(ctx context.Context, now time.Time) {
	rules, err := e.Rules(ctx)
	if err != nil {
		slog.Error("alert rules", "err", err)
		return
	}
	e.checkUpstreams(ctx, rules, now)
	if rules.BudgetWarnPercent > 0 || rules.BudgetExhausted {
		e.checkBudgets(ctx, rules, now)
	}
	e.checkLicense(ctx, rules, now)
	e.checkNodes(ctx, rules, now)
	e.checkBalances(ctx, rules, now)
	for _, check := range e.Checks {
		check(ctx, rules, now)
	}
	e.checkBatches(ctx, rules, now) // last: the only one that can have many messages that are not urgent
}

func (e *Engine) checkBudgets(ctx context.Context, rules Rules, now time.Time) {
	per := store.PeriodAt(now)
	list, err := e.Store.BudgetedUsage(ctx, per)
	if err != nil {
		slog.Error("alert budgets", "err", err)
		return
	}
	kindName := map[string]string{"project": "项目", "key": "API Key"}
	for _, b := range list {
		for _, p := range []struct {
			label, period string
			budget, used  int64
		}{{"今日", per.Today, b.DailyBudget, b.TokensToday}, {"本月", per.MonthStart[:7], b.MonthlyBudget, b.TokensThisMonth}} {
			if p.budget <= 0 {
				continue
			}
			pct := int(p.used * 100 / p.budget)
			who := fmt.Sprintf("%s「%s」", kindName[b.Kind], b.Name)
			switch {
			case pct >= 100 && rules.BudgetExhausted:
				e.Fire(ctx, "budget_exhausted", fmt.Sprintf("budget_exhausted:%s:%s:%s", b.Kind, b.ID, p.period),
					who+p.label+"Token 预算已用尽",
					fmt.Sprintf("%s%s已使用 %d / %d Token（%d%%），后续请求将被拒绝。", who, p.label, p.used, p.budget, pct), now)
			case rules.BudgetWarnPercent > 0 && pct >= rules.BudgetWarnPercent && pct < 100:
				e.Fire(ctx, "budget_warn", fmt.Sprintf("budget_warn:%s:%s:%s", b.Kind, b.ID, p.period),
					who+p.label+"Token 预算即将用尽",
					fmt.Sprintf("%s%s已使用 %d / %d Token（%d%%）。", who, p.label, p.used, p.budget, pct), now)
			}
		}
	}
}

func (e *Engine) checkUpstreams(ctx context.Context, rules Rules, now time.Time) {
	models, err := e.Gateway.Catalog.Models(ctx)
	if err != nil {
		return
	}
	type change struct {
		up              bool
		id, model, host string
		since           time.Time
	}
	var changes []change
	e.mu.Lock()
	for _, m := range models {
		for _, u := range m.Upstreams {
			if !u.Routable() { // disabled, or parked by autoscaling
				continue
			}
			healthy, _ := e.Gateway.Balancer.Status(u.ID, now)
			prev, seen := e.upHealth[u.ID]
			e.upHealth[u.ID] = healthy
			if !seen {
				prev = true
			}
			switch {
			case prev && !healthy:
				e.downAt[u.ID] = now
				changes = append(changes, change{false, u.ID, m.Name, gateway.UpstreamHost(u.URL), now})
			case !prev && healthy:
				changes = append(changes, change{true, u.ID, m.Name, gateway.UpstreamHost(u.URL), e.downAt[u.ID]})
				delete(e.downAt, u.ID)
			}
		}
	}
	e.mu.Unlock()
	if !rules.UpstreamDown {
		return
	}
	for _, c := range changes {
		if c.up {
			e.Fire(ctx, "upstream_up", fmt.Sprintf("upstream_up:%s:%d", c.id, now.Unix()),
				fmt.Sprintf("推理节点已恢复：%s", c.host),
				fmt.Sprintf("模型 %s 的上游 %s 已恢复服务（故障时长约 %s）。", c.model, c.host, now.Sub(c.since).Round(time.Minute)), now)
		} else {
			e.Fire(ctx, "upstream_down", fmt.Sprintf("upstream_down:%s:%d", c.id, now.Unix()),
				fmt.Sprintf("推理节点故障：%s", c.host),
				fmt.Sprintf("模型 %s 的上游 %s 连接失败，已暂时摘除，流量切换到其他节点。", c.model, c.host), now)
		}
	}
}

func (e *Engine) checkLicense(ctx context.Context, rules Rules, now time.Time) {
	st := e.License.Status()
	day := now.Format("2006-01-02")
	msg := ""
	if st.Message != nil {
		msg = *st.Message
	}
	switch st.State {
	case "invalid", "revoked", "expired", "grace":
		if rules.LicenseInvalid {
			title := map[string]string{"invalid": "License 已失效", "revoked": "License 已被吊销", "expired": "License 已过期",
				"grace": "License 处于宽限期"}[st.State]
			e.Fire(ctx, "license_invalid", "license_invalid:"+st.State+":"+day, title,
				strings.TrimSpace(title+"。"+msg+" License 失效期间企业版功能停用，模型调用不受影响。"), now)
		}
	case "active":
		if rules.LicenseExpiringDays > 0 && st.DaysRemaining != nil && *st.DaysRemaining <= rules.LicenseExpiringDays {
			e.Fire(ctx, "license_expiring", "license_expiring:"+day, fmt.Sprintf("License 将在 %d 天后到期", *st.DaysRemaining),
				fmt.Sprintf("当前 License 将于 %s 到期，到期后企业版功能停用，模型调用不受影响。", deref(st.ExpiresAt)), now)
		}
	}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// Fire records the alert once per dedupe key and sends it to enabled channels.
func (e *Engine) Fire(ctx context.Context, kind, dedupeKey, title, body string, now time.Time) {
	id, err := e.Store.ClaimAlert(ctx, &store.AlertEvent{Kind: kind, DedupeKey: dedupeKey, Title: title, Message: body})
	if err != nil {
		slog.Error("alert claim", "err", err)
		return
	}
	if id == 0 {
		return // already sent
	}
	chans, err := e.Store.ListChannels(ctx)
	if err != nil {
		slog.Error("alert channels", "err", err)
		e.release(ctx, id)
		return
	}
	var names, errs []string
	for _, c := range chans {
		if !c.Enabled {
			continue
		}
		names = append(names, c.Name)
		if err := Send(ctx, c, Message{Kind: kind, Title: title, Body: body, Time: now}, e.SMTP()); err != nil {
			errs = append(errs, c.Name+": "+err.Error())
		}
	}
	var errMsg *string
	if len(errs) > 0 {
		s := strings.Join(errs, "; ")
		errMsg = &s
		slog.Warn("alert delivery failed", "kind", kind, "err", s)
	}
	if names == nil {
		names = []string{}
	}
	_ = e.Store.FinishAlert(ctx, id, names, errMsg)
	if deliveryFailed(names, errs) {
		e.release(ctx, id) // nobody got it: retry on the next evaluation
	}
}

// deliveryFailed reports whether every enabled channel failed.
func deliveryFailed(names, errs []string) bool { return len(names) > 0 && len(errs) == len(names) }

func (e *Engine) release(ctx context.Context, id int64) {
	if err := e.Store.ReleaseAlert(ctx, id); err != nil {
		slog.Error("alert release", "err", err)
	}
}

// Test sends a test message to one channel and records it in history.
func (e *Engine) Test(ctx context.Context, c *store.AlertChannel) error {
	now := time.Now()
	title, body := "告警渠道测试", fmt.Sprintf("这是来自 RST AI Fabric 的测试消息，渠道「%s」配置正确。", c.Name)
	id, _ := e.Store.ClaimAlert(ctx, &store.AlertEvent{Kind: "test", Title: title, Message: body})
	err := Send(ctx, c, Message{Kind: "test", Title: title, Body: body, Time: now}, e.SMTP())
	if id > 0 {
		var errMsg *string
		if err != nil {
			s := err.Error()
			errMsg = &s
		}
		_ = e.Store.FinishAlert(ctx, id, []string{c.Name}, errMsg)
	}
	return err
}

func (e *Engine) checkNodes(ctx context.Context, rules Rules, now time.Time) {
	nodes, err := e.Store.ListNodes(ctx)
	if err != nil {
		return
	}
	hour := now.Format("2006-01-02T15")
	for _, n := range nodes {
		e.mu.Lock()
		prev, seen := e.nodeUp[n.ID]
		e.nodeUp[n.ID] = n.Online
		e.mu.Unlock()
		if rules.NodeOffline && seen && prev && !n.Online {
			e.Fire(ctx, "node_offline", fmt.Sprintf("node_offline:%s:%d", n.ID, now.Unix()),
				fmt.Sprintf("GPU 节点离线：%s", n.Name),
				fmt.Sprintf("节点 %s（%s）超过 60 秒未上报，请检查服务器与 agent 进程。", n.Name, n.Hostname), now)
		}
		if rules.NodeOffline && seen && !prev && n.Online {
			e.Fire(ctx, "node_online", fmt.Sprintf("node_online:%s:%d", n.ID, now.Unix()),
				fmt.Sprintf("GPU 节点已恢复：%s", n.Name), fmt.Sprintf("节点 %s 恢复上报。", n.Name), now)
		}
		if rules.GPUTempCelsius > 0 && n.Online {
			for _, g := range n.Info.GPUs {
				if g.Temperature >= float64(rules.GPUTempCelsius) {
					// At most one alert per GPU per hour while it stays hot.
					e.Fire(ctx, "gpu_overheat", fmt.Sprintf("gpu_overheat:%s:%d:%s", n.ID, g.Index, hour),
						fmt.Sprintf("GPU 温度过高：%s GPU%d", n.Name, g.Index),
						fmt.Sprintf("节点 %s 的 GPU%d（%s）温度 %.0f°C，超过阈值 %d°C，请检查散热。", n.Name, g.Index, g.Name, g.Temperature, rules.GPUTempCelsius), now)
				}
			}
		}
	}
}

func (e *Engine) checkBalances(ctx context.Context, rules Rules, now time.Time) {
	if rules.BalanceLowCNY <= 0 || !e.Gateway.Prepaid() {
		return
	}
	bal, err := e.Store.Balances(ctx)
	if err != nil {
		return
	}
	projects, err := e.Store.ListProjects(ctx, store.PeriodAt(now), nil)
	if err != nil {
		return
	}
	day := now.Format("2006-01-02")
	for _, p := range projects {
		b, prepaid := bal[p.ID]
		if !prepaid {
			continue
		}
		switch {
		case b <= 0:
			e.Fire(ctx, "balance_exhausted", "balance_exhausted:"+p.ID+":"+day, fmt.Sprintf("项目「%s」余额已用尽", p.Name),
				fmt.Sprintf("项目「%s」预付费余额 %.2f 元，网关已拒绝该项目的调用，请充值。", p.Name, b), now)
		case b < rules.BalanceLowCNY:
			e.Fire(ctx, "balance_low", "balance_low:"+p.ID+":"+day, fmt.Sprintf("项目「%s」余额不足", p.Name),
				fmt.Sprintf("项目「%s」预付费余额 %.2f 元，低于提醒阈值 %.2f 元。", p.Name, b, rules.BalanceLowCNY), now)
		}
	}
}
