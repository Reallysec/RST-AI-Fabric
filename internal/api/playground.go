// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"net/http"
)

const (
	// playgroundJSONLimit bounds a JSON playground request (texts, documents, prompts).
	playgroundJSONLimit = 1 << 20
	// playgroundUploadLimit bounds an audio file sent for transcription, form fields included.
	playgroundUploadLimit = 25 << 20
)

// playgroundOn runs one non-chat gateway endpoint (path is its /v1 path) for a
// console admin, the way s.playground runs chat: under the synthetic
// `playground` key, recorded in the request logs.
func (s *Server) playgroundOn(path string, limit int64) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength > limit {
			if limit == playgroundUploadLimit {
				writeError(w, http.StatusRequestEntityTooLarge, "body_too_large", "音频文件不能超过 25 MB")
			} else {
				writeError(w, http.StatusRequestEntityTooLarge, "body_too_large", "请求内容不能超过 1 MB")
			}
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		s.Gateway.ServePlaygroundEndpoint(w, r, path)
	}
}
