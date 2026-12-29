// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/release"
	"github.com/reallysec/rst-ai-fabric/internal/store"
	"github.com/reallysec/rst-ai-fabric/internal/upgrade"
)

func testOfflinePackage(t *testing.T, version, arch string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	top := "rst-ai-fabric-" + version + "-linux-" + arch + "/"
	for name, body := range map[string]string{".env.example": "RST_FABRIC_VERSION=" + version + "\n", "images.tar.gz": "images",
		"release-notes/" + version + ".zh.md": "RST AI Fabric " + version + "\n\n升级前请注意\n- 先看这里\n\n改进\n- 更快", "release-notes/1.0.0.zh.md": "旧版本"} {
		_ = tw.WriteHeader(&tar.Header{Name: top + name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg})
		_, _ = tw.Write([]byte(body))
	}
	tw.Close()
	zw.Close()
	return buf.Bytes()
}

func upgradeServer(t *testing.T) (*Server, upgrade.Dir, func(string, []byte) []byte) {
	t.Helper()
	v, sign := testReleaseKey(t)
	d := upgrade.Dir(t.TempDir())
	_ = os.MkdirAll(d.Path(upgrade.InboxDir), 0o700)
	return &Server{System: SystemInfo{Version: "1.2.0"}, UpgradeDir: d, UpgradeVerifier: v}, d, sign
}

func heartbeat(t *testing.T, d upgrade.Dir, job *upgrade.Job) {
	t.Helper()
	if err := d.WriteStatus(&upgrade.Status{UpdaterVersion: "1.2.0", HeartbeatAt: time.Now(), Job: job}); err != nil {
		t.Fatal(err)
	}
}

// asAdmin attaches a console session (session=true) or an API-token user.
func asAdmin(r *http.Request, session bool) *http.Request {
	ctx := context.WithValue(r.Context(), userKey, &store.User{ID: "u1", Username: "admin", Role: "admin"})
	if session {
		ctx = context.WithValue(ctx, sessionKey, "hash")
	}
	return r.WithContext(ctx)
}

func uploadReq(t *testing.T, pkg, sig []byte) *http.Request {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if sig != nil {
		fw, _ := mw.CreateFormFile("signature", "pkg.tar.gz.sig")
		fw.Write(sig)
	}
	if pkg != nil {
		fw, _ := mw.CreateFormFile("package", "pkg.tar.gz")
		fw.Write(pkg)
	}
	mw.Close()
	r := httptest.NewRequest(http.MethodPost, "/api/system/upgrade/package", &body)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	return asAdmin(r, true)
}

func startReq(body string, session bool) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/api/system/upgrade", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	return asAdmin(r, session)
}

func errCode(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var out struct {
		Error struct{ Code string } `json:"error"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return out.Error.Code
}

func TestUpgradeOfflineFlow(t *testing.T) {
	s, d, sign := upgradeServer(t)
	pkg := testOfflinePackage(t, "1.3.0", runtime.GOARCH)
	sig := sign(release.PurposeFile, pkg)

	// No updater yet.
	w := httptest.NewRecorder()
	s.uploadUpgradePackage(w, uploadReq(t, pkg, sig))
	if w.Code != http.StatusConflict || errCode(t, w) != "updater_unavailable" {
		t.Fatalf("no updater: %d %s", w.Code, w.Body)
	}
	heartbeat(t, d, nil)

	// Bad signature, wrong arch, old version: rejected, nothing left behind.
	other := "arm64"
	if runtime.GOARCH == "arm64" {
		other = "amd64"
	}
	foreign := testOfflinePackage(t, "1.3.0", other)
	old := testOfflinePackage(t, "1.1.0", runtime.GOARCH)
	for name, c := range map[string]struct {
		pkg, sig []byte
		status   int
		code     string
	}{
		"tampered":    {append([]byte{}, pkg[:len(pkg)-1]...), sig, 400, "signature_invalid"},
		"foreign":     {foreign, sign(release.PurposeFile, foreign), 400, "wrong_arch"},
		"old":         {old, sign(release.PurposeFile, old), 409, "not_newer"},
		"no sig":      {pkg, nil, 400, "bad_request"},
		"wrong purp.": {pkg, sign(release.PurposeManifest, pkg), 400, "signature_invalid"},
	} {
		w := httptest.NewRecorder()
		s.uploadUpgradePackage(w, uploadReq(t, c.pkg, c.sig))
		if w.Code != c.status || errCode(t, w) != c.code {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	if entries, _ := os.ReadDir(d.Path(upgrade.InboxDir)); len(entries) != 0 {
		t.Fatalf("rejected uploads left files: %v", entries)
	}

	w = httptest.NewRecorder()
	s.uploadUpgradePackage(w, uploadReq(t, pkg, sig))
	if w.Code != http.StatusOK {
		t.Fatalf("upload: %d %s", w.Code, w.Body)
	}
	var resp upgradeResponse
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if resp.Upload == nil || resp.Upload.Version != "1.3.0" || resp.Upload.UploadedBy != "admin" || resp.Updater == nil || !resp.Updater.Available {
		t.Fatalf("upload response: %s", w.Body)
	}
	// Only what is new for this gateway, and shown before the upgrade starts.
	if v := resp.Upload.Versions; len(v) != 1 || v[0].Attention != "- 先看这里" || v[0].Notes != "改进\n- 更快" || resp.Upload.Notes != nil {
		t.Fatalf("package notes: %s", w.Body)
	}
	if got, _ := os.ReadFile(d.Path(upgrade.PackageFile)); !bytes.Equal(got, pkg) {
		t.Fatal("package not stored")
	}

	// API tokens may not start upgrades.
	w = httptest.NewRecorder()
	s.startUpgrade(w, startReq(`{"source":"offline","version":"1.3.0"}`, false))
	if w.Code != http.StatusForbidden {
		t.Fatalf("token start: %d %s", w.Code, w.Body)
	}
	w = httptest.NewRecorder()
	s.startUpgrade(w, startReq(`{"source":"offline","version":"1.4.0"}`, true))
	if w.Code != http.StatusConflict || errCode(t, w) != "no_package" {
		t.Fatalf("version mismatch: %d %s", w.Code, w.Body)
	}
	w = httptest.NewRecorder()
	s.startUpgrade(w, startReq(`{"source":"offline","version":"1.3.0"}`, true))
	if w.Code != http.StatusAccepted {
		t.Fatalf("start: %d %s", w.Code, w.Body)
	}
	req, err := d.TakeRequest()
	if err != nil || req.Source != "offline" || req.Version != "1.3.0" || req.RequestedBy != "admin" {
		t.Fatalf("request = %+v, %v", req, err)
	}
	// While a job runs, neither a new start nor a delete is accepted.
	heartbeat(t, d, &upgrade.Job{ID: req.ID, State: upgrade.StateRunning})
	w = httptest.NewRecorder()
	s.startUpgrade(w, startReq(`{"source":"offline","version":"1.3.0"}`, true))
	if w.Code != http.StatusConflict || errCode(t, w) != "upgrade_running" {
		t.Fatalf("second start: %d %s", w.Code, w.Body)
	}
	w = httptest.NewRecorder()
	s.deleteUpgradePackage(w, asAdmin(httptest.NewRequest(http.MethodDelete, "/", nil), true))
	if w.Code != http.StatusConflict {
		t.Fatalf("delete while running: %d", w.Code)
	}

	// Finished: audited once (no store here, so only the marker is checked).
	heartbeat(t, d, &upgrade.Job{ID: req.ID, State: upgrade.StateSucceeded, From: "1.2.0", To: "1.3.0"})
	s.auditUpgradeResult(context.Background())
	if d.Audited() != req.ID {
		t.Fatalf("audited = %q", d.Audited())
	}
	w = httptest.NewRecorder()
	s.deleteUpgradePackage(w, asAdmin(httptest.NewRequest(http.MethodDelete, "/", nil), true))
	if w.Code != http.StatusNoContent {
		t.Fatalf("delete: %d", w.Code)
	}
	if _, err := os.Stat(d.Path(upgrade.PackageFile)); !os.IsNotExist(err) {
		t.Fatal("package not deleted")
	}
}

func TestUpgradeOnlineNeedsVerifiedCandidate(t *testing.T) {
	s, d, _ := upgradeServer(t)
	heartbeat(t, d, nil)
	w := httptest.NewRecorder()
	s.startUpgrade(w, startReq(`{"source":"online","version":"1.3.0"}`, true))
	if w.Code != http.StatusConflict || errCode(t, w) != "no_online_update" {
		t.Fatalf("no candidate: %d %s", w.Code, w.Body)
	}
	w = httptest.NewRecorder()
	s.startUpgrade(w, startReq(`{"source":"usb","version":"1.3.0"}`, true))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("bad source: %d %s", w.Code, w.Body)
	}
	if d.PendingRequest() {
		t.Fatal("request written")
	}
}

func TestUpgradeStaleUpdaterAndUnconfigured(t *testing.T) {
	s, d, _ := upgradeServer(t)
	_ = d.WriteStatus(&upgrade.Status{HeartbeatAt: time.Now().Add(-time.Hour)})
	w := httptest.NewRecorder()
	s.getUpgrade(w, httptest.NewRequest(http.MethodGet, "/", nil))
	var resp upgradeResponse
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if !resp.Configured || resp.Updater == nil || resp.Updater.Available {
		t.Fatalf("stale: %s", w.Body)
	}
	s.UpgradeDir = ""
	w = httptest.NewRecorder()
	s.startUpgrade(w, startReq(`{"source":"online","version":"1.3.0"}`, true))
	if w.Code != http.StatusConflict || errCode(t, w) != "upgrade_unavailable" {
		t.Fatalf("unconfigured: %d %s", w.Code, w.Body)
	}
}

// A release published after the last (cached) check: starting the cached
// version refreshes the manifest and asks the admin to review the newer one
// instead of handing the updater a version it would refuse.
func TestUpgradeOnlineRefreshesStaleCheck(t *testing.T) {
	s, d, sign := upgradeServer(t)
	heartbeat(t, d, nil)
	var latest atomic.Value
	latest.Store("1.2.5")
	bucket := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := json.Marshal(release.Manifest{Schema: 1, Product: release.Product, Version: latest.Load().(string),
			NotesZh: "合并的说明", ReleaseNotes: []release.VersionNotes{{Version: "1.2.6", NotesZh: "六"}, {Version: "1.2.5", NotesZh: "五"}, {Version: "1.2.0", NotesZh: "零"}},
			Packages: []release.Artifact{{Kind: "server", OS: "linux", Arch: "amd64", URL: "pkg.tar.gz", Size: 1, SHA256: strings.Repeat("a", 64)}}})
		if strings.HasSuffix(r.URL.Path, ".sig") {
			_, _ = w.Write(sign(release.PurposeManifest, raw))
			return
		}
		_, _ = w.Write(raw)
	}))
	defer bucket.Close()
	s.Updates = &release.Checker{URL: bucket.URL + "/latest.json", Current: "1.2.0", OS: "linux", Arch: "amd64",
		Client: bucket.Client(), Verifier: s.UpgradeVerifier, MinForceInterval: time.Nanosecond}
	s.Updates.Check(context.Background())

	latest.Store("1.2.6")
	w := httptest.NewRecorder()
	s.startUpgrade(w, startReq(`{"source":"online","version":"1.2.5"}`, true))
	if w.Code != http.StatusConflict || errCode(t, w) != "update_changed" {
		t.Fatalf("stale version: %d %s", w.Code, w.Body)
	}
	if d.PendingRequest() {
		t.Fatal("request written for the stale version")
	}
	w = httptest.NewRecorder()
	s.startUpgrade(w, startReq(`{"source":"online","version":"1.2.6"}`, true))
	if w.Code != http.StatusAccepted {
		t.Fatalf("refreshed version: %d %s", w.Code, w.Body)
	}
	w = httptest.NewRecorder()
	s.getUpdate(w, httptest.NewRequest(http.MethodGet, "/", nil))
	var up updateResponse
	if _ = json.Unmarshal(w.Body.Bytes(), &up); listed(up.Versions) != "1.2.6 1.2.5" || up.Versions[0].Notes != "六" {
		t.Fatalf("notes of the skipped versions: %s", w.Body)
	}
	if req, err := d.TakeRequest(); err != nil || req.Version != "1.2.6" {
		t.Fatalf("request = %+v, %v", req, err)
	}
}
