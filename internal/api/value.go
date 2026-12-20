// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"net/http"
	"sort"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

type valueItem struct {
	Model            string  `json:"model"`
	ModelID          string  `json:"model_id"` // "" when the model no longer exists
	RefLabel         string  `json:"ref_label"`
	RefInputPrice    float64 `json:"ref_input_price"`
	RefOutputPrice   float64 `json:"ref_output_price"`
	Requests         int64   `json:"requests"`
	PromptTokens     int64   `json:"prompt_tokens"`
	CompletionTokens int64   `json:"completion_tokens"`
	EquivalentCost   float64 `json:"equivalent_cost"`
	Priced           bool    `json:"priced"`
}

type valuePoint struct {
	Day            string   `json:"day"`
	EquivalentCost float64  `json:"equivalent_cost"`
	OperatingCost  *float64 `json:"operating_cost"`
}

type operatingCost struct {
	Total            float64 `json:"total"`
	MonthlyFixedCost float64 `json:"monthly_fixed_cost"`
	Configured       bool    `json:"configured"`
}

// usageValue: GET /api/usage/value. What the usage in [from, to] would have
// cost at each model's reference (public cloud) price, and, for callers who
// see every project and no project filter, the local operating cost (the
// fixed monthly cost prorated per day) and the net savings. Reference prices are applied at query time.
func (s *Server) usageValue(w http.ResponseWriter, r *http.Request) {
	from, to, _, project, ok := usageParams(w, r)
	if !ok {
		return
	}
	sc, ok := s.scopeOr500(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	rows, err := s.Store.GetUsageTrend(ctx, from, to, "model", project, sc.ids())
	if err != nil {
		internalError(w, err)
		return
	}
	models, err := s.Store.ListModels(ctx)
	if err != nil {
		internalError(w, err)
		return
	}
	byName := map[string]*store.Model{}
	for _, m := range models {
		for _, n := range m.LogNames() {
			byName[n] = m
		}
	}

	items := map[string]*valueItem{}
	perDay := map[string]float64{}
	var equivalent, charged float64
	var pricedTokens, unpricedTokens int64
	for _, row := range rows {
		m := byName[row.ID]
		key := "log:" + row.ID
		it := &valueItem{Model: row.ID}
		if m != nil {
			key = m.ID
			it = &valueItem{Model: m.Name, ModelID: m.ID, RefLabel: m.RefLabel, RefInputPrice: m.RefInputPrice,
				RefOutputPrice: m.RefOutputPrice, Priced: m.RefInputPrice > 0 || m.RefOutputPrice > 0}
		}
		if prev := items[key]; prev != nil {
			it = prev
		} else {
			items[key] = it
		}
		cost := (float64(row.PromptTokens)*it.RefInputPrice + float64(row.CompletionTokens)*it.RefOutputPrice) / 1e6
		it.Requests += row.Requests
		it.PromptTokens += row.PromptTokens
		it.CompletionTokens += row.CompletionTokens
		it.EquivalentCost += cost
		perDay[row.Day] += cost
		equivalent += cost
		charged += row.Cost
		if it.Priced {
			pricedTokens += row.PromptTokens + row.CompletionTokens
		} else {
			unpricedTokens += row.PromptTokens + row.CompletionTokens
		}
	}
	list := make([]*valueItem, 0, len(items))
	for _, it := range items {
		list = append(list, it)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].EquivalentCost != list[j].EquivalentCost {
			return list[i].EquivalentCost > list[j].EquivalentCost
		}
		return list[i].PromptTokens+list[i].CompletionTokens > list[j].PromptTokens+list[j].CompletionTokens
	})

	// Operating cost is infrastructure-wide; it cannot be apportioned to
	// one project, so it is only reported for the whole installation.
	var op *operatingCost
	daily := map[string]float64{}
	if sc.all && project == "" {
		cfg := s.SystemSettings().Cost
		first, err := s.Store.FirstUsageDay(ctx)
		if err != nil {
			internalError(w, err)
			return
		}
		op = &operatingCost{MonthlyFixedCost: cfg.MonthlyFixedCost, Configured: cfg.MonthlyFixedCost > 0}
		today := time.Now().Local().Format("2006-01-02")
		for _, day := range daysIn(from, to) {
			cost := 0.0
			if cfg.MonthlyFixedCost > 0 && first != "" && day >= first && day <= today {
				d, _ := time.Parse("2006-01-02", day)
				cost = cfg.MonthlyFixedCost / float64(daysInMonth(d))
			}
			daily[day] = cost
			op.Total += cost
		}
	}

	series := []valuePoint{}
	for _, day := range daysIn(from, to) {
		p := valuePoint{Day: day, EquivalentCost: perDay[day]}
		if op != nil {
			c := daily[day]
			p.OperatingCost = &c
		}
		series = append(series, p)
	}
	resp := map[string]any{"from": from, "to": to, "equivalent_cost": equivalent, "charged_cost": charged,
		"priced_tokens": pricedTokens, "unpriced_tokens": unpricedTokens, "items": list, "series": series,
		"operating": op, "net_savings": nil}
	if op != nil {
		resp["net_savings"] = equivalent - op.Total
	}
	writeJSON(w, http.StatusOK, resp)
}

// daysIn lists the local dates from..to (YYYY-MM-DD, inclusive).
func daysIn(from, to string) []string {
	f, err1 := time.Parse("2006-01-02", from)
	t, err2 := time.Parse("2006-01-02", to)
	out := []string{}
	if err1 != nil || err2 != nil {
		return out
	}
	for d := f; !d.After(t) && len(out) <= 367; d = d.AddDate(0, 0, 1) {
		out = append(out, d.Format("2006-01-02"))
	}
	return out
}

func daysInMonth(d time.Time) int {
	return time.Date(d.Year(), d.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
}
