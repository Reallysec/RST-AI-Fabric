// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

func TestVideosDB(t *testing.T) {
	h := newBatchHarness(t)
	ctx := context.Background()
	var calls []string
	engine := func(name string) *httptest.Server {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls = append(calls, name+" "+r.Method+" "+r.URL.RequestURI()+" "+r.Header.Get("Authorization"))
			w.Header().Set("Content-Type", "application/json")
			switch {
			case r.Method == http.MethodPost:
				if err := r.ParseMultipartForm(1 << 20); err != nil || r.FormValue("model") != "wan" || r.FormValue("seconds") != "4" {
					t.Errorf("form %v %v", err, r.MultipartForm)
				}
				fmt.Fprint(w, `{"id":"job/1","object":"video","model":"wan","status":"queued","created_at":1701234567}`)
			case strings.HasSuffix(r.URL.Path, "/content"):
				w.Header().Set("Content-Type", "video/mp4")
				http.ServeContent(w, r, "", time.Time{}, bytes.NewReader([]byte("MP4DATA")))
			case r.Method == http.MethodDelete:
				fmt.Fprint(w, `{"deleted":true}`)
			default:
				fmt.Fprint(w, `{"id":"job/1","model":"wan","status":"completed","progress":100}`)
			}
		}))
		t.Cleanup(srv.Close)
		return srv
	}
	one, two := engine("one"), engine("two")
	m := &store.Model{ID: "mdl_v", Name: "video", Enabled: true, Aliases: []string{}, FallbackModels: []string{}, RequestPrice: 1.5,
		Upstreams: []store.Upstream{
			{ID: "ups_1", URL: one.URL + "/v1", UpstreamModel: "wan", APIKey: "k1", Weight: 1, Enabled: true, Provider: "openai"},
			{ID: "ups_2", URL: two.URL + "/v1", UpstreamModel: "wan", APIKey: "k2", Weight: 1, Enabled: true, Provider: "openai"}}}
	if err := h.st.CreateModel(ctx, m); err != nil {
		t.Fatal(err)
	}
	h.restart()
	do := func(method, path, key string, want int, hdr ...string) *httptest.ResponseRecorder {
		t.Helper()
		var body io.Reader
		ct := ""
		if method == http.MethodPost {
			body, ct = form(t, formPart{"model", "", "video"}, formPart{"prompt", "", "a cat"}, formPart{"seconds", "", "4"})
		}
		r := httptest.NewRequest(method, path, body)
		r.Header.Set("Content-Type", ct)
		r.Header.Set("Authorization", "Bearer "+key)
		for i := 0; i+1 < len(hdr); i += 2 {
			r.Header.Set(hdr[i], hdr[i+1])
		}
		w := httptest.NewRecorder()
		h.mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
		}
		return w
	}
	idRE := regexp.MustCompile(`"id":"(video_[0-9a-f]+)"`)
	for range 4 { // both engines give their jobs the same id
		calls = nil
		out := do("POST", "/v1/videos", "sk-a", 200).Body.String()
		id := idRE.FindStringSubmatch(out)
		if id == nil || !strings.Contains(out, `"model":"video"`) || !strings.Contains(out, `"created_at":1701234567`) {
			t.Fatalf("created %s", out)
		}
		l := mediaLog(t, h.g)
		wantCost(t, l, 1.5)
		eng := calls[0][:3]
		path := "/v1/videos/" + id[1]
		do("GET", path, "sk-b", 404)
		h.restart() // the mapping survives
		if got := do("GET", path, "sk-a2", 200).Body.String(); !strings.Contains(got, id[1]) || !strings.Contains(got, `"completed"`) || strings.Contains(got, "wan") {
			t.Errorf("job %s", got)
		}
		if w := do("GET", path+"/content?variant=preview", "sk-a", 200); w.Body.String() != "MP4DATA" || w.Header().Get("Content-Type") != "video/mp4" || w.Header().Get("Content-Length") != "7" {
			t.Errorf("content %v %s", w.Header(), w.Body)
		}
		if w := do("GET", path+"/content", "sk-a", 206, "Range", "bytes=0-2"); w.Body.String() != "MP4" || w.Header().Get("Content-Range") != "bytes 0-2/7" {
			t.Errorf("range %v %s", w.Header(), w.Body)
		}
		do("DELETE", path, "sk-a", 200)
		do("GET", path, "sk-a", 404)
		key := map[string]string{"one": "Bearer k1", "two": "Bearer k2"}[eng]
		want := []string{"POST /v1/videos ", "GET /v1/videos/job%2F1 ", "GET /v1/videos/job%2F1/content?variant=preview ", "GET /v1/videos/job%2F1/content ", "DELETE /v1/videos/job%2F1 "}
		if len(calls) != len(want) {
			t.Fatalf("calls %q", calls)
		}
		for i := range want {
			if calls[i] != eng+" "+want[i]+key {
				t.Errorf("call %d %q, want %q", i, calls[i], eng+" "+want[i]+key)
			}
		}
	}
	// A disabled model still hands out its videos; a removed server does not.
	out := do("POST", "/v1/videos", "sk-a", 200).Body.String()
	path := "/v1/videos/" + idRE.FindStringSubmatch(out)[1]
	h.exec(`UPDATE models SET enabled=false WHERE id='mdl_v'`)
	h.restart()
	do("GET", path, "sk-a", 200)
	h.exec(`DELETE FROM model_upstreams WHERE model_id='mdl_v'`)
	do("GET", path, "sk-a", 404)
	do("GET", "/v1/videos/x/content", "", 401)
	if w := do("PUT", path, "sk-a", 405); !strings.Contains(w.Body.String(), "method_not_allowed") {
		t.Errorf("%s", w.Body)
	}
}
