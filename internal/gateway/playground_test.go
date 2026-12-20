// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPlaygroundEndpointAllowlist(t *testing.T) {
	g := &Gateway{} // a refused path is answered before the key is looked at
	for _, path := range []string{"/v1/messages", "/v1/videos", "/v1/images/edits", "/v1/nope"} {
		w := httptest.NewRecorder()
		g.ServePlaygroundEndpoint(w, httptest.NewRequest("POST", "/api/playground/x", strings.NewReader("{}")), path)
		if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "endpoint_not_found") {
			t.Errorf("%s: got %d %s", path, w.Code, w.Body.String())
		}
	}
	for _, path := range playgroundPaths {
		if !strings.HasPrefix(path, "/v1/") || !hasEndpoint(path) {
			t.Errorf("%s is not a gateway endpoint", path)
		}
	}
}

func hasEndpoint(path string) bool {
	for _, ep := range endpoints {
		if ep.path == path {
			return true
		}
	}
	return false
}
