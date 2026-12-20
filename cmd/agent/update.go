// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package main

// Agent auto-update from the gateway (no internet needed on GPU nodes).
//
// The server image bundles signed agent binaries; the heartbeat response
// advertises {agent_update: {version, sha256, size, release_sig}} when the
// bundled version differs from ours. If it is newer and release_sig (signed
// "<version>|<os>|<arch>|<sha256>") verifies for our platform, the agent
// downloads it into its state directory (systemd StateDirectory=,
// $STATE_DIRECTORY), checks size, SHA-256 and the Ed25519 file signature
// against the keys embedded in this binary, records it in update.json and
// exits so systemd restarts it.
//
// On every start the installed binary (/usr/local/bin, read-only under
// ProtectSystem=strict) looks at update.json and execs the staged binary if
// it is newer than itself, re-verifying the signature from the open file
// descriptor right before exec, so a tampered file is never run.
//
// Loop guards: never exec into the same or an older version; the exec'd
// process is marked by an environment variable and never execs again; an
// unconfirmed staged version gets maxStartAttempts starts to complete a
// heartbeat before it is rolled back (to the previous confirmed staged
// binary, else the installed one) and blocked for failedVersionHold; failed
// downloads back off exponentially. The previous binary is kept until the
// new one has heartbeated successfully.
//
// Auto-update only runs on Linux release builds with a state directory and
// embedded release keys; RST_FABRIC_AGENT_AUTO_UPDATE=0 turns it off.

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/release"
)

const (
	stagedPrefix      = "rst-ai-fabric-agent-"
	stateFile         = "update.json"
	execedEnv         = "RST_FABRIC_AGENT_EXECED" // set in the exec'd process
	maxStartAttempts  = 3
	failedVersionHold = 24 * time.Hour
	minBackoff        = time.Minute
	maxBackoff        = time.Hour
	maxAgentSize      = 256 << 20
)

// agentAdvert is the heartbeat response's agent_update.
type agentAdvert struct {
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
	Size    int64  `json:"size"`
	// ReleaseSig signs version, os, arch and sha256 together
	// (release.PurposeAgent), so an old genuine binary cannot be passed off
	// as a newer version. Gateways before 1.2.8 do not send it; such offers
	// are refused.
	ReleaseSig string `json:"release_sig"`
}

const reasonNoReleaseSig = "no release signature binding version and platform (gateway older than 1.2.8?)"

// updState is update.json in the state directory.
type updState struct {
	Active        string    `json:"active,omitempty"` // staged version the installed binary execs
	Confirmed     bool      `json:"confirmed"`        // Active has completed a heartbeat
	Attempts      int       `json:"attempts"`         // starts of Active while unconfirmed
	Previous      string    `json:"previous,omitempty"`
	FailedVersion string    `json:"failed_version,omitempty"`
	FailedAt      time.Time `json:"failed_at,omitzero"`
}

var safeVersion = regexp.MustCompile(`^[0-9A-Za-z.+-]{1,64}$`)

// stagedName is the file name of a staged version (versions are validated).
func stagedName(version string) string { return stagedPrefix + version }

// stateDirectory: systemd's $STATE_DIRECTORY (first entry), else
// RST_FABRIC_AGENT_STATE_DIR. "" disables auto-update.
func stateDirectory(getenv func(string) string) string {
	if d := getenv("STATE_DIRECTORY"); d != "" {
		d, _, _ = strings.Cut(d, ":")
		return d
	}
	return getenv("RST_FABRIC_AGENT_STATE_DIR")
}

type updater struct {
	dir      string
	running  string // our version
	verifier *release.Verifier
	enabled  bool
	why      string // reason when disabled
	server   string
	token    string
	hc       *http.Client
	now      func() time.Time
	restart  func() // exits the process after staging (systemd restarts it)

	mu           sync.Mutex
	busy         bool
	warned       string // version last refused with a warning
	backoff      time.Duration
	backoffUntil time.Time
}

func newUpdater(server, token string, getenv func(string) string, restart func()) *updater {
	u := &updater{
		dir: stateDirectory(getenv), running: Version, verifier: release.DefaultVerifier(),
		server: server, token: token, hc: release.NewHTTPClient(10 * time.Minute), now: time.Now, restart: restart,
	}
	switch {
	case getenv("RST_FABRIC_AGENT_AUTO_UPDATE") == "0":
		u.why = "disabled by RST_FABRIC_AGENT_AUTO_UPDATE=0"
	case runtime.GOOS != "linux":
		u.why = "only supported on Linux"
	case !release.IsRelease(Version):
		u.why = "development build"
	case u.dir == "":
		u.why = "no state directory (set StateDirectory= in the systemd unit or RST_FABRIC_AGENT_STATE_DIR)"
	case !u.verifier.HasKeys():
		u.why = "no release public key embedded"
	default:
		u.enabled = true
	}
	return u
}

func (u *updater) binDir() string { return filepath.Join(u.dir, "bin") }

func (u *updater) path(version string) string { return filepath.Join(u.binDir(), stagedName(version)) }

func loadState(dir string) updState {
	var st updState
	b, err := os.ReadFile(filepath.Join(dir, stateFile))
	if err == nil {
		if json.Unmarshal(b, &st) != nil {
			st = updState{}
		}
	}
	// Never trust odd versions from disk as file names.
	for _, v := range []*string{&st.Active, &st.Previous} {
		if !safeVersion.MatchString(*v) || !release.IsRelease(*v) {
			*v = ""
		}
	}
	if st.Active == "" {
		st.Confirmed, st.Attempts = false, 0
	}
	return st
}

func saveState(dir string, st updState) error {
	b, _ := json.MarshalIndent(st, "", "  ")
	tmp := filepath.Join(dir, stateFile+".tmp")
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, stateFile))
}

// rollback abandons st.Active: it is blocked for failedVersionHold and the
// previous confirmed staged version (if any) becomes active again.
func rollback(st updState, now time.Time) updState {
	st.FailedVersion, st.FailedAt = st.Active, now
	st.Active, st.Confirmed, st.Attempts = st.Previous, st.Previous != "", 0
	st.Previous = ""
	return st
}

// selectStaged decides which staged version the installed binary (running
// version `running`) should exec at start. verify must check the staged
// binary of a version (signature, readable). It returns "" to keep running
// the installed binary, and the state to persist.
func selectStaged(running string, st updState, verify func(version string) error, now time.Time) (string, updState) {
	for range 3 { // at most Active and Previous are tried
		switch {
		case st.Active == "":
			return "", st
		case st.Active == running:
			return "", st // we are that version already
		case !release.Newer(st.Active, running):
			// The installed binary was upgraded past the staged one (manual
			// install): staged files are stale.
			slog.Info("staged agent is not newer than the installed one; ignoring it", "staged", st.Active, "installed", running)
			return "", updState{FailedVersion: st.FailedVersion, FailedAt: st.FailedAt}
		}
		if !st.Confirmed {
			st.Attempts++
			if st.Attempts > maxStartAttempts {
				slog.Warn("staged agent never completed a heartbeat; rolling back", "version", st.Active, "starts", st.Attempts-1)
				st = rollback(st, now)
				continue
			}
		}
		if err := verify(st.Active); err != nil {
			slog.Warn("staged agent failed verification; rolling back", "version", st.Active, "err", err)
			st = rollback(st, now)
			continue
		}
		return st.Active, st
	}
	return "", st
}

// cleanup removes staged binaries other than keep (and stray temp files).
func (u *updater) cleanup(keep ...string) {
	ents, err := os.ReadDir(u.binDir())
	if err != nil {
		return
	}
	k := map[string]bool{}
	for _, v := range keep {
		if v != "" {
			k[stagedName(v)] = true
			k[stagedName(v)+".sig"] = true
		}
	}
	for _, e := range ents {
		if !k[e.Name()] {
			_ = os.Remove(filepath.Join(u.binDir(), e.Name()))
		}
	}
}

// openVerified opens a staged binary and checks its detached signature
// over the bytes read from that descriptor. The returned file is what gets
// exec'd (via /proc/self/fd), so the checked bytes are the executed bytes.
func (u *updater) openVerified(version string) (*os.File, error) {
	p := u.path(version)
	sig, err := os.ReadFile(p + ".sig")
	if err != nil {
		return nil, err
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	if err := u.verifier.VerifyReader(release.PurposeFile, io.LimitReader(f, maxAgentSize), sig); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// execStagedAtStart runs before anything else in main. It only returns if
// the current binary should keep running.
func (u *updater) execStagedAtStart(getenv func(string) string) {
	if !u.enabled || getenv(execedEnv) != "" {
		return
	}
	st := loadState(u.dir)
	if st.Active == "" {
		return
	}
	var f *os.File
	verify := func(v string) error {
		if f != nil {
			f.Close()
			f = nil
		}
		var err error
		f, err = u.openVerified(v)
		return err
	}
	target, next := selectStaged(u.running, st, verify, u.now())
	if err := saveState(u.dir, next); err != nil {
		slog.Warn("save update state", "err", err)
		if target != "" && !next.Confirmed {
			// Without a persisted attempt count a crashing build could loop.
			f.Close()
			return
		}
	}
	u.cleanup(next.Active, next.Previous)
	if target == "" {
		if f != nil {
			f.Close()
		}
		return
	}
	slog.Info("starting staged agent", "version", target, "installed", u.running)
	if err := execFile(f, append(os.Environ(), execedEnv+"="+target)); err != nil {
		f.Close()
		slog.Error("exec staged agent failed; continuing with the installed binary", "version", target, "err", err)
		_ = saveState(u.dir, rollback(next, u.now()))
		u.cleanup(next.Previous)
	}
}

// heartbeatOK confirms a freshly staged version after its first successful
// heartbeat and drops the previous binary.
func (u *updater) heartbeatOK() {
	if !u.enabled {
		return
	}
	u.mu.Lock() // stage() rewrites update.json under the same lock
	defer u.mu.Unlock()
	st := loadState(u.dir)
	if st.Active != u.running || st.Confirmed {
		return
	}
	st.Confirmed, st.Attempts, st.Previous = true, 0, ""
	if err := saveState(u.dir, st); err != nil {
		slog.Warn("save update state", "err", err)
		return
	}
	u.cleanup(st.Active)
	slog.Info("agent update confirmed", "version", st.Active)
}

// shouldDownload decides whether to fetch an advertised binary.
func (u *updater) shouldDownload(adv *agentAdvert, st updState, now time.Time) (bool, string) {
	switch {
	case !u.enabled:
		return false, u.why
	case adv == nil:
		return false, "no update advertised"
	case !safeVersion.MatchString(adv.Version) || !release.Newer(adv.Version, u.running):
		return false, "advertised version is not newer"
	case adv.Size <= 0 || adv.Size > maxAgentSize || len(adv.SHA256) != 64:
		return false, "invalid advertisement"
	case adv.ReleaseSig == "":
		return false, reasonNoReleaseSig
	case adv.Version == st.Active:
		return false, "already staged"
	case adv.Version == st.FailedVersion && now.Sub(st.FailedAt) < failedVersionHold:
		return false, "version failed recently"
	case now.Before(u.backoffUntil):
		return false, "backing off after a failed download"
	case u.busy:
		return false, "download in progress"
	}
	return true, ""
}

// offer handles a heartbeat advertisement; the download runs in the
// background and restarts the agent when the binary is staged.
func (u *updater) offer(ctx context.Context, adv *agentAdvert) {
	if adv == nil || !u.enabled {
		return
	}
	u.mu.Lock()
	ok, why := u.shouldDownload(adv, loadState(u.dir), u.now())
	if ok {
		u.busy = true
	}
	warn := why == reasonNoReleaseSig && u.warned != adv.Version
	if warn {
		u.warned = adv.Version // once per offered version, not every heartbeat
	}
	u.mu.Unlock()
	if !ok {
		switch {
		case warn:
			slog.Warn("agent update refused", "version", adv.Version, "reason", why)
		case why != "already staged" && why != "advertised version is not newer":
			slog.Debug("agent update skipped", "version", adv.Version, "reason", why)
		}
		return
	}
	go func() {
		err := u.stage(ctx, adv)
		u.mu.Lock()
		u.busy = false
		if err != nil {
			u.backoff = min(max(2*u.backoff, minBackoff), maxBackoff)
			u.backoffUntil = u.now().Add(u.backoff)
		} else {
			u.backoff = 0
		}
		u.mu.Unlock()
		if err != nil {
			if ctx.Err() == nil {
				slog.Warn("agent update failed", "version", adv.Version, "err", err, "retry_in", u.backoff.String())
			}
			return
		}
		slog.Info("agent update staged; restarting", "version", adv.Version)
		u.restart()
	}()
}

func (u *updater) binaryURL(suffix string) string {
	q := url.Values{"os": {runtime.GOOS}, "arch": {runtime.GOARCH}}
	return u.server + "/api/agent/binary" + suffix + "?" + q.Encode()
}

// authClient adds the node token to every request.
type authTransport struct {
	token string
	base  http.RoundTripper
}

func (t authTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+t.token)
	return t.base.RoundTrip(r)
}

func (u *updater) client() *http.Client {
	base := u.hc.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	c := *u.hc
	c.Transport = authTransport{token: u.token, base: base}
	return &c
}

// stage downloads, verifies and records an advertised binary.
func (u *updater) stage(ctx context.Context, adv *agentAdvert) error {
	// The release statement binds the advertised version and our platform
	// to the SHA-256 the download is checked against below.
	want, err := hex.DecodeString(adv.SHA256)
	if err != nil || len(want) != sha256.Size {
		return fmt.Errorf("agent %s: invalid sha256 %q", adv.Version, adv.SHA256)
	}
	if !release.Newer(adv.Version, u.running) {
		return fmt.Errorf("agent %s is not newer than %s", adv.Version, u.running)
	}
	if err := u.verifier.VerifyAgent(adv.Version, runtime.GOOS, runtime.GOARCH, want, []byte(adv.ReleaseSig)); err != nil {
		return fmt.Errorf("agent %s for %s/%s: release signature: %w", adv.Version, runtime.GOOS, runtime.GOARCH, err)
	}
	if err := os.MkdirAll(u.binDir(), 0o700); err != nil {
		return err
	}
	hc := u.client()
	ua := release.UserAgent("agent", u.running)
	sig, err := release.Fetch(ctx, hc, u.binaryURL(".sig"), ua, release.MaxSignatureSize)
	if err != nil {
		return err
	}
	rnd := make([]byte, 6)
	_, _ = rand.Read(rnd)
	tmp := filepath.Join(u.binDir(), ".tmp-"+hex.EncodeToString(rnd))
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o700)
	if err != nil {
		return err
	}
	defer os.Remove(tmp) // no-op after the rename
	digest, err := release.Download(ctx, hc, u.binaryURL(""), ua, f, adv.Size, strings.ToLower(adv.SHA256))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if err := u.verifier.VerifyDigest(release.PurposeFile, digest, sig); err != nil {
		return fmt.Errorf("downloaded agent %s: %w", adv.Version, err)
	}
	final := u.path(adv.Version)
	if err := os.WriteFile(final+".sig", sig, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, final); err != nil {
		return err
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	st := loadState(u.dir)
	if st.Active != "" && st.Confirmed {
		st.Previous = st.Active // fallback until the new one heartbeats
	}
	st.Active, st.Confirmed, st.Attempts = adv.Version, false, 0
	if err := saveState(u.dir, st); err != nil {
		return err
	}
	u.cleanup(st.Active, st.Previous)
	return nil
}

var errExecUnsupported = errors.New("exec of a staged agent is only supported on Linux")
