// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/gateway"
	"github.com/reallysec/rst-ai-fabric/internal/release"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

func testReleaseKey(t *testing.T) (*release.Verifier, func(purpose string, b []byte) []byte) {
	t.Helper()
	pub, privPEM, err := release.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	priv, _ := release.ParsePrivateKey(privPEM)
	v, _ := release.NewVerifier(pub)
	return v, func(purpose string, b []byte) []byte {
		d := sha256.Sum256(b)
		return release.SignDigest(priv, purpose, d[:])
	}
}

func TestUpdateEndpoints(t *testing.T) {
	v, sign := testReleaseKey(t)
	m := release.Manifest{Schema: 1, Product: release.Product, Version: "1.2.0", NotesZh: "中文说明", NotesEn: "English notes",
		PublishedAt: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC),
		Packages:    []release.Artifact{{Kind: "server", OS: "linux", Arch: "amd64", URL: "1.2.0/pkg.tar.gz", Size: 1, SHA256: strings.Repeat("a", 64)}}}
	raw, _ := json.Marshal(m)
	var hits atomic.Int64
	bucket := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if strings.HasSuffix(r.URL.Path, ".sig") {
			_, _ = w.Write(sign(release.PurposeManifest, raw))
			return
		}
		_, _ = w.Write(raw)
	}))
	defer bucket.Close()

	s := &Server{System: SystemInfo{Version: "1.1.0"}, Updates: &release.Checker{
		URL: bucket.URL + "/releases/latest.json", Current: "1.1.0", OS: "linux", Arch: "amd64",
		Client: bucket.Client(), Verifier: v, MinForceInterval: time.Hour}}
	get := func(english bool) map[string]any {
		h := http.Handler(http.HandlerFunc(s.getUpdate))
		h = WithLang(h)
		r := httptest.NewRequest(http.MethodGet, "/api/system/update", nil)
		if english {
			r.Header.Set("Accept-Language", "en")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return out
	}
	if out := get(false); out["enabled"] != true || out["update_available"] != false || out["current"] != "1.1.0" || out["checked_at"] != nil {
		t.Fatalf("before check: %v", out)
	}
	if hits.Load() != 0 {
		t.Fatal("GET made a network request")
	}
	// The audit insert needs a store; check through the checker directly and
	// exercise the handler's rate limit and disabled paths below.
	s.Updates.Check(context.Background())
	out := get(false)
	if out["update_available"] != true || out["latest"] != "1.2.0" || out["notes"] != "中文说明" ||
		out["download_url"] != bucket.URL+"/releases/1.2.0/pkg.tar.gz" || out["published_at"] == nil {
		t.Fatalf("after check: %v", out)
	}
	if out := get(true); out["notes"] != "English notes" {
		t.Fatalf("english notes: %v", out)
	}
	// Forced check within MinForceInterval: 429, no request.
	before := hits.Load()
	w := httptest.NewRecorder()
	s.checkUpdate(w, httptest.NewRequest(http.MethodPost, "/api/system/update/check", nil))
	if w.Code != http.StatusTooManyRequests || hits.Load() != before {
		t.Fatalf("rate limit: %d %s", w.Code, w.Body)
	}
	// Disabled: 409 and no request.
	s.Updates.URL = ""
	w = httptest.NewRecorder()
	s.checkUpdate(w, httptest.NewRequest(http.MethodPost, "/api/system/update/check", nil))
	if w.Code != http.StatusConflict || hits.Load() != before {
		t.Fatalf("disabled: %d %s", w.Code, w.Body)
	}
	if out := get(false); out["enabled"] != false {
		t.Fatalf("disabled status: %v", out)
	}
	// No checker at all.
	s2 := &Server{System: SystemInfo{Version: "1.1.0"}}
	w = httptest.NewRecorder()
	s2.getUpdate(w, httptest.NewRequest(http.MethodGet, "/api/system/update", nil))
	if !strings.Contains(w.Body.String(), `"enabled":false`) || !strings.Contains(w.Body.String(), `"current":"1.1.0"`) {
		t.Fatalf("nil checker: %s", w.Body)
	}
}

func testBundle(t *testing.T, sign func(string, []byte) []byte, v *release.Verifier, version string, data []byte) *release.AgentBundle {
	t.Helper()
	dir := t.TempDir()
	name := "rst-ai-fabric-agent-linux-amd64"
	_ = os.WriteFile(filepath.Join(dir, name), data, 0o755)
	_ = os.WriteFile(filepath.Join(dir, name+".sig"), sign(release.PurposeFile, data), 0o644)
	d := sha256.Sum256(data)
	rsig := strings.TrimSpace(string(sign(release.PurposeAgent, []byte(fmt.Sprintf("%s|linux|amd64|%x", version, d[:])))))
	idx, _ := json.Marshal(release.AgentIndex{Version: version, Agents: []release.AgentEntry{
		{OS: "linux", Arch: "amd64", File: name, Size: int64(len(data)), SHA256: hex.EncodeToString(d[:]), ReleaseSig: rsig}}})
	_ = os.WriteFile(filepath.Join(dir, release.AgentIndexFile), idx, 0o644)
	b, warns := release.LoadAgentBundle(dir, v)
	if len(warns) != 0 || b.Len() != 1 {
		t.Fatalf("bundle: %v", warns)
	}
	return b
}

func TestAgentUpdateAdvertisement(t *testing.T) {
	v, sign := testReleaseKey(t)
	b := testBundle(t, sign, v, "1.2.0", []byte("agent 1.2.0"))
	cases := []struct {
		info store.NodeInfo
		want bool
	}{
		{store.NodeInfo{OS: "linux", Arch: "amd64", AgentVersion: "1.1.1"}, true},
		{store.NodeInfo{OS: "linux", Arch: "amd64", AgentVersion: "1.3.0"}, true}, // different: agent decides
		{store.NodeInfo{OS: "linux", Arch: "amd64", AgentVersion: "1.2.0"}, false},
		{store.NodeInfo{OS: "linux", Arch: "arm64", AgentVersion: "1.1.0"}, false}, // no binary for arm64
		{store.NodeInfo{OS: "windows", Arch: "amd64", AgentVersion: "1.1.0"}, false},
		{store.NodeInfo{OS: "linux", Arch: "amd64"}, false}, // unknown version
	}
	for _, c := range cases {
		u := agentUpdateFor(b, c.info)
		if (u != nil) != c.want {
			t.Errorf("%+v: got %+v", c.info, u)
		}
		if u != nil && (u.Version != "1.2.0" || u.Size != int64(len("agent 1.2.0")) || len(u.SHA256) != 64 || u.ReleaseSig == "") {
			t.Errorf("advertisement %+v", u)
		}
	}
	if agentUpdateFor(nil, cases[0].info) != nil {
		t.Error("nil bundle advertised")
	}
}

func TestAgentBinaryEndpoints(t *testing.T) {
	v, sign := testReleaseKey(t)
	data := []byte("agent binary 1.2.0")
	s := &Server{Agents: testBundle(t, sign, v, "1.2.0", data)}
	const token = "fnd_testtoken"
	s.lookupNode = func(_ context.Context, hash string) (*store.Node, error) {
		if hash == gateway.HashKey(token) {
			return &store.Node{ID: "node_1"}, nil
		}
		return nil, store.ErrNotFound
	}
	run := func(h http.HandlerFunc, path, auth string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		if auth != "" {
			r.Header.Set("Authorization", "Bearer "+auth)
		}
		w := httptest.NewRecorder()
		h(w, r)
		return w
	}
	if w := run(s.agentBinary, "/api/agent/binary?os=linux&arch=amd64", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("no token: %d", w.Code)
	}
	if w := run(s.agentBinary, "/api/agent/binary?os=linux&arch=amd64", "fnd_wrong"); w.Code != http.StatusUnauthorized {
		t.Fatalf("wrong token: %d", w.Code)
	}
	w := run(s.agentBinary, "/api/agent/binary?os=linux&arch=amd64", token)
	if w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), data) || w.Header().Get("X-Agent-Version") != "1.2.0" {
		t.Fatalf("binary: %d %q", w.Code, w.Body)
	}
	w = run(s.agentBinarySig, "/api/agent/binary.sig?os=linux&arch=amd64", token)
	if w.Code != http.StatusOK || v.VerifyReader(release.PurposeFile, bytes.NewReader(data), w.Body.Bytes()) != nil {
		t.Fatalf("sig: %d %q", w.Code, w.Body)
	}
	if w := run(s.agentBinary, "/api/agent/binary?os=linux&arch=arm64", token); w.Code != http.StatusNotFound {
		t.Fatalf("other arch: %d", w.Code)
	}
	s.Agents = nil
	if w := run(s.agentBinary, "/api/agent/binary?os=linux&arch=amd64", token); w.Code != http.StatusNotFound {
		t.Fatalf("no bundle: %d", w.Code)
	}
}
