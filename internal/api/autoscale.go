// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"context"
	"net/http"

	"github.com/reallysec/rst-ai-fabric/internal/autoscale"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// Load-based scaling of a model's deployments: the setting, the controller's
// current view and its latest actions (internal/autoscale does the work).

func (s *Server) registerAutoscale(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/models/{id}/autoscale", s.admin(s.getAutoscale))
	mux.HandleFunc("PUT /api/models/{id}/autoscale", s.admin(s.putAutoscale))
	mux.HandleFunc("GET /api/models/{id}/autoscale/history", s.admin(s.autoscaleHistory))
	mux.HandleFunc("POST /api/models/{id}/autoscale/resume", s.admin(s.resumeAutoscale))
}

// recentScaling is how many automatic actions the console shows.
const recentScaling = 20

type autoscaleView struct {
	Config   store.AutoscaleConfig   `json:"config"`
	Status   *autoscale.Status       `json:"status"` // null until the first evaluation
	Replicas []autoscale.ReplicaView `json:"replicas"`
	Events   []store.Audit           `json:"events"`
	// SlowestStartSeconds is the longest of the last five successful starts,
	// 0 = none yet: how early a time window has to begin loading.
	SlowestStartSeconds int `json:"slowest_start_seconds"`
}

// loadAutoscale returns the model's setting (the defaults, off, when never
// saved) with the controller's view.
func (s *Server) loadAutoscale(ctx context.Context, modelID string) (v autoscaleView, err error) {
	if v.Status, v.Replicas, err = s.Autoscale.View(ctx, modelID); err != nil {
		return v, err
	}
	cfg, err := s.Store.GetAutoscale(ctx, modelID)
	if err != nil {
		return v, err
	}
	if cfg != nil {
		v.Config = *cfg
		return v, nil
	}
	n := 0
	for _, r := range v.Replicas {
		if !r.Shared {
			n++
		}
	}
	v.Config = store.DefaultAutoscale(n)
	return v, nil
}

// scaledDown returns the name of the model for which autoscaling keeps the
// deployment out of service at the moment, "" if none. Another model must not
// be pointed at it then: its container is stopped, or about to be.
func (s *Server) scaledDown(ctx context.Context, deploymentID string, models []*store.Model) (string, error) {
	recs, err := s.Store.ListReplicas(ctx)
	if err != nil {
		return "", err
	}
	if r := recs[deploymentID]; r != nil && r.State != store.ReplicaActive {
		for _, m := range models {
			for _, u := range m.Upstreams {
				if m.ID == r.ModelID && u.ID == r.UpstreamID {
					return m.Name, nil
				}
			}
		}
	}
	return "", nil
}

func (s *Server) writeAutoscale(w http.ResponseWriter, r *http.Request, modelID string) {
	v, err := s.loadAutoscale(r.Context(), modelID)
	if err != nil {
		internalError(w, err)
		return
	}
	if !v.Config.Enabled { // just turned off, not evaluated yet
		v.Status = nil
	}
	if v.Events, err = s.Store.AutoscaleEvents(r.Context(), modelID, recentScaling); err != nil {
		internalError(w, err)
		return
	}
	slowest, err := s.Store.SlowestStart(r.Context(), modelID)
	if err != nil {
		internalError(w, err)
		return
	}
	v.SlowestStartSeconds = int(slowest.Seconds())
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) autoscaleHistory(w http.ResponseWriter, r *http.Request) {
	m, err := s.Store.GetModel(r.Context(), r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	page, size := pageParams(r)
	items, total, err := s.Store.AutoscaleHistory(r.Context(), m.ID, page, size)
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": total})
}

func (s *Server) getAutoscale(w http.ResponseWriter, r *http.Request) {
	m, err := s.Store.GetModel(r.Context(), r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	s.writeAutoscale(w, r, m.ID)
}

func (s *Server) putAutoscale(w http.ResponseWriter, r *http.Request) {
	m, err := s.Store.GetModel(r.Context(), r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	v, err := s.loadAutoscale(r.Context(), m.ID)
	if err != nil {
		internalError(w, err)
		return
	}
	cfg := v.Config
	schedule := cfg.Schedule
	// Absent fields keep their value. The windows are replaced as a whole: the
	// decoder would merge new ones into the old.
	cfg.Schedule = nil
	if !decode(w, r, &cfg) {
		return
	}
	if cfg.Schedule == nil {
		cfg.Schedule = schedule
	}
	if msg := cfg.Validate(); msg != "" {
		writeError(w, http.StatusBadRequest, "invalid", msg)
		return
	}
	if err := s.Store.PutAutoscale(r.Context(), m.ID, cfg); err != nil {
		internalError(w, err)
		return
	}
	s.audit(r, "model.autoscale", "model", m.ID, map[string]any{"name": m.Name, "enabled": cfg.Enabled,
		"min_replicas": cfg.MinReplicas, "max_replicas": cfg.MaxReplicas, "scale_up_load": cfg.ScaleUpLoad,
		"scale_up_seconds": cfg.ScaleUpSeconds, "scale_down_seconds": cfg.ScaleDownSeconds,
		"scale_up_queue_ms": cfg.ScaleUpQueueMS, "scale_up_ttft_ms": cfg.ScaleUpTTFTMS,
		"schedule": cfg.Schedule, "schedule_lead_minutes": cfg.ScheduleLeadMinutes})
	s.writeAutoscale(w, r, m.ID)
}

// resumeAutoscale hands deployments that an admin started or stopped by hand
// back to the controller.
func (s *Server) resumeAutoscale(w http.ResponseWriter, r *http.Request) {
	m, err := s.Store.GetModel(r.Context(), r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	if err := s.Store.ResumeReplicas(r.Context(), m.ID); err != nil {
		internalError(w, err)
		return
	}
	s.audit(r, "model.autoscale_resume", "model", m.ID, map[string]string{"name": m.Name})
	s.writeAutoscale(w, r, m.ID)
}
