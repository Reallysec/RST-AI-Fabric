// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPlaygroundRejectsLargeBodies(t *testing.T) {
	s := &Server{} // no gateway: an oversized request must not get that far
	for _, c := range []struct {
		limit int64
		want  string
	}{{playgroundJSONLimit, "1 MB"}, {playgroundUploadLimit, "25 MB"}} {
		r := httptest.NewRequest("POST", "/api/playground/x", strings.NewReader("{}"))
		r.ContentLength = c.limit + 1
		w := httptest.NewRecorder()
		s.playgroundOn("/v1/embeddings", c.limit)(w, r)
		if w.Code != http.StatusRequestEntityTooLarge || !strings.Contains(w.Body.String(), c.want) {
			t.Errorf("limit %d: got %d %s", c.limit, w.Code, w.Body.String())
		}
	}
}
