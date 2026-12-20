// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/release"
)

func testKeys(t *testing.T) (*release.Verifier, ed25519.PrivateKey) {
	t.Helper()
	pub, privPEM, err := release.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	priv, _ := release.ParsePrivateKey(privPEM)
	v, _ := release.NewVerifier(pub)
	return v, priv
}

func testUpdater(t *testing.T, running string, v *release.Verifier) *updater {
	return &updater{dir: t.TempDir(), running: running, verifier: v, enabled: true, now: time.Now,
		hc: http.DefaultClient, token: "fnd_x", restart: func() {}}
}

func writeStaged(t *testing.T, u *updater, version string, data []byte, priv ed25519.PrivateKey) {
	t.Helper()
	_ = os.MkdirAll(u.binDir(), 0o700)
	if err := os.WriteFile(u.path(version), data, 0o700); err != nil {
		t.Fatal(err)
	}
	sig, _ := release.Sign(priv, release.PurposeFile, bytes.NewReader(data))
	if err := os.WriteFile(u.path(version)+".sig", sig, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestStateDirectory(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	if d := stateDirectory(env(map[string]string{"STATE_DIRECTORY": "/var/lib/a:/var/lib/b", "RST_FABRIC_AGENT_STATE_DIR": "/x"})); d != "/var/lib/a" {
		t.Fatal(d)
	}
	if d := stateDirectory(env(map[string]string{"RST_FABRIC_AGENT_STATE_DIR": "/x"})); d != "/x" {
		t.Fatal(d)
	}
	if d := stateDirectory(env(nil)); d != "" {
		t.Fatal(d)
	}
	// Dev builds (tests run as "dev") and the opt-out never enable auto-update.
	if u := newUpdater("s", "t", env(map[string]string{"STATE_DIRECTORY": "/x"}), nil); u.enabled {
		t.Fatal("dev build enabled")
	}
	if u := newUpdater("s", "t", env(map[string]string{"RST_FABRIC_AGENT_AUTO_UPDATE": "0"}), nil); u.enabled || u.why == "" {
		t.Fatal("opt-out")
	}
}

func TestSelectStaged(t *testing.T) {
	now := time.Date(2026, 11, 8, 0, 0, 0, 0, time.UTC)
	ok := func(string) error { return nil }
	bad := func(string) error { return release.ErrBadSignature }

	// Nothing staged.
	if v, _ := selectStaged("1.2.0", updState{}, ok, now); v != "" {
		t.Fatal(v)
	}
	// Newer confirmed staged version: exec it, attempts unchanged.
	v, st := selectStaged("1.2.0", updState{Active: "1.3.0", Confirmed: true}, ok, now)
	if v != "1.3.0" || st.Attempts != 0 {
		t.Fatalf("%s %+v", v, st)
	}
	// Unconfirmed: each start counts.
	v, st = selectStaged("1.2.0", updState{Active: "1.3.0", Attempts: 1}, ok, now)
	if v != "1.3.0" || st.Attempts != 2 {
		t.Fatalf("%s %+v", v, st)
	}
	// Same version as running (we are the staged binary): no exec, no change.
	in := updState{Active: "1.3.0", Attempts: 1}
	if v, st := selectStaged("1.3.0", in, ok, now); v != "" || st != in {
		t.Fatalf("same version: %s %+v", v, st)
	}
	// Installed binary upgraded past the staged one: never downgrade.
	if v, st := selectStaged("1.4.0", updState{Active: "1.3.0", Confirmed: true, Previous: "1.2.5"}, ok, now); v != "" || st.Active != "" || st.Previous != "" {
		t.Fatalf("stale: %s %+v", v, st)
	}
	// Crash loop: too many unconfirmed starts roll back to the previous
	// confirmed version and block the failed one.
	v, st = selectStaged("1.2.0", updState{Active: "1.4.0", Attempts: maxStartAttempts, Previous: "1.3.0"}, ok, now)
	if v != "1.3.0" || !st.Confirmed || st.FailedVersion != "1.4.0" || !st.FailedAt.Equal(now) || st.Previous != "" {
		t.Fatalf("rollback to previous: %s %+v", v, st)
	}
	v, st = selectStaged("1.2.0", updState{Active: "1.4.0", Attempts: maxStartAttempts}, ok, now)
	if v != "" || st.Active != "" || st.FailedVersion != "1.4.0" {
		t.Fatalf("rollback to installed: %s %+v", v, st)
	}
	// Tampered staged binary: never exec'd, falls back.
	v, st = selectStaged("1.2.0", updState{Active: "1.4.0", Confirmed: true}, bad, now)
	if v != "" || st.FailedVersion != "1.4.0" {
		t.Fatalf("bad signature: %s %+v", v, st)
	}
	// Tampered new and good previous.
	calls := 0
	verify := func(ver string) error {
		calls++
		if ver == "1.4.0" {
			return errors.New("tampered")
		}
		return nil
	}
	v, _ = selectStaged("1.2.0", updState{Active: "1.4.0", Previous: "1.3.0"}, verify, now)
	if v != "1.3.0" || calls != 2 {
		t.Fatalf("fallback after tamper: %s calls=%d", v, calls)
	}
	// Dev installed binary (manual dev build) with a staged release.
	if v, _ := selectStaged("dev", updState{Active: "1.3.0", Confirmed: true}, ok, now); v != "1.3.0" {
		t.Fatalf("dev installed: %s", v)
	}
}

func TestOpenVerified(t *testing.T) {
	v, priv := testKeys(t)
	_, other := testKeys(t)
	u := testUpdater(t, "1.2.0", v)
	writeStaged(t, u, "1.3.0", []byte("good binary"), priv)
	f, err := u.openVerified("1.3.0")
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	// Replace the bytes after signing: rejected.
	_ = os.WriteFile(u.path("1.3.0"), []byte("evil binary"), 0o700)
	if _, err := u.openVerified("1.3.0"); !errors.Is(err, release.ErrBadSignature) {
		t.Fatalf("tampered: %v", err)
	}
	writeStaged(t, u, "1.4.0", []byte("other key"), other)
	if _, err := u.openVerified("1.4.0"); !errors.Is(err, release.ErrBadSignature) {
		t.Fatalf("untrusted key: %v", err)
	}
	if _, err := u.openVerified("9.9.9"); err == nil {
		t.Fatal("missing file")
	}
}

func TestExecStagedAtStartSelection(t *testing.T) {
	v, priv := testKeys(t)
	u := testUpdater(t, "1.2.0", v)
	writeStaged(t, u, "1.3.0", []byte("evil"), priv)
	_ = os.WriteFile(u.path("1.3.0"), []byte("tampered"), 0o700)
	writeStaged(t, u, "1.1.0", []byte("junk"), priv)
	if err := saveState(u.dir, updState{Active: "1.3.0", Confirmed: true}); err != nil {
		t.Fatal(err)
	}
	u.execStagedAtStart(func(string) string { return "" }) // must return: tampered
	st := loadState(u.dir)
	if st.Active != "" || st.FailedVersion != "1.3.0" {
		t.Fatalf("%+v", st)
	}
	if ents, _ := os.ReadDir(u.binDir()); len(ents) != 0 {
		t.Fatalf("stale files kept: %v", ents)
	}
	// The exec'd process never execs again.
	_ = saveState(u.dir, updState{Active: "1.3.0", Confirmed: true})
	u.execStagedAtStart(func(k string) string {
		if k == execedEnv {
			return "1.3.0"
		}
		return ""
	})
	if st := loadState(u.dir); st.Active != "1.3.0" {
		t.Fatalf("exec'd process touched state: %+v", st)
	}
}

func TestLoadStateSanitizes(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, stateFile), []byte(`{"active":"../../bin/sh","previous":"1.0.0","confirmed":true,"attempts":2}`), 0o600)
	st := loadState(dir)
	if st.Active != "" || st.Confirmed || st.Attempts != 0 || st.Previous != "1.0.0" {
		t.Fatalf("%+v", st)
	}
	_ = os.WriteFile(filepath.Join(dir, stateFile), []byte(`garbage`), 0o600)
	if st := loadState(dir); st != (updState{}) {
		t.Fatalf("%+v", st)
	}
}

func TestShouldDownload(t *testing.T) {
	u := testUpdater(t, "1.2.0", nil)
	now := time.Now()
	adv := &agentAdvert{Version: "1.3.0", SHA256: hex.EncodeToString(make([]byte, 32)), Size: 100, ReleaseSig: "checked in stage"}
	if ok, why := u.shouldDownload(adv, updState{}, now); !ok {
		t.Fatal(why)
	}
	cases := map[string]struct {
		adv *agentAdvert
		st  updState
	}{
		"older":    {&agentAdvert{Version: "1.1.0", SHA256: adv.SHA256, Size: 1}, updState{}},
		"same":     {&agentAdvert{Version: "1.2.0", SHA256: adv.SHA256, Size: 1}, updState{}},
		"dev":      {&agentAdvert{Version: "dev", SHA256: adv.SHA256, Size: 1}, updState{}},
		"path":     {&agentAdvert{Version: "1.3.0/../x", SHA256: adv.SHA256, Size: 1}, updState{}},
		"staged":   {adv, updState{Active: "1.3.0"}},
		"failed":   {adv, updState{FailedVersion: "1.3.0", FailedAt: now.Add(-time.Hour)}},
		"bad size": {&agentAdvert{Version: "1.3.0", SHA256: adv.SHA256, Size: 0}, updState{}},
		"bad sha":  {&agentAdvert{Version: "1.3.0", SHA256: "abc", Size: 1}, updState{}},
		"nil":      {nil, updState{}},
		"unsigned": {&agentAdvert{Version: "1.3.0", SHA256: adv.SHA256, Size: 1}, updState{}},
		"huge":     {&agentAdvert{Version: "1.3.0", SHA256: adv.SHA256, Size: maxAgentSize + 1}, updState{}},
	}
	for name, c := range cases {
		if ok, _ := u.shouldDownload(c.adv, c.st, now); ok {
			t.Errorf("%s: would download", name)
		}
	}
	if ok, _ := u.shouldDownload(adv, updState{FailedVersion: "1.3.0", FailedAt: now.Add(-25 * time.Hour)}, now); !ok {
		t.Error("failed hold should expire")
	}
	u.backoffUntil = now.Add(time.Minute)
	if ok, _ := u.shouldDownload(adv, updState{}, now); ok {
		t.Error("backoff ignored")
	}
	u.backoffUntil, u.busy = time.Time{}, true
	if ok, _ := u.shouldDownload(adv, updState{}, now); ok {
		t.Error("busy ignored")
	}
	u.busy, u.enabled = false, false
	if ok, _ := u.shouldDownload(adv, updState{}, now); ok {
		t.Error("disabled ignored")
	}
}

// fakeGateway serves /api/agent/binary(.sig) with the node token check.
func fakeGateway(t *testing.T, bin, sig []byte) (*httptest.Server, *atomic.Int64) {
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Header.Get("Authorization") != "Bearer fnd_x" || r.URL.Query().Get("os") == "" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/agent/binary":
			_, _ = w.Write(bin)
		case "/api/agent/binary.sig":
			_, _ = w.Write(sig)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

// advertise is the gateway's offer of data as version, with a release
// statement for this platform signed by priv.
func advertise(priv ed25519.PrivateKey, version string, data []byte) *agentAdvert {
	d := sha256.Sum256(data)
	return &agentAdvert{Version: version, SHA256: hex.EncodeToString(d[:]), Size: int64(len(data)),
		ReleaseSig: string(release.SignAgent(priv, version, runtime.GOOS, runtime.GOARCH, d[:]))}
}

func TestStageAndConfirm(t *testing.T) {
	v, priv := testKeys(t)
	_, other := testKeys(t)
	bin := []byte("agent 1.3.0 binary")
	sig, _ := release.Sign(priv, release.PurposeFile, bytes.NewReader(bin))
	srv, _ := fakeGateway(t, bin, sig)
	ctx := context.Background()

	// Running the installed 1.2.0 with a confirmed staged 1.2.5.
	u := testUpdater(t, "1.2.5", v)
	u.server = srv.URL
	writeStaged(t, u, "1.2.5", []byte("agent 1.2.5"), priv)
	_ = saveState(u.dir, updState{Active: "1.2.5", Confirmed: true})
	if err := u.stage(ctx, advertise(priv, "1.3.0", bin)); err != nil {
		t.Fatal(err)
	}
	st := loadState(u.dir)
	if st.Active != "1.3.0" || st.Confirmed || st.Previous != "1.2.5" {
		t.Fatalf("after stage: %+v", st)
	}
	if got, _ := os.ReadFile(u.path("1.3.0")); !bytes.Equal(got, bin) {
		t.Fatal("staged bytes")
	}
	if f, err := u.openVerified("1.3.0"); err != nil {
		t.Fatal(err)
	} else {
		f.Close()
	}
	if _, err := os.Stat(u.path("1.2.5")); err != nil {
		t.Fatal("previous binary removed before confirmation")
	}

	// The new process (1.3.0) heartbeats: confirmed, previous removed.
	u2 := testUpdater(t, "1.3.0", v)
	u2.dir = u.dir
	u2.heartbeatOK()
	st = loadState(u.dir)
	if !st.Confirmed || st.Previous != "" || st.Attempts != 0 {
		t.Fatalf("after confirm: %+v", st)
	}
	if _, err := os.Stat(u.path("1.2.5")); !os.IsNotExist(err) {
		t.Fatal("previous binary kept after confirmation")
	}
	// Another process version does not confirm.
	_ = saveState(u.dir, updState{Active: "1.3.0", Attempts: 1})
	u.heartbeatOK()
	if st := loadState(u.dir); st.Confirmed {
		t.Fatal("wrong version confirmed")
	}

	// Wrong sha256 / size / signature: nothing staged.
	for name, tc := range map[string]struct {
		adv *agentAdvert
		sig []byte
	}{
		"sha": {func() *agentAdvert {
			zero := make([]byte, 32)
			return &agentAdvert{Version: "1.4.0", SHA256: hex.EncodeToString(zero), Size: int64(len(bin)),
				ReleaseSig: string(release.SignAgent(priv, "1.4.0", runtime.GOOS, runtime.GOARCH, zero))}
		}(), sig},
		"size": {func() *agentAdvert { a := advertise(priv, "1.4.0", bin); a.Size++; return a }(), sig},
		"sig": {advertise(priv, "1.4.0", bin), func() []byte {
			s, _ := release.Sign(other, release.PurposeFile, bytes.NewReader(bin))
			return s
		}()},
		// A genuine binary signed as 1.1.0, offered as 1.4.0 (downgrade).
		"replayed version": {func() *agentAdvert { a := advertise(priv, "1.1.0", bin); a.Version = "1.4.0"; return a }(), sig},
		"other platform": {func() *agentAdvert {
			a := advertise(priv, "1.4.0", bin)
			d := sha256.Sum256(bin)
			a.ReleaseSig = string(release.SignAgent(priv, "1.4.0", "linux", "riscv64", d[:]))
			return a
		}(), sig},
		"release sig by other key": {advertise(other, "1.4.0", bin), sig},
		"no release sig":           {func() *agentAdvert { a := advertise(priv, "1.4.0", bin); a.ReleaseSig = ""; return a }(), sig},
		"not newer":                {advertise(priv, "1.2.0", bin), sig},
	} {
		srv, _ := fakeGateway(t, bin, tc.sig)
		u3 := testUpdater(t, "1.2.0", v)
		u3.server = srv.URL
		if err := u3.stage(ctx, tc.adv); err == nil {
			t.Errorf("%s: staged", name)
		}
		if st := loadState(u3.dir); st.Active != "" {
			t.Errorf("%s: state %+v", name, st)
		}
		if ents, _ := os.ReadDir(u3.binDir()); len(ents) != 0 {
			t.Errorf("%s: leftover files %v", name, ents)
		}
	}
}

func TestOfferRestartsAndBacksOff(t *testing.T) {
	v, priv := testKeys(t)
	bin := []byte("agent 1.3.0")
	sig, _ := release.Sign(priv, release.PurposeFile, bytes.NewReader(bin))
	srv, hits := fakeGateway(t, bin, sig)
	u := testUpdater(t, "1.2.0", v)
	u.server = srv.URL
	restarted := make(chan struct{}, 1)
	u.restart = func() { restarted <- struct{}{} }
	u.offer(context.Background(), advertise(priv, "1.3.0", bin))
	select {
	case <-restarted:
	case <-time.After(5 * time.Second):
		t.Fatal("no restart after staging")
	}
	// Already staged: further adverts do nothing.
	n := hits.Load()
	u.offer(context.Background(), advertise(priv, "1.3.0", bin))
	time.Sleep(20 * time.Millisecond)
	if hits.Load() != n {
		t.Fatal("re-downloaded a staged version")
	}

	// Failure: back off, no restart.
	bad := testUpdater(t, "1.2.0", v)
	bad.server = srv.URL
	bad.restart = func() { t.Error("restart after failed download") }
	adv := advertise(priv, "1.3.0", bin)
	adv.SHA256 = hex.EncodeToString(make([]byte, 32))
	bad.offer(context.Background(), adv)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		bad.mu.Lock()
		done := !bad.busy && !bad.backoffUntil.IsZero()
		bad.mu.Unlock()
		if done {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	bad.mu.Lock()
	defer bad.mu.Unlock()
	if bad.backoff != minBackoff || bad.backoffUntil.IsZero() {
		t.Fatalf("backoff %v until %v", bad.backoff, bad.backoffUntil)
	}
}
