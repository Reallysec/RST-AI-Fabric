// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/gateway"
	"github.com/reallysec/rst-ai-fabric/internal/gateway/adapter"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

const maskedSecret = "****"

// keepSecretFor reports whether a stored secret may stand in for the masked
// placeholder: only for the endpoint it was entered for, so a test or save
// pointed at another host cannot carry it there.
func keepSecretFor(stored, oldEndpoint, newEndpoint string) bool {
	return stored == "" || oldEndpoint == newEndpoint
}

type upstreamInput struct {
	ID            string  `json:"id"`
	URL           string  `json:"url"`
	UpstreamModel string  `json:"upstream_model"`
	APIKey        *string `json:"api_key"`
	Weight        *int    `json:"weight"`
	Enabled       *bool   `json:"enabled"`
	Provider      *string `json:"provider"`
}

type modelInput struct {
	Name               *string         `json:"name"`
	Enabled            *bool           `json:"enabled"`
	InputPrice         *float64        `json:"input_price"`
	OutputPrice        *float64        `json:"output_price"`
	MaxConcurrency     *int            `json:"max_concurrency"`
	PriorityScheduling *bool           `json:"priority_scheduling"`
	Aliases            []string        `json:"aliases"`
	FallbackModels     []string        `json:"fallback_models"`
	FallbackModel      *string         `json:"fallback_model"` // legacy single fallback; used when fallback_models is absent
	ContextWindow      *int            `json:"context_window"`
	LongContextModel   *string         `json:"long_context_model"`
	RefInputPrice      *float64        `json:"ref_input_price"`
	RefOutputPrice     *float64        `json:"ref_output_price"`
	RefLabel           *string         `json:"ref_label"`
	Thinking           *string         `json:"thinking"`
	MaxTokensCap       *int            `json:"max_tokens_cap"`
	BlockImage         *bool           `json:"block_image"`
	BlockAudio         *bool           `json:"block_audio"`
	RequestPrice       *float64        `json:"request_price"`
	Upstreams          []upstreamInput `json:"upstreams"`
	cacheInput                         // response cache (cache.go)
}

func (in *modelInput) apply(m *store.Model) string {
	if in.Name != nil {
		m.Name = strings.TrimSpace(*in.Name)
	}
	if in.Enabled != nil {
		m.Enabled = *in.Enabled
	}
	if in.InputPrice != nil {
		m.InputPrice = *in.InputPrice
	}
	if in.OutputPrice != nil {
		m.OutputPrice = *in.OutputPrice
	}
	if in.MaxConcurrency != nil {
		m.MaxConcurrency = *in.MaxConcurrency
	}
	if in.PriorityScheduling != nil {
		m.PriorityScheduling = *in.PriorityScheduling
	}
	switch {
	case in.FallbackModels != nil:
		m.FallbackModels = uniqueNames(in.FallbackModels)
	case in.FallbackModel != nil:
		m.FallbackModels = uniqueNames([]string{*in.FallbackModel})
	}
	if in.ContextWindow != nil {
		m.ContextWindow = *in.ContextWindow
	}
	if in.LongContextModel != nil {
		m.LongContextModel = strings.TrimSpace(*in.LongContextModel)
	}
	if in.RefInputPrice != nil {
		m.RefInputPrice = *in.RefInputPrice
	}
	if in.RefOutputPrice != nil {
		m.RefOutputPrice = *in.RefOutputPrice
	}
	if in.RefLabel != nil {
		m.RefLabel = strings.TrimSpace(*in.RefLabel)
	}
	if in.Thinking != nil {
		m.Thinking = strings.TrimSpace(*in.Thinking)
	}
	if in.MaxTokensCap != nil {
		m.MaxTokensCap = *in.MaxTokensCap
	}
	if in.BlockImage != nil {
		m.BlockImage = *in.BlockImage
	}
	if in.BlockAudio != nil {
		m.BlockAudio = *in.BlockAudio
	}
	if in.RequestPrice != nil {
		m.RequestPrice = *in.RequestPrice
	}
	if in.Aliases != nil {
		m.Aliases = []string{}
		seen := map[string]bool{}
		for _, a := range in.Aliases {
			if a = strings.TrimSpace(a); a != "" && !seen[a] && a != m.Name {
				seen[a] = true
				m.Aliases = append(m.Aliases, a)
			}
		}
	}
	if in.Upstreams != nil {
		old := map[string]store.Upstream{}
		for _, u := range m.Upstreams {
			old[u.ID] = u
		}
		ups := []store.Upstream{}
		for i, ui := range in.Upstreams {
			u := store.Upstream{ID: ui.ID, URL: strings.TrimRight(strings.TrimSpace(ui.URL), "/"),
				UpstreamModel: strings.TrimSpace(ui.UpstreamModel), Weight: 1, Enabled: true}
			prev, existed := old[ui.ID]
			if !existed {
				u.ID = newID("ups_")
			}
			switch {
			case ui.APIKey == nil || *ui.APIKey == maskedSecret:
				if !keepSecretFor(prev.APIKey, prev.URL, u.URL) {
					return fmt.Sprintf("第 %d 个上游地址已更改，请重新输入 API Key", i+1)
				}
				u.APIKey = prev.APIKey // keep (empty for new rows)
			default:
				u.APIKey = *ui.APIKey
			}
			if ui.Weight != nil {
				u.Weight = *ui.Weight
			}
			if ui.Enabled != nil {
				u.Enabled = *ui.Enabled
			}
			u.Provider, u.AutoState = adapter.Normalize(prev.Provider), prev.AutoState
			if ui.Provider != nil {
				u.Provider = adapter.Normalize(strings.TrimSpace(*ui.Provider))
			}
			p, err := url.Parse(u.URL)
			switch {
			case err != nil || (p.Scheme != "http" && p.Scheme != "https") || p.Host == "":
				return fmt.Sprintf("第 %d 个上游地址必须是 http(s) URL，例如 http://10.0.0.5:8000/v1", i+1)
			case !adapter.Valid(u.Provider):
				return fmt.Sprintf("第 %d 个上游的接入类型无效，可选 openai、azure、anthropic、gemini、bedrock", i+1)
			case u.Provider == adapter.Bedrock && adapter.BedrockRegionMissing(u.URL, u.APIKey):
				return fmt.Sprintf("第 %d 个上游使用 IAM 访问密钥时，地址必须包含区域，例如 https://bedrock-runtime.us-east-1.amazonaws.com", i+1)
			case u.UpstreamModel == "":
				return fmt.Sprintf("第 %d 个上游缺少模型名（vLLM served-model-name）", i+1)
			case u.Weight < 1 || u.Weight > 100:
				return fmt.Sprintf("第 %d 个上游权重需在 1–100 之间", i+1)
			}
			ups = append(ups, u)
		}
		m.Upstreams = ups
	}
	if msg := in.cacheInput.apply(m); msg != "" {
		return msg
	}
	own := func(n string) bool { return n == m.Name || slices.Contains(m.Aliases, n) }
	switch {
	case m.Name == "" || charsExceeds(m.Name, 200):
		return "模型名不能为空且不超过 200 字符"
	case len(m.Upstreams) == 0:
		return "至少配置一个上游"
	case len(m.Upstreams) > 64:
		return "上游最多 64 个"
	case m.InputPrice < 0 || m.OutputPrice < 0 || m.RequestPrice < 0:
		return "价格不能为负数"
	case m.RefInputPrice < 0 || m.RefOutputPrice < 0:
		return "参考价格不能为负数"
	case len([]rune(m.RefLabel)) > 100:
		return "对标说明不超过 100 个字符"
	case m.MaxConcurrency < 0:
		return "并发上限不能为负数"
	case m.Thinking != "" && m.Thinking != "off" && m.Thinking != "on":
		return "思考模式只能是空（跟随请求）、off 或 on"
	case m.MaxTokensCap < 0:
		return "单次输出上限不能为负数"
	case len(m.FallbackModels) > gateway.MaxFallbackModels:
		return fmt.Sprintf("降级模型最多 %d 个", gateway.MaxFallbackModels)
	case slices.ContainsFunc(m.FallbackModels, own):
		return "降级模型不能是自己"
	case m.ContextWindow < 0 || m.ContextWindow > maxContextWindow:
		return "上下文长度超出范围（0–100000000）"
	case m.LongContextModel != "" && own(m.LongContextModel):
		return "超长转向模型不能是自己"
	}
	return ""
}

// maxContextWindow bounds context_window (tokens) to catch typos.
const maxContextWindow = 100_000_000

// uniqueNames trims names and drops blanks and duplicates, keeping order.
func uniqueNames(in []string) []string {
	out := []string{}
	for _, n := range in {
		if n = strings.TrimSpace(n); n != "" && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

// validateCatalog checks names/aliases are unique across models, the fallback
// and long-context models exist.
func (s *Server) validateCatalog(ctx context.Context, candidate *store.Model) (string, error) {
	list, err := s.Store.ListModels(ctx)
	if err != nil {
		return "", err
	}
	taken := map[string]string{}
	others := []*store.Model{}
	for _, m := range list {
		if m.ID != candidate.ID {
			others = append(others, m)
		}
	}
	for _, m := range append(others, candidate) {
		for _, n := range append([]string{m.Name}, m.Aliases...) {
			if owner, dup := taken[n]; dup && owner != m.ID {
				return fmt.Sprintf("名称或别名 %q 已被其他模型使用", n), nil
			}
			taken[n] = m.ID
		}
	}
	exists := func(n string) bool { owner, ok := taken[n]; return ok && owner != candidate.ID }
	for _, n := range candidate.FallbackModels {
		if !exists(n) {
			return fmt.Sprintf("降级模型 %q 不存在", n), nil
		}
	}
	if n := candidate.LongContextModel; n != "" && !exists(n) {
		return fmt.Sprintf("超长转向模型 %q 不存在", n), nil
	}
	return "", nil
}

// present masks secrets and adds live upstream status.
func (s *Server) present(m *store.Model) *store.Model {
	c := *m
	c.Upstreams = make([]store.Upstream, len(m.Upstreams))
	now := time.Now()
	for i, u := range m.Upstreams {
		if u.APIKey != "" {
			u.APIKey = maskedSecret
		}
		u.Healthy, u.Inflight = s.Gateway.Balancer.Status(u.ID, now)
		if st, ok := s.Gateway.Balancer.Stats(u.ID, now); ok {
			u.Engine = &store.EngineInfo{Running: st.Running, Waiting: st.Waiting, KVCacheUsage: st.KVCache}
		}
		c.Upstreams[i] = u
	}
	return &c
}

// withoutURLSecrets drops the login and the query of m's upstream addresses,
// where some servers take a token. Only administrators see them.
func withoutURLSecrets(m *store.Model) *store.Model {
	c := *m
	c.Upstreams = slices.Clone(m.Upstreams)
	for i := range c.Upstreams {
		if u, err := url.Parse(c.Upstreams[i].URL); err == nil {
			u.User, u.RawQuery = nil, ""
			c.Upstreams[i].URL = u.String()
		}
	}
	return &c
}

func (s *Server) listModels(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.ListModels(r.Context())
	if err != nil {
		internalError(w, err)
		return
	}
	for i, m := range list {
		list[i] = s.present(m)
	}
	if hidesInfrastructure(currentUser(r)) {
		for _, m := range list {
			m.Upstreams = []store.Upstream{}
		}
	} else if currentUser(r).Role != "admin" {
		for i, m := range list {
			list[i] = withoutURLSecrets(m)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": list})
}

func (s *Server) saveModel(w http.ResponseWriter, r *http.Request, m *store.Model, in *modelInput, create bool) {
	if msg := in.apply(m); msg != "" {
		writeError(w, http.StatusBadRequest, "invalid", msg)
		return
	}
	msg, err := s.validateCatalog(r.Context(), m)
	if err != nil {
		internalError(w, err)
		return
	}
	if msg != "" {
		writeError(w, http.StatusBadRequest, "invalid", msg)
		return
	}
	action, status := "model.update", http.StatusOK
	if create {
		err, action, status = s.Store.CreateModel(r.Context(), m), "model.create", http.StatusCreated
	} else {
		err = s.Store.UpdateModel(r.Context(), m)
	}
	if err != nil {
		storeError(w, err)
		return
	}
	s.Catalog.Invalidate()
	s.Gateway.Cache.PurgeModel(m.ID)
	out := s.present(m)
	s.audit(r, action, "model", m.ID, withoutURLSecrets(out))
	writeJSON(w, status, map[string]any{"model": out})
}

func (s *Server) createModel(w http.ResponseWriter, r *http.Request) {
	var in modelInput
	if !decode(w, r, &in) {
		return
	}
	s.saveModel(w, r, &store.Model{ID: newID("mdl_"), Enabled: true, Aliases: []string{}}, &in, true)
}

func (s *Server) updateModel(w http.ResponseWriter, r *http.Request) {
	var in modelInput
	if !decode(w, r, &in) {
		return
	}
	m, err := s.Store.GetModel(r.Context(), r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	s.saveModel(w, r, m, &in, false)
}

func (s *Server) deleteModel(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.Store.DeleteModel(r.Context(), id); err != nil {
		storeError(w, err)
		return
	}
	s.Catalog.Invalidate()
	s.Gateway.Cache.PurgeModel(id)
	s.audit(r, "model.delete", "model", id, nil)
	w.WriteHeader(http.StatusNoContent)
}

type testResult struct {
	UpstreamID string  `json:"upstream_id"`
	URL        string  `json:"url"`
	OK         bool    `json:"ok"`
	LatencyMS  int64   `json:"latency_ms"`
	Error      *string `json:"error,omitempty"`
	// MaxModelLen is vLLM's max_model_len for the served model (a context_window suggestion), 0 = not reported.
	MaxModelLen int `json:"max_model_len,omitempty"`
}

// maxModelLen reads max_model_len for model from a vLLM GET /models body.
func maxModelLen(body []byte, model string) int {
	var list struct {
		Data []struct {
			ID          string `json:"id"`
			MaxModelLen int    `json:"max_model_len"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &list) != nil {
		return 0
	}
	for _, d := range list.Data {
		if d.ID == model {
			return d.MaxModelLen
		}
	}
	return 0
}

// testModel probes every upstream (provider-aware, see adapter.TestRequest)
// and checks the served name.
func (s *Server) testModel(w http.ResponseWriter, r *http.Request) {
	m, err := s.Store.GetModel(r.Context(), r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	m.Upstreams = slices.DeleteFunc(m.Upstreams, store.Upstream.Parked) // stopped by autoscaling: nothing to test
	results := make([]testResult, len(m.Upstreams))
	done := make(chan struct{})
	for i, u := range m.Upstreams {
		go func(i int, u store.Upstream) {
			defer func() { done <- struct{}{} }()
			res := testResult{UpstreamID: u.ID, URL: u.URL}
			fail := func(msg string) { res.Error = &msg }
			ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
			defer cancel()
			req, err := adapter.TestRequest(ctx, adapter.Upstream{Provider: u.Provider, URL: u.URL, APIKey: u.APIKey, Model: u.UpstreamModel})
			if err != nil {
				fail(err.Error())
				results[i] = res
				return
			}
			start := time.Now()
			resp, err := upstreamClient.Do(req)
			res.LatencyMS = time.Since(start).Milliseconds()
			switch {
			case err != nil:
				fail(err.Error())
			case resp.StatusCode == http.StatusNotFound && servesMedia(ctx, u):
				res.OK = true // an image or audio server without a model list (media.go)
				s.Gateway.Balancer.MarkOK(u.ID)
			case resp.StatusCode != http.StatusOK:
				fail(fmt.Sprintf("上游返回 %d", resp.StatusCode))
			default:
				body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
				// Anthropic and Gemini probe the model itself (200 means it exists);
				// Azure lists base models, not deployments, so 200 is enough there.
				if adapter.IsCloud(u.Provider) || strings.Contains(string(body), `"`+u.UpstreamModel+`"`) {
					res.OK = true
					res.MaxModelLen = maxModelLen(body, u.UpstreamModel)
					s.Gateway.Balancer.MarkOK(u.ID)
				} else {
					fail("上游可达，但没有名为 " + u.UpstreamModel + " 的模型")
				}
			}
			if resp != nil {
				resp.Body.Close()
			}
			results[i] = res
		}(i, u)
	}
	for range m.Upstreams {
		<-done
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": results})
}
