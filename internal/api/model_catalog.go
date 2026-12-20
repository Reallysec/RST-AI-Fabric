// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"reflect"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/modelcatalog"
	"github.com/reallysec/rst-ai-fabric/internal/release"
)

// Settings rows: the last verified published catalog, and the models the
// administrators added.
const (
	settingCatalog       = "model_catalog"
	settingCatalogCustom = "model_catalog_custom"
)

type modelCatalogResponse struct {
	Revision int                  `json:"revision"`
	Custom   int                  `json:"custom"` // models added or replaced by administrators
	Online   bool                 `json:"online"` // a newer catalog can be fetched
	Models   []modelcatalog.Model `json:"models"`
	// Engine versions offered for a deployment's image; the catalog's, never the administrators'.
	Engines []modelcatalog.EngineImage `json:"engines"`
}

// vendorCatalog is the newer of the built-in and the last fetched catalog.
func (s *Server) vendorCatalog(ctx context.Context) (*modelcatalog.Catalog, error) {
	c := modelcatalog.Builtin()
	var fetched modelcatalog.Catalog
	if err := s.Store.GetSetting(ctx, settingCatalog, &fetched); err != nil {
		return nil, err
	}
	if fetched.Revision > c.Revision {
		return &fetched, nil
	}
	return c, nil
}

func (s *Server) writeModelCatalog(w http.ResponseWriter, r *http.Request) {
	c, err := s.vendorCatalog(r.Context())
	if err != nil {
		internalError(w, err)
		return
	}
	var custom []modelcatalog.Model
	if err := s.Store.GetSetting(r.Context(), settingCatalogCustom, &custom); err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, modelCatalogResponse{Revision: c.Revision, Custom: len(custom), Online: s.Updates.Enabled(),
		Models: modelcatalog.Merge(c.Models, custom), Engines: nonNilEngines(c.Engines)})
}

func nonNilEngines(e []modelcatalog.EngineImage) []modelcatalog.EngineImage {
	if e == nil {
		return []modelcatalog.EngineImage{}
	}
	return e
}

// getModelCatalog: GET /api/model-catalog. Never makes a network request.
func (s *Server) getModelCatalog(w http.ResponseWriter, r *http.Request) {
	s.writeModelCatalog(w, r)
}

// RefreshModelCatalog fetches the published catalog and keeps it if it is
// newer. It does nothing when online updates are off.
func (s *Server) RefreshModelCatalog(ctx context.Context) error {
	if !s.Updates.Enabled() {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	v := s.Updates.Verifier
	if v == nil {
		v = release.DefaultVerifier()
	}
	c, err := modelcatalog.Fetch(ctx, s.Updates.Client, v, s.Updates.URL, release.UserAgent("server", s.Updates.Current))
	if err != nil {
		return err
	}
	cur, err := s.vendorCatalog(ctx)
	if err != nil || c.Revision <= cur.Revision {
		return err
	}
	slog.Info("model catalog updated", "revision", c.Revision, "models", len(c.Models))
	return s.Store.PutSetting(ctx, settingCatalog, c)
}

// RunModelCatalog refreshes the catalog after delay and then every interval.
// Development builds only do so on request, like the update check.
func (s *Server) RunModelCatalog(ctx context.Context, delay, interval time.Duration) {
	if !s.Updates.Enabled() || !release.IsRelease(s.Updates.Current) && !s.Updates.AllowDev {
		return
	}
	t := time.NewTimer(delay)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if err := s.RefreshModelCatalog(ctx); err != nil && ctx.Err() == nil { // often just offline
			slog.Info("model catalog not updated", "err", err)
		}
		t.Reset(interval)
	}
}

// refreshModelCatalog: POST /api/model-catalog/refresh.
func (s *Server) refreshModelCatalog(w http.ResponseWriter, r *http.Request) {
	if !s.Updates.Enabled() {
		writeError(w, http.StatusConflict, "update_check_disabled", "在线更新检查已关闭（RST_FABRIC_UPDATE_URL 为空）")
		return
	}
	if err := s.RefreshModelCatalog(r.Context()); err != nil {
		slog.Warn("model catalog not updated", "err", err)
		writeError(w, http.StatusBadGateway, "catalog_fetch_failed", "无法从发布站获取模型目录，现有目录不受影响")
		return
	}
	s.audit(r, "model_catalog.refresh", "system", "model_catalog", nil)
	s.writeModelCatalog(w, r)
}

// putCustomCatalog: PUT /api/model-catalog/custom. Replaces the models that
// administrators added. The body has the format of the catalog itself, so a
// downloaded catalog can be edited and uploaded; entries equal to the
// vendor's are not kept, and so still follow its updates.
func (s *Server) putCustomCatalog(w http.ResponseWriter, r *http.Request) {
	var raw json.RawMessage
	if !decode(w, r, &raw) {
		return
	}
	c, err := modelcatalog.Parse(raw)
	var fe *modelcatalog.FieldError
	if errors.As(err, &fe) {
		writeError(w, http.StatusBadRequest, "invalid", fmt.Sprintf("第 %d 个模型的字段缺失、重复或超出范围：%s", fe.Index, fe.Field))
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid", "不是有效的模型目录文件，请先下载当前目录，在它的基础上修改")
		return
	}
	vendor, err := s.vendorCatalog(r.Context())
	if err != nil {
		internalError(w, err)
		return
	}
	same := map[string]modelcatalog.Model{}
	for _, m := range vendor.Models {
		same[m.ID] = m
	}
	custom := []modelcatalog.Model{}
	for _, m := range c.Models {
		if v, ok := same[m.ID]; !ok || !reflect.DeepEqual(v, m) {
			custom = append(custom, m)
		}
	}
	s.saveCustomCatalog(w, r, custom)
}

// deleteCustomCatalog: DELETE /api/model-catalog/custom.
func (s *Server) deleteCustomCatalog(w http.ResponseWriter, r *http.Request) {
	s.saveCustomCatalog(w, r, []modelcatalog.Model{})
}

func (s *Server) saveCustomCatalog(w http.ResponseWriter, r *http.Request, custom []modelcatalog.Model) {
	if err := s.Store.PutSetting(r.Context(), settingCatalogCustom, custom); err != nil {
		internalError(w, err)
		return
	}
	s.audit(r, "model_catalog.custom", "system", "model_catalog", map[string]any{"models": len(custom)})
	s.writeModelCatalog(w, r)
}
