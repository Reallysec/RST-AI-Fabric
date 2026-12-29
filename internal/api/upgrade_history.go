// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/reallysec/rst-ai-fabric/docs/releases"
	"github.com/reallysec/rst-ai-fabric/internal/release"
	"github.com/reallysec/rst-ai-fabric/internal/upgrade"
)

const (
	settingUpgradeHistory = "upgrade_history"
	keepUpgrades          = 10
	shownUpgrades         = 3
	// sourceManual is an upgrade done with docker compose or Helm, noticed
	// because the version changed between two starts.
	sourceManual = "manual"
	// lostAfter is how long a request may be neither waiting nor reported on
	// by the helper before it counts as failed.
	lostAfter = 2 * time.Minute
)

// upgradeRecord is one upgrade. The result comes from the helper's status.json.
type upgradeRecord struct {
	ID          string     `json:"id"`
	From        string     `json:"from"`
	To          string     `json:"to"`
	State       string     `json:"state"`
	Source      string     `json:"source"`
	RequestedBy string     `json:"requested_by,omitempty"`
	StartedAt   time.Time  `json:"started_at"`
	FinishedAt  *time.Time `json:"finished_at,omitempty"`
	Error       string     `json:"error,omitempty"`
	// Running is the version that was running once the upgrade had ended.
	Running string `json:"running,omitempty"`
	// Acked: an administrator has seen what changed.
	Acked bool `json:"acked,omitempty"`
	// Notes are kept for a version this build does not know, e.g. after a rollback.
	Notes []release.VersionNotes `json:"release_notes,omitempty"`
}

// upgradeHistory is stored in the settings table: it is part of the database
// backup, and a rollback brings back the state from before the switch.
type upgradeHistory struct {
	Version string          `json:"version"` // last version seen running
	Records []upgradeRecord `json:"records"` // newest first
}

// observe brings the history up to date with the helper's job and the running
// version. single is false for an active/standby pair, whose gateways may run
// different versions for a while. It reports whether anything changed.
func (h *upgradeHistory) observe(current string, job *upgrade.Job, pending, single bool, now time.Time) bool {
	changed := false
	if job != nil && job.From != "" && !slices.ContainsFunc(h.Records, func(r upgradeRecord) bool { return r.ID == job.ID }) {
		// Started by a gateway that kept no history yet. Its previous job may
		// be long past, so take only the one that led to this version.
		if len(h.Records) == 0 && h.Version == "" && (job.To == current || job.From == current) {
			h.add(upgradeRecord{ID: job.ID, From: job.From, To: job.To, State: upgrade.StateRunning, Source: job.Source,
				RequestedBy: job.RequestedBy, StartedAt: job.StartedAt})
			changed = true
		}
	}
	for i := range h.Records {
		r := &h.Records[i]
		if r.FinishedAt != nil {
			continue
		}
		switch {
		case job != nil && job.ID == r.ID:
			if job.Finished() {
				end := now
				if job.FinishedAt != nil {
					end = *job.FinishedAt
				}
				r.State, r.Error, r.FinishedAt, r.Running = job.State, job.Error, &end, current
				if job.From != "" {
					r.From = job.From
				}
				changed = true
			}
		case !pending && now.Sub(r.StartedAt) > lostAfter:
			r.State, r.Error, r.FinishedAt, r.Running = upgrade.StateFailed, "升级助手没有报告这次升级的结果", &now, current
			changed = true
		}
	}
	if !release.IsRelease(current) || h.Version == current {
		return changed
	}
	switch {
	case h.Version == "":
		h.Version = current
	case release.Newer(current, h.Version):
		if !h.covers(current) {
			h.add(upgradeRecord{ID: upgrade.NewID(), From: h.Version, To: current, State: upgrade.StateSucceeded,
				Source: sourceManual, StartedAt: now, FinishedAt: &now, Running: current})
		}
		h.Version = current
	case single:
		h.Version = current // an older version was installed by hand
	default:
		return changed
	}
	return true
}

// covers reports whether the newest record is the one-click upgrade to v.
func (h *upgradeHistory) covers(v string) bool {
	if len(h.Records) == 0 {
		return false
	}
	r := h.Records[0]
	return r.To == v && r.From == h.Version && r.State != upgrade.StateFailed && r.State != upgrade.StateRolledBack
}

func (h *upgradeHistory) add(r upgradeRecord) {
	h.Records = append([]upgradeRecord{r}, h.Records...)
	if len(h.Records) > keepUpgrades {
		h.Records = h.Records[:keepUpgrades]
	}
}

// changeUpgradeHistory loads the history, applies fn and stores it when fn
// reports a change.
func (s *Server) changeUpgradeHistory(ctx context.Context, fn func(*upgradeHistory) bool) (*upgradeHistory, error) {
	if s.Store == nil {
		return nil, errors.New("no database")
	}
	s.upgrade.history.Lock()
	defer s.upgrade.history.Unlock()
	var h upgradeHistory
	if err := s.Store.GetSetting(ctx, settingUpgradeHistory, &h); err != nil {
		return nil, err
	}
	if fn(&h) {
		if err := s.Store.PutSetting(ctx, settingUpgradeHistory, h); err != nil {
			return nil, err
		}
	}
	return &h, nil
}

func (s *Server) syncUpgradeHistory(ctx context.Context) (*upgradeHistory, error) {
	return s.changeUpgradeHistory(ctx, func(h *upgradeHistory) bool {
		var job *upgrade.Job
		pending := false
		if s.UpgradeDir != "" && s.Pair == nil {
			// The request goes away before the job appears, so look at it first.
			pending = s.UpgradeDir.PendingRequest()
			st, err := s.UpgradeDir.ReadStatus()
			if err != nil {
				slog.Warn("upgrade status unreadable", "err", err)
				pending = true // no news, not a lost request
			} else if st != nil {
				job = st.Job
			}
		}
		return h.observe(s.System.Version, job, pending, s.Pair == nil, time.Now().UTC())
	})
}

// recordUpgradeStart keeps the notes shown before the upgrade with it. An
// upgrade is not refused because this fails.
func (s *Server) recordUpgradeStart(ctx context.Context, req *upgrade.Request, resp *upgradeResponse) {
	rec := upgradeRecord{ID: req.ID, From: s.System.Version, To: req.Version, State: upgrade.StateRunning, Source: req.Source,
		RequestedBy: req.RequestedBy, StartedAt: req.RequestedAt}
	if req.Source == upgrade.SourceOffline && resp.Upload != nil {
		rec.Notes = resp.Upload.Notes
	} else if req.Source == upgrade.SourceOnline && s.Updates != nil {
		if m := s.Updates.Status().Manifest; m != nil && m.Version == req.Version {
			rec.Notes = m.NotesSince(s.System.Version)
		}
	}
	if s.Store == nil {
		return
	}
	if _, err := s.changeUpgradeHistory(ctx, func(h *upgradeHistory) bool { h.add(rec); return true }); err != nil {
		slog.Error("record upgrade", "err", err)
	}
}

func (s *Server) dropUpgradeRecord(ctx context.Context, id string) {
	if s.Store == nil {
		return
	}
	_, err := s.changeUpgradeHistory(ctx, func(h *upgradeHistory) bool {
		h.Records = slices.DeleteFunc(h.Records, func(r upgradeRecord) bool { return r.ID == id })
		return true
	})
	if err != nil {
		slog.Error("record upgrade", "err", err)
	}
}

type upgradeHistoryItem struct {
	ID          string              `json:"id"`
	From        string              `json:"from"`
	To          string              `json:"to"`
	State       string              `json:"state"`
	Source      string              `json:"source"`
	RequestedBy string              `json:"requested_by"`
	StartedAt   time.Time           `json:"started_at"`
	FinishedAt  *time.Time          `json:"finished_at"`
	Error       string              `json:"error"`
	Running     string              `json:"running"`
	Versions    []release.NotesView `json:"versions"`
}

// upgradeNotice is what to show an administrator once after an upgrade.
type upgradeNotice struct {
	From     string              `json:"from"`
	To       string              `json:"to"`
	Versions []release.NotesView `json:"versions"`
}

type upgradeHistoryResponse struct {
	Items []upgradeHistoryItem `json:"items"`
	// Recent replaces Items while there are none: this version and the two before it.
	Recent []release.NotesView `json:"recent"`
	Notice *upgradeNotice      `json:"notice"`
}

// notice covers every upgrade nobody has confirmed yet, as one.
func (h *upgradeHistory) notice(current string) (from string, ok bool) {
	for _, r := range h.Records {
		if r.State != upgrade.StateSucceeded {
			continue
		}
		if r.Acked || !ok && r.To != current {
			break
		}
		from, ok = r.From, true
	}
	return from, ok
}

func (h *upgradeHistory) response(current string, known []release.VersionNotes, english bool) upgradeHistoryResponse {
	resp := upgradeHistoryResponse{Items: []upgradeHistoryItem{}, Recent: []release.NotesView{}}
	for _, r := range h.Records[:min(len(h.Records), shownUpgrades)] {
		resp.Items = append(resp.Items, upgradeHistoryItem{ID: r.ID, From: r.From, To: r.To, State: r.State, Source: r.Source,
			RequestedBy: r.RequestedBy, StartedAt: r.StartedAt, FinishedAt: r.FinishedAt, Error: r.Error, Running: r.Running,
			Versions: release.NotesViews(release.NotesBetween(append(slices.Clone(r.Notes), known...), r.From, r.To), english)})
	}
	if len(resp.Items) == 0 {
		for _, n := range known {
			if release.IsRelease(current) && release.Newer(n.Version, current) {
				continue
			}
			if resp.Recent = append(resp.Recent, n.View(english)); len(resp.Recent) == shownUpgrades {
				break
			}
		}
	}
	if from, ok := h.notice(current); ok {
		resp.Notice = &upgradeNotice{From: from, To: current, Versions: release.NotesViews(release.NotesBetween(known, from, current), english)}
	}
	return resp
}

// getUpgradeHistory: GET /api/system/upgrade/history.
func (s *Server) getUpgradeHistory(w http.ResponseWriter, r *http.Request) {
	h, err := s.syncUpgradeHistory(r.Context())
	if err != nil {
		internalError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	resp := h.response(s.System.Version, releases.Notes(), isEnglish(w))
	for i := range resp.Items {
		resp.Items[i].Error = localize(w, resp.Items[i].Error)
	}
	writeJSON(w, http.StatusOK, resp)
}

type ackUpgradeRequest struct {
	Version string `json:"version"`
}

// ackUpgrade: POST /api/system/upgrade/history/ack. Ends the notice about the
// upgrade to version for every administrator.
func (s *Server) ackUpgrade(w http.ResponseWriter, r *http.Request) {
	var in ackUpgradeRequest
	if !decode(w, r, &in) {
		return
	}
	_, err := s.changeUpgradeHistory(r.Context(), func(h *upgradeHistory) bool {
		if in.Version != s.System.Version {
			return false // a page opened before a further upgrade
		}
		for i := range h.Records {
			if h.Records[i].State == upgrade.StateSucceeded {
				h.Records[i].Acked = true
			}
		}
		return true
	})
	if err != nil {
		internalError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
