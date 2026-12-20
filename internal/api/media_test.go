// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// A media server without /models still tests as reachable, while a wrong base
// URL does not, and the probe never runs a generation.
func TestServesMedia(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/audio/speech", func(http.ResponseWriter, *http.Request) { t.Error("the probe generated speech") })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	for _, c := range []struct {
		u    store.Upstream
		want bool
	}{
		{store.Upstream{URL: srv.URL + "/v1"}, true},
		{store.Upstream{URL: srv.URL}, false}, // /v1 forgotten
		{store.Upstream{URL: srv.URL + "/v1", Provider: "gemini"}, false},
	} {
		if got := servesMedia(t.Context(), c.u); got != c.want {
			t.Errorf("%+v: %v", c.u, got)
		}
	}
}
