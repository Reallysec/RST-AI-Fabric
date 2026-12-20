// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"net/http"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// statsWindow maps range=24h|7d|30d to 24 hourly buckets, or 7/30 daily
// buckets ending today (calendar days, like the usage page). It starts on a
// whole bucket, so only the last one is unfinished. Until leaves a minute so
// logs written while the query runs still count.
func statsWindow(rng string, now time.Time) (store.StatsWindow, bool) {
	hour := time.Date(now.Year(), now.Month(), now.Day(), now.Hour(), 0, 0, 0, now.Location())
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	switch rng {
	case "", "24h":
		return store.StatsWindow{Since: hour.Add(-23 * time.Hour), Until: now.Add(time.Minute), Bucket: "hour", Step: "1 hour", Prev: 1}, true
	case "7d":
		return store.StatsWindow{Since: today.AddDate(0, 0, -6), Until: now.Add(time.Minute), Bucket: "day", Step: "1 day", Prev: 7}, true
	case "30d":
		return store.StatsWindow{Since: today.AddDate(0, 0, -29), Until: now.Add(time.Minute), Bucket: "day", Step: "1 day", Prev: 30}, true
	}
	return store.StatsWindow{}, false
}

func parseStatsWindow(w http.ResponseWriter, r *http.Request) (store.StatsWindow, bool) {
	win, ok := statsWindow(r.URL.Query().Get("range"), time.Now())
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid", "range 只能是 24h、7d 或 30d")
	}
	return win, ok
}

// previousWindow is the period before win, or false when log retention has
// already deleted part of it: a partial period would show a false rise.
func (s *Server) previousWindow(win store.StatsWindow) (store.StatsWindow, bool) {
	prev := win.Previous()
	days := s.RetentionDays()
	return prev, days <= 0 || !prev.Since.Before(time.Now().AddDate(0, 0, -days))
}

// keyStats: GET /api/keys/{id}/stats. Visible exactly when GET /api/keys
// would list the key; otherwise 404 so tenants cannot probe ids.
func (s *Server) keyStats(w http.ResponseWriter, r *http.Request) {
	win, ok := parseStatsWindow(w, r)
	if !ok {
		return
	}
	sc, ok := s.scopeOr500(w, r)
	if !ok {
		return
	}
	k, err := s.Store.GetKey(r.Context(), r.PathValue("id"), period())
	if err != nil {
		storeError(w, err)
		return
	}
	if !sc.sees(k.ProjectID) {
		writeError(w, http.StatusNotFound, "not_found", "记录不存在")
		return
	}
	st, err := s.Store.GetKeyStats(r.Context(), k.ID, win, sc.ids())
	if err != nil {
		internalError(w, err)
		return
	}
	out := map[string]any{"key": k, "totals": st.Totals, "series": st.Series, "top_models": st.TopModels}
	if prev, ok := s.previousWindow(win); ok {
		if out["previous"], err = s.Store.GetKeyPeriod(r.Context(), k.ID, prev, sc.ids()); err != nil {
			internalError(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// modelStats: GET /api/models/{id}/stats. Every signed-in user can see the
// model catalog; traffic is limited to the caller's projects and tenants get
// neither upstreams nor per-upstream traffic (same as GET /api/models).
func (s *Server) modelStats(w http.ResponseWriter, r *http.Request) {
	win, ok := parseStatsWindow(w, r)
	if !ok {
		return
	}
	sc, ok := s.scopeOr500(w, r)
	if !ok {
		return
	}
	m, err := s.Store.GetModel(r.Context(), r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	m = s.presentFor(sc.user, m)
	tenant := hidesInfrastructure(sc.user)
	st, err := s.Store.GetModelStats(r.Context(), m.LogNames(), win, sc.ids(), !tenant)
	if err != nil {
		internalError(w, err)
		return
	}
	out := map[string]any{"model": m, "totals": st.Totals, "series": st.Series,
		"upstreams": st.Upstreams, "top_keys": st.TopKeys}
	if prev, ok := s.previousWindow(win); ok {
		if out["previous"], err = s.Store.GetModelPeriod(r.Context(), m.LogNames(), prev, sc.ids()); err != nil {
			internalError(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// hidesInfrastructure: tenants see the models they can call, not upstreams;
// auditors review activity, not the infrastructure.
func hidesInfrastructure(u *store.User) bool { return u.Role == "member" || u.Role == "auditor" }

// presentFor is present() plus the member-facing upstream redaction of listModels.
func (s *Server) presentFor(u *store.User, m *store.Model) *store.Model {
	out := s.present(m)
	if hidesInfrastructure(u) {
		out.Upstreams = []store.Upstream{}
	} else if u.Role != "admin" {
		out = withoutURLSecrets(out)
	}
	return out
}
