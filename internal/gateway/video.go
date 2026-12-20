// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/gateway/adapter"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// Video generation (OpenAI format, as vLLM-Omni and SGLang Diffusion serve
// it). POST /v1/videos starts a job and goes through the normal pipeline. The
// job lives in the engine that took it, so the gateway keeps which upstream
// that is, under an id of its own, and sends every later call there. Jobs
// belong to the key's project, like batches.

// videoPathRE matches the paths below, for noRoute's 405.
var videoPathRE = regexp.MustCompile(`^/v1/videos/[^/]+(/content)?$`)

func (g *Gateway) registerVideos(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/videos/{id}", g.videoRoute(g.getVideo))
	mux.HandleFunc("DELETE /v1/videos/{id}", g.videoRoute(g.deleteVideo))
	mux.HandleFunc("GET /v1/videos/{id}/content", g.videoRoute(g.videoContent))
}

// relayVideo answers a job the upstream accepted, under the gateway's id. The
// job is charged here: the client need not come back for the result.
func (g *Gateway) relayVideo(w http.ResponseWriter, resp *http.Response, req *request) {
	fail := func(status int, msg string) {
		req.log.StatusCode, req.log.Error = status, &msg
		writeError(w, false, status, "server_error", "upstream_error", msg)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		fail(http.StatusBadGateway, "upstream read failed")
		return
	}
	job := decodeObject(b)
	id, _ := job["id"].(string)
	if id == "" {
		fail(http.StatusBadGateway, "upstream did not return a video job")
		return
	}
	v := &store.Video{ID: "video_" + newRequestID(), ProjectID: req.key.ProjectID,
		ModelID: req.served.ID, UpstreamID: req.upID, UpstreamVideoID: id}
	// Stored even when the client has gone: the job runs and is charged.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(resp.Request.Context()), 5*time.Second)
	defer cancel()
	if err := g.Catalog.store.CreateVideo(ctx, v); err != nil {
		slog.ErrorContext(ctx, "store video job", "err", err)
		fail(http.StatusInternalServerError, "could not store the video job")
		return
	}
	if job["status"] != "failed" {
		req.units = 1
	}
	b = videoJob(job, v.ID, req.served.Name)
	req.capture.add(string(b))
	copyHeaders(w, resp)
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(b)
}

func decodeObject(b []byte) map[string]any {
	var m map[string]any
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	_ = dec.Decode(&m)
	return m
}

// videoJob is the upstream's job as the client sees it.
func videoJob(job map[string]any, id, model string) []byte {
	job["id"] = id
	if _, ok := job["model"]; ok {
		job["model"] = model
	}
	b, _ := marshalNoEscape(job)
	return b
}

type videoCall struct {
	video *store.Video
	model *store.Model
	up    adapter.Upstream
}

// videoRoute finds the job and its upstream. Like batch calls, these are not
// metered, and an exhausted quota does not keep a customer from a video
// already paid for.
func (g *Gateway) videoRoute(h func(http.ResponseWriter, *http.Request, videoCall)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		k := g.lookupKey(w, r, false)
		if k == nil {
			return
		}
		w.Header().Set("X-Request-Id", newRequestID())
		noQuota := *k
		noQuota.TokenQuota = 0
		if status, typ, code, msg := g.keyDenial(&noQuota, g.clientIP(r), time.Now()); status != 0 {
			writeError(w, false, status, typ, code, msg)
			return
		}
		v, err := g.Catalog.store.GetVideo(r.Context(), k.ProjectID, r.PathValue("id"))
		if err != nil {
			if !errors.Is(err, store.ErrNotFound) {
				slog.ErrorContext(r.Context(), "video job", "err", err)
				writeError(w, false, http.StatusInternalServerError, "server_error", "internal", "internal error")
				return
			}
			videoNotFound(w)
			return
		}
		// From the database: the catalog leaves out disabled models, whose
		// finished videos can still be fetched.
		m, err := g.Catalog.store.GetModel(r.Context(), v.ModelID)
		if err != nil {
			videoNotFound(w)
			return
		}
		if !modelAllowed(k, m.Name, m) && !slices.ContainsFunc(m.Aliases, func(a string) bool { return slices.Contains(k.Models, a) }) {
			writeError(w, false, http.StatusForbidden, "permission_error", "model_not_allowed", fmt.Sprintf("this API key cannot access model %q", m.Name))
			return
		}
		i := slices.IndexFunc(m.Upstreams, func(u store.Upstream) bool { return u.ID == v.UpstreamID })
		if i < 0 {
			videoNotFound(w) // the server that has it was removed
			return
		}
		u := m.Upstreams[i]
		h(w, r, videoCall{video: v, model: m, up: adapter.Upstream{Provider: u.Provider, URL: u.URL, APIKey: u.APIKey, Model: u.UpstreamModel}})
	}
}

func videoNotFound(w http.ResponseWriter) {
	writeError(w, false, http.StatusNotFound, "invalid_request_error", "video_not_found", "no such video, or it is no longer available")
}

// videoDo calls the upstream's path for the job. A nil response has been answered.
func (g *Gateway) videoDo(w http.ResponseWriter, r *http.Request, c videoCall, suffix string, query url.Values) *http.Response {
	req, err := adapter.VideoRequest(r.Context(), c.up, r.Method, "/videos/"+url.PathEscape(c.video.UpstreamVideoID)+suffix, query)
	if err == nil {
		if v := r.Header.Get("Range"); v != "" {
			req.Header.Set("Range", v)
		}
		var resp *http.Response
		if resp, err = g.HTTP.Do(req); err == nil {
			if resp.StatusCode/100 == 2 {
				return resp
			}
			defer resp.Body.Close()
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
			switch {
			case resp.StatusCode == http.StatusNotFound:
				videoNotFound(w)
			case isErrorJSON(b): // e.g. not finished yet
				copyHeaders(w, resp)
				w.WriteHeader(resp.StatusCode)
				_, _ = w.Write(b)
			default:
				writeError(w, false, resp.StatusCode, "server_error", "upstream_error", fmt.Sprintf("upstream returned HTTP %d", resp.StatusCode))
			}
			return nil
		}
	}
	slog.WarnContext(r.Context(), "video call failed", "video", c.video.ID, "err", err)
	writeError(w, false, http.StatusBadGateway, "server_error", "upstream_unavailable", "upstream model server is unavailable")
	return nil
}

func (g *Gateway) getVideo(w http.ResponseWriter, r *http.Request, c videoCall) {
	resp := g.videoDo(w, r, c, "", nil)
	if resp == nil {
		return
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	job := decodeObject(b)
	if err != nil || job == nil {
		writeError(w, false, http.StatusBadGateway, "server_error", "upstream_error", "upstream read failed")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(videoJob(job, c.video.ID, c.model.Name))
}

func (g *Gateway) videoContent(w http.ResponseWriter, r *http.Request, c videoCall) {
	query := url.Values{}
	if v := r.URL.Query().Get("variant"); v != "" {
		query.Set("variant", v)
	}
	resp := g.videoDo(w, r, c, "/content", query)
	if resp == nil {
		return
	}
	defer resp.Body.Close()
	copyHeaders(w, resp)
	for _, h := range []string{"Accept-Ranges", "Content-Range", "Content-Disposition"} {
		if v := resp.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	if resp.ContentLength >= 0 {
		w.Header().Set("Content-Length", fmt.Sprint(resp.ContentLength))
	}
	w.WriteHeader(resp.StatusCode)
	if _, err := io.Copy(w, resp.Body); err != nil && r.Context().Err() == nil {
		panic(http.ErrAbortHandler) // a cut-off file must not look complete
	}
}

func (g *Gateway) deleteVideo(w http.ResponseWriter, r *http.Request, c videoCall) {
	resp := g.videoDo(w, r, c, "", nil)
	if resp == nil {
		return
	}
	resp.Body.Close()
	if err := g.Catalog.store.DeleteVideo(r.Context(), c.video.ID); err != nil {
		slog.ErrorContext(r.Context(), "delete video job", "err", err)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"id": c.video.ID, "object": "video.deleted", "deleted": true})
}
