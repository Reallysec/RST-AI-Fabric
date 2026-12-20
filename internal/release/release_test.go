// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package release

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func newKey(t *testing.T) ([]byte, ed25519.PrivateKey) {
	t.Helper()
	pub, privPEM, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	priv, err := ParsePrivateKey(privPEM)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv
}

func mustVerifier(t *testing.T, pems ...[]byte) *Verifier {
	t.Helper()
	v, err := NewVerifier(pems...)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func signManifest(priv ed25519.PrivateKey, b []byte) []byte {
	d := sha256.Sum256(b)
	return SignDigest(priv, PurposeManifest, d[:])
}

func hexSHA(b []byte) string {
	d := sha256.Sum256(b)
	return hex.EncodeToString(d[:])
}

func testManifest(version string) []byte {
	m := Manifest{
		Schema: ManifestSchema, Product: Product, Version: version,
		PublishedAt: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC),
		NotesZh:     "修复若干问题", NotesEn: "Bug fixes",
		Packages: []Artifact{
			{Kind: KindServer, OS: "linux", Arch: "amd64", URL: version + "/rst-ai-fabric-" + version + "-linux-amd64.tar.gz", Size: 10, SHA256: strings.Repeat("a", 64)},
			{Kind: KindAgent, OS: "linux", Arch: "amd64", URL: version + "/rst-ai-fabric-agent-linux-amd64", Size: 10, SHA256: strings.Repeat("b", 64)},
			{Kind: KindImage, OS: "linux", Arch: "amd64", Name: "rst-ai-fabric", Tag: version, URL: version + "/rst-ai-fabric-" + version + "-linux-amd64.image.tar.gz", Size: 10, SHA256: strings.Repeat("c", 64), RootFS: "sha256:" + strings.Repeat("1", 64)},
			{Kind: KindImage, OS: "linux", Arch: "amd64", Name: "postgres", Tag: "17-alpine", URL: "images/postgres-17-alpine-linux-amd64-222222222222.image.tar.gz", Size: 10, SHA256: strings.Repeat("d", 64), RootFS: "sha256:" + strings.Repeat("2", 64)},
		},
	}
	b, _ := json.Marshal(m)
	return b
}

func TestSignVerify(t *testing.T) {
	pub1, priv1 := newKey(t)
	pub2, priv2 := newKey(t)
	_, other := newKey(t)
	data := []byte("agent binary bytes")
	sig1, _ := Sign(priv1, PurposeFile, bytes.NewReader(data))
	sig2, _ := Sign(priv2, PurposeFile, bytes.NewReader(data))

	v := mustVerifier(t, pub1)
	if err := v.VerifyReader(PurposeFile, bytes.NewReader(data), sig1); err != nil {
		t.Fatalf("good signature: %v", err)
	}
	if err := v.VerifyReader(PurposeFile, bytes.NewReader([]byte("tampered")), sig1); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("tampered content: %v", err)
	}
	// Rotation: both keys embedded, either signature verifies.
	rot := mustVerifier(t, pub1, pub2)
	for _, s := range [][]byte{sig1, sig2} {
		if err := rot.VerifyReader(PurposeFile, bytes.NewReader(data), s); err != nil {
			t.Fatalf("rotated key: %v", err)
		}
	}
	if err := v.VerifyReader(PurposeFile, bytes.NewReader(data), sig2); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("key not trusted: %v", err)
	}
	unknown, _ := Sign(other, PurposeFile, bytes.NewReader(data))
	if err := rot.VerifyReader(PurposeFile, bytes.NewReader(data), unknown); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("unknown key: %v", err)
	}
	// Truncated / garbage signatures.
	for _, bad := range [][]byte{sig1[:20], []byte(""), []byte("!!!not base64"), append(bytes.TrimSpace(sig1), 'A', 'A', 'A', 'A')} {
		if err := v.VerifyReader(PurposeFile, bytes.NewReader(data), bad); !errors.Is(err, ErrBadSignature) {
			t.Fatalf("bad signature %q: %v", bad, err)
		}
	}
	// A file signature is not a manifest signature.
	d := sha256.Sum256(data)
	if err := v.VerifyDigest(PurposeManifest, d[:], sig1); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("purpose separation: %v", err)
	}
	// No keys: nothing verifies.
	if err := (&Verifier{}).VerifyReader(PurposeFile, bytes.NewReader(data), sig1); !errors.Is(err, ErrNoKeys) {
		t.Fatalf("no keys: %v", err)
	}
	if _, err := NewVerifier([]byte("garbage")); err == nil {
		t.Fatal("garbage PEM accepted")
	}
}

func TestEmbeddedKeysParse(t *testing.T) {
	for i, p := range EmbeddedKeys() {
		if _, err := ParsePublicKey(p); err != nil {
			t.Errorf("embedded release key %d: %v", i, err)
		}
		if bytes.Contains(p, []byte("PRIVATE")) {
			t.Errorf("embedded release key %d is a private key", i)
		}
	}
}

func TestVerifyManifest(t *testing.T) {
	pub, priv := newKey(t)
	v := mustVerifier(t, pub)
	raw := testManifest("1.2.0")
	m, err := v.VerifyManifest(raw, signManifest(priv, raw))
	if err != nil || m.Version != "1.2.0" || len(m.Packages) != 4 {
		t.Fatalf("%v %+v", err, m)
	}
	tampered := bytes.Replace(raw, []byte("1.2.0"), []byte("9.9.9"), 1)
	if _, err := v.VerifyManifest(tampered, signManifest(priv, raw)); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("tampered manifest: %v", err)
	}
	if _, err := v.VerifyManifest(raw[:len(raw)-5], signManifest(priv, raw)); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("truncated manifest: %v", err)
	}
	// Validly signed but invalid content is still rejected.
	bad := []byte(`{"schema":1,"product":"rst-ai-fabric","version":"dev","packages":[]}`)
	if _, err := v.VerifyManifest(bad, signManifest(priv, bad)); !errors.Is(err, ErrInvalidManifest) {
		t.Fatalf("invalid content: %v", err)
	}
}

func TestCompare(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.2.0", "1.2.0", 0},
		{"v1.2.0", "1.2.0", 0},
		{"1.2.0+build.5", "1.2.0", 0},
		{"1.2.0", "1.1.9", 1},
		{"1.10.0", "1.9.0", 1},
		{"2.0.0", "1.99.99", 1},
		{"1.2.0-rc.1", "1.2.0", -1},
		{"1.2.0-rc.2", "1.2.0-rc.1", 1},
		{"1.2.0-rc.10", "1.2.0-rc.9", 1},
		{"1.2.0-alpha", "1.2.0-alpha.1", -1},
		{"1.2.0-alpha.1", "1.2.0-beta", -1},
		{"1.2.0-1", "1.2.0-alpha", -1},
		{"1.2.0-rc.1", "1.1.0", 1},
		{"dev", "1.0.0", -1},
		{"1.0.0", "dev", 1},
		{"dev", "dev", 0},
		{"dev", "", 0},
	}
	for _, c := range cases {
		if got := Compare(c.a, c.b); got != c.want {
			t.Errorf("Compare(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
	for _, bad := range []string{"dev", "", "1.2", "1.2.x", "01.2.0", "1.2.0-", "1.2.0-a..b", "1.2.0-ä"} {
		if IsRelease(bad) {
			t.Errorf("IsRelease(%q) = true", bad)
		}
	}
	if !Newer("1.2.0", "dev") || Newer("dev", "1.0.0") || Newer("1.2.0", "1.2.0") || Newer("1.1.0", "1.2.0") {
		t.Error("Newer")
	}
}

func TestParseManifestValidation(t *testing.T) {
	good := testManifest("1.2.0")
	if _, err := ParseManifest(good); err != nil {
		t.Fatal(err)
	}
	mutate := func(f func(m map[string]any)) []byte {
		var m map[string]any
		_ = json.Unmarshal(good, &m)
		f(m)
		b, _ := json.Marshal(m)
		return b
	}
	pkg := func(m map[string]any, i int) map[string]any { return m["packages"].([]any)[i].(map[string]any) }
	cases := map[string][]byte{
		"schema":       mutate(func(m map[string]any) { m["schema"] = 2 }),
		"product":      mutate(func(m map[string]any) { m["product"] = "other" }),
		"version":      mutate(func(m map[string]any) { m["version"] = "latest" }),
		"min upgrade":  mutate(func(m map[string]any) { m["min_upgrade_from"] = "x" }),
		"kind":         mutate(func(m map[string]any) { pkg(m, 0)["kind"] = "exe" }),
		"sha":          mutate(func(m map[string]any) { pkg(m, 0)["sha256"] = "ABC" }),
		"size":         mutate(func(m map[string]any) { pkg(m, 0)["size"] = 0 }),
		"js url":       mutate(func(m map[string]any) { pkg(m, 0)["url"] = "javascript:alert(1)" }),
		"cred url":     mutate(func(m map[string]any) { pkg(m, 0)["url"] = "https://u:p@x/y" }),
		"image rootfs": mutate(func(m map[string]any) { pkg(m, 2)["rootfs"] = "abc" }),
		"image name":   mutate(func(m map[string]any) { pkg(m, 2)["name"] = "" }),
		"duplicate":    mutate(func(m map[string]any) { pkg(m, 1)["kind"] = "server" }),
		"not json":     []byte("{"),
		"oversized":    append(good, bytes.Repeat([]byte(" "), MaxManifestSize)...),
		"wrong arch":   mutate(func(m map[string]any) { pkg(m, 0)["arch"] = "../x" }),
		"missing pkgs": mutate(func(m map[string]any) { pkg(m, 3)["url"] = "" }),
	}
	for name, b := range cases {
		if _, err := ParseManifest(b); !errors.Is(err, ErrInvalidManifest) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	m, _ := ParseManifest(good)
	if m.Notes(true) != "Bug fixes" || m.Notes(false) != "修复若干问题" {
		t.Error("notes")
	}
	m.NotesEn = ""
	if m.Notes(true) != "修复若干问题" {
		t.Error("notes fallback")
	}
	m.MinUpgradeFrom = "1.1.0"
	if m.DirectUpgrade("1.0.0") || !m.DirectUpgrade("1.1.0") || !m.DirectUpgrade("dev") {
		t.Error("DirectUpgrade")
	}
}

func TestImagesToFetch(t *testing.T) {
	m, err := ParseManifest(testManifest("1.2.0"))
	if err != nil {
		t.Fatal(err)
	}
	pg := "sha256:" + strings.Repeat("2", 64)
	names := func(as []Artifact) string {
		var s []string
		for _, a := range as {
			s = append(s, a.ImageRef())
		}
		return strings.Join(s, ",")
	}
	if got := names(ImagesToFetch(m, "linux", "amd64", nil)); got != "rst-ai-fabric:1.2.0,postgres:17-alpine" {
		t.Fatalf("nothing local: %s", got)
	}
	// Postgres unchanged since the last release: only the server image.
	local := map[string]string{"postgres:17-alpine": pg, "rst-ai-fabric:1.1.0": "sha256:" + strings.Repeat("9", 64)}
	if got := names(ImagesToFetch(m, "linux", "amd64", local)); got != "rst-ai-fabric:1.2.0" {
		t.Fatalf("postgres loaded: %s", got)
	}
	// Same tag but a different image (e.g. a rebuilt postgres): fetch it.
	local["postgres:17-alpine"] = "sha256:" + strings.Repeat("3", 64)
	if got := names(ImagesToFetch(m, "linux", "amd64", local)); got != "rst-ai-fabric:1.2.0,postgres:17-alpine" {
		t.Fatalf("postgres changed: %s", got)
	}
	local = map[string]string{"postgres:17-alpine": strings.ToUpper(pg[:7]) + pg[7:] + "\n", "rst-ai-fabric:1.2.0": "sha256:" + strings.Repeat("1", 64)}
	if got := ImagesToFetch(m, "linux", "amd64", local); len(got) != 0 {
		t.Fatalf("all loaded: %v", got)
	}
	if got := ImagesToFetch(m, "linux", "arm64", nil); len(got) != 0 {
		t.Fatalf("other arch: %v", got)
	}
}

func TestFetchLimits(t *testing.T) {
	big := bytes.Repeat([]byte("x"), 2048)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/big":
			_, _ = w.Write(big)
		case "/chunked": // no Content-Length
			w.(http.Flusher).Flush()
			_, _ = w.Write(big)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	if _, err := Fetch(ctx, srv.Client(), srv.URL+"/big", "", 1024); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("content-length over limit: %v", err)
	}
	if _, err := Fetch(ctx, srv.Client(), srv.URL+"/chunked", "", 1024); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("streamed over limit: %v", err)
	}
	if b, err := Fetch(ctx, srv.Client(), srv.URL+"/big", "", 4096); err != nil || len(b) != 2048 {
		t.Fatalf("within limit: %v", err)
	}
	if _, err := Fetch(ctx, srv.Client(), srv.URL+"/missing", "", 4096); err == nil {
		t.Fatal("404 accepted")
	}
	var buf bytes.Buffer
	if _, err := Download(ctx, srv.Client(), srv.URL+"/big", "", &buf, 2048, hexSHA(big)); err != nil {
		t.Fatalf("download: %v", err)
	}
	if _, err := Download(ctx, srv.Client(), srv.URL+"/big", "", &buf, 2047, hexSHA(big)); err == nil {
		t.Fatal("wrong size accepted")
	}
	if _, err := Download(ctx, srv.Client(), srv.URL+"/chunked", "", &buf, 2048, strings.Repeat("0", 64)); err == nil {
		t.Fatal("wrong sha accepted")
	}
}

// bucket serves latest.json + latest.json.sig and counts requests.
type bucket struct {
	manifest, sig []byte
	hits          atomic.Int64
	srv           *httptest.Server
}

func newBucket(t *testing.T) *bucket {
	b := &bucket{}
	b.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b.hits.Add(1)
		switch r.URL.Path {
		case "/releases/latest.json":
			_, _ = w.Write(b.manifest)
		case "/releases/latest.json.sig":
			_, _ = w.Write(b.sig)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(b.srv.Close)
	return b
}

func TestChecker(t *testing.T) {
	pub, priv := newKey(t)
	_, otherKey := newKey(t)
	b := newBucket(t)
	publish := func(version string, key ed25519.PrivateKey) {
		b.manifest = testManifest(version)
		b.sig = signManifest(key, b.manifest)
	}
	newChecker := func(current string) *Checker {
		return &Checker{URL: b.srv.URL + "/releases/latest.json", Current: current, OS: "linux", Arch: "amd64",
			Client: b.srv.Client(), Verifier: mustVerifier(t, pub)}
	}
	ctx := context.Background()

	publish("1.2.0", priv)
	st := newChecker("1.1.0").Check(ctx)
	if !st.Enabled || !st.UpdateAvailable || st.Latest != "1.2.0" || st.Error != "" || st.CheckedAt == nil {
		t.Fatalf("newer: %+v", st)
	}
	if want := b.srv.URL + "/releases/1.2.0/rst-ai-fabric-1.2.0-linux-amd64.tar.gz"; st.DownloadURL != want {
		t.Fatalf("download url %q, want %q", st.DownloadURL, want)
	}
	if st.Manifest == nil || st.PublishedAt == nil || !st.DirectUpgrade {
		t.Fatalf("details: %+v", st)
	}
	if st := newChecker("1.2.0").Check(ctx); st.UpdateAvailable || st.Latest != "1.2.0" {
		t.Fatalf("same: %+v", st)
	}
	if st := newChecker("1.3.0").Check(ctx); st.UpdateAvailable {
		t.Fatalf("older: %+v", st)
	}
	if st := newChecker("1.2.0-rc.1").Check(ctx); !st.UpdateAvailable {
		t.Fatalf("rc to release: %+v", st)
	}

	// Invalid signature: error recorded, last verified result kept, never
	// reports the forged version.
	c := newChecker("1.1.0")
	c.Check(ctx)
	publish("9.0.0", otherKey)
	st = c.Check(ctx)
	if st.ErrorCode != ErrCodeSignature || st.Latest != "1.2.0" {
		t.Fatalf("bad signature: %+v", st)
	}
	fresh := newChecker("1.1.0").Check(ctx)
	if fresh.UpdateAvailable || fresh.Latest != "" || fresh.ErrorCode != ErrCodeSignature {
		t.Fatalf("bad signature, fresh: %+v", fresh)
	}
	// Missing signature file / unsigned manifest.
	publish("1.2.0", priv)
	b.sig = nil
	if st := newChecker("1.1.0").Check(ctx); st.UpdateAvailable || st.ErrorCode != ErrCodeSignature {
		t.Fatalf("empty sig: %+v", st)
	}
	// No embedded keys.
	nk := newChecker("1.1.0")
	nk.Verifier = &Verifier{}
	if st := nk.Check(ctx); st.ErrorCode != ErrCodeNoKeys {
		t.Fatalf("no keys: %+v", st)
	}
	// Unreachable bucket.
	down := newChecker("1.1.0")
	down.URL = b.srv.URL + "/nope/latest.json"
	if st := down.Check(ctx); st.ErrorCode != ErrCodeFetch {
		t.Fatalf("404: %+v", st)
	}

	// Disabled and dev builds make no request at all.
	before := b.hits.Load()
	off := newChecker("1.1.0")
	off.URL = ""
	off.Run(ctx, 0, time.Millisecond) // returns immediately
	if st := off.Check(ctx); st.Enabled || st.CheckedAt != nil {
		t.Fatalf("disabled: %+v", st)
	}
	if st, ok := off.ForceCheck(ctx); !ok || st.Enabled {
		t.Fatalf("disabled force: %+v", st)
	}
	if st := newChecker("dev").Check(ctx); st.ErrorCode != ErrCodeDevBuild {
		t.Fatalf("dev: %+v", st)
	}
	if n := b.hits.Load() - before; n != 0 {
		t.Fatalf("disabled/dev made %d requests", n)
	}
	publish("1.2.0", priv)
	devOK := newChecker("dev")
	devOK.AllowDev = true
	if st := devOK.Check(ctx); !st.UpdateAvailable {
		t.Fatalf("dev override: %+v", st)
	}
}

func TestCheckerRateLimit(t *testing.T) {
	pub, priv := newKey(t)
	b := newBucket(t)
	b.manifest = testManifest("1.2.0")
	b.sig = signManifest(priv, b.manifest)
	now := time.Date(2026, 11, 8, 10, 0, 0, 0, time.UTC)
	c := &Checker{URL: b.srv.URL + "/releases/latest.json", Current: "1.1.0", Client: b.srv.Client(),
		Verifier: mustVerifier(t, pub), Now: func() time.Time { return now }}
	ctx := context.Background()
	if _, ok := c.ForceCheck(ctx); !ok {
		t.Fatal("first forced check refused")
	}
	now = now.Add(10 * time.Second)
	if st, ok := c.ForceCheck(ctx); ok || st.Latest != "1.2.0" {
		t.Fatalf("second forced check not limited: %v %+v", ok, st)
	}
	now = now.Add(31 * time.Second)
	if _, ok := c.ForceCheck(ctx); !ok {
		t.Fatal("forced check after interval refused")
	}
}

func TestCheckerRunPeriodic(t *testing.T) {
	pub, priv := newKey(t)
	b := newBucket(t)
	b.manifest = testManifest("1.2.0")
	b.sig = signManifest(priv, b.manifest)
	c := &Checker{URL: b.srv.URL + "/releases/latest.json", Current: "1.1.0", Client: b.srv.Client(), Verifier: mustVerifier(t, pub)}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { c.Run(ctx, time.Millisecond, 5*time.Millisecond); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	for b.hits.Load() < 4 && time.Now().Before(deadline) { // 2 requests per check
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done
	if b.hits.Load() < 4 || !c.Status().UpdateAvailable {
		t.Fatalf("hits %d, status %+v", b.hits.Load(), c.Status())
	}
}

func writeBundle(t *testing.T, dir string, priv ed25519.PrivateKey, version string, bins map[string][]byte) {
	t.Helper()
	idx := AgentIndex{Version: version}
	for plat, data := range bins {
		os_, arch, _ := strings.Cut(plat, "/")
		name := "rst-ai-fabric-agent-" + os_ + "-" + arch
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o755); err != nil {
			t.Fatal(err)
		}
		sig, _ := Sign(priv, PurposeFile, bytes.NewReader(data))
		if err := os.WriteFile(filepath.Join(dir, name+".sig"), sig, 0o644); err != nil {
			t.Fatal(err)
		}
		idx.Agents = append(idx.Agents, AgentEntry{OS: os_, Arch: arch, File: name, Size: int64(len(data)), SHA256: hexSHA(data)})
	}
	raw, _ := json.Marshal(idx)
	if err := os.WriteFile(filepath.Join(dir, AgentIndexFile), raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLoadAgentBundle(t *testing.T) {
	pub, priv := newKey(t)
	_, other := newKey(t)
	v := mustVerifier(t, pub)

	empty, warns := LoadAgentBundle(t.TempDir(), v)
	if empty.Len() != 0 || len(warns) != 0 || empty.For("linux", "amd64") != nil {
		t.Fatalf("empty dir: %d %v", empty.Len(), warns)
	}
	var nilBundle *AgentBundle
	if nilBundle.For("linux", "amd64") != nil || nilBundle.Len() != 0 {
		t.Fatal("nil bundle")
	}

	dir := t.TempDir()
	writeBundle(t, dir, priv, "1.2.0", map[string][]byte{"linux/amd64": []byte("amd64 agent"), "linux/arm64": []byte("arm64 agent")})
	b, warns := LoadAgentBundle(dir, v)
	if len(warns) != 0 || b.Len() != 2 || b.Version != "1.2.0" {
		t.Fatalf("good bundle: %d %v", b.Len(), warns)
	}
	bin := b.For("linux", "arm64")
	if bin == nil || bin.Size != int64(len("arm64 agent")) || bin.Version != "1.2.0" || bin.SHA256 != hexSHA([]byte("arm64 agent")) {
		t.Fatalf("arm64: %+v", bin)
	}

	// Tampered binary and a binary signed by an untrusted key are skipped.
	if err := os.WriteFile(filepath.Join(dir, "rst-ai-fabric-agent-linux-amd64"), []byte("evil agent!"), 0o755); err != nil {
		t.Fatal(err)
	}
	sig, _ := Sign(other, PurposeFile, bytes.NewReader([]byte("arm64 agent")))
	if err := os.WriteFile(filepath.Join(dir, "rst-ai-fabric-agent-linux-arm64.sig"), sig, 0o644); err != nil {
		t.Fatal(err)
	}
	b, warns = LoadAgentBundle(dir, v)
	if b.Len() != 0 || len(warns) != 2 {
		t.Fatalf("tampered: %d %v", b.Len(), warns)
	}
	// Unsigned build: no keys means nothing is offered.
	writeBundle(t, dir, priv, "1.2.0", map[string][]byte{"linux/amd64": []byte("amd64 agent")})
	if b, warns := LoadAgentBundle(dir, &Verifier{}); b.Len() != 0 || len(warns) != 1 {
		t.Fatalf("no keys: %d %v", b.Len(), warns)
	}
	// Path traversal in agents.json.
	raw := []byte(`{"version":"1.2.0","agents":[{"os":"linux","arch":"amd64","file":"../x","size":1,"sha256":"` + strings.Repeat("0", 64) + `"}]}`)
	if err := os.WriteFile(filepath.Join(dir, AgentIndexFile), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if b, warns := LoadAgentBundle(dir, v); b.Len() != 0 || len(warns) != 1 {
		t.Fatalf("traversal: %d %v", b.Len(), warns)
	}

	// release_sig: kept when it verifies, the entry is skipped when it is
	// for another version.
	data := []byte("amd64 agent")
	sum := sha256.Sum256(data)
	for version, want := range map[string]int{"1.2.0": 1, "1.1.0": 0} {
		writeBundle(t, dir, priv, "1.2.0", map[string][]byte{"linux/amd64": data})
		raw, _ := os.ReadFile(filepath.Join(dir, AgentIndexFile))
		var idx AgentIndex
		_ = json.Unmarshal(raw, &idx)
		idx.Agents[0].ReleaseSig = strings.TrimSpace(string(SignAgent(priv, version, "linux", "amd64", sum[:])))
		raw, _ = json.Marshal(idx)
		_ = os.WriteFile(filepath.Join(dir, AgentIndexFile), raw, 0o644)
		b, warns := LoadAgentBundle(dir, v)
		if b.Len() != want {
			t.Errorf("release_sig for %s: %d binaries %v", version, b.Len(), warns)
		}
		if want == 1 && b.For("linux", "amd64").ReleaseSig != idx.Agents[0].ReleaseSig {
			t.Error("release_sig not kept")
		}
	}
}
