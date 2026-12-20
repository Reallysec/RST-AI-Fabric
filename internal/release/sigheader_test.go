// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package release

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// The signature in SigHeader saves the request for latest.json.sig; without it,
// or when it does not verify, the .sig file is fetched as before.
func TestFetchManifestSigHeader(t *testing.T) {
	pub, priv := newKey(t)
	v := mustVerifier(t, pub)
	man := testManifest("0.3.5")
	good := signManifest(priv, man)
	bad := signManifest(priv, []byte("other"))

	cases := []struct {
		name         string
		header, file []byte // nil: absent / 404
		wantRequests int32
		wantErr      error
	}{
		{"header only", good, nil, 1, nil},
		{"no header", nil, good, 2, nil},
		{"bad header, good file", bad, good, 2, nil},
		{"bad header, bad file", bad, bad, 2, ErrBadSignature},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var n atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n.Add(1)
				switch r.URL.Path {
				case "/latest.json":
					if tc.header != nil {
						w.Header().Set(SigHeader, string(tc.header))
					}
					w.Write(man)
				case "/latest.json.sig":
					if tc.file == nil {
						http.NotFound(w, r)
						return
					}
					w.Write(tc.file)
				}
			}))
			defer srv.Close()
			m, err := FetchManifest(context.Background(), srv.Client(), v, srv.URL+"/latest.json", "test")
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("err = %v, want %v", err, tc.wantErr)
				}
			} else if err != nil || m.Version != "0.3.5" {
				t.Fatalf("manifest %v err %v", m, err)
			}
			if got := n.Load(); got != tc.wantRequests {
				t.Fatalf("%d requests, want %d", got, tc.wantRequests)
			}
		})
	}
}
