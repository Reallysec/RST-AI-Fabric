// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package upgrade

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/release"
)

// fakeDocker simulates the docker CLI against an install directory. An
// "image tarball" is text: one "ref id" pair per line.
type fakeDocker struct {
	mu       sync.Mutex
	dir      string
	images   map[string]string // ref -> id
	byID     map[string]string // id -> ref
	running  string            // version of the running gateway ("" = stopped)
	calls    []string
	restored []byte
	failUp   string // version whose `up -d` fails
	failDump bool   // pg_dump fails
	noDeploy bool   // image has no deploy files
}

func newFakeDocker(dir string) *fakeDocker {
	return &fakeDocker{dir: dir, images: map[string]string{}, byID: map[string]string{}}
}

func (f *fakeDocker) addImage(ref, id string) {
	f.images[ref] = id
	f.byID[id] = ref
}

func (f *fakeDocker) envVersion() string {
	b, _ := os.ReadFile(filepath.Join(f.dir, ".env"))
	return EnvValue(b, "RST_FABRIC_VERSION")
}

func (f *fakeDocker) Run(ctx context.Context, dir string, stdin io.Reader, stdout io.Writer, name string, args ...string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	line := strings.Join(args, " ")
	f.calls = append(f.calls, line)
	switch {
	case strings.HasPrefix(line, "image inspect"):
		ref := args[len(args)-1]
		id, ok := f.images[ref]
		if !ok {
			return errors.New("no such image")
		}
		// A fake image has one layer whose diff ID is its ID.
		fmt.Fprintln(stdout, id)
	case strings.HasPrefix(line, "load -i "):
		b, err := os.ReadFile(args[2])
		if err != nil {
			return err
		}
		zr, err := gzip.NewReader(bytes.NewReader(b))
		if err != nil {
			return err
		}
		txt, _ := io.ReadAll(zr)
		for _, l := range strings.Split(strings.TrimSpace(string(txt)), "\n") {
			ref, id, _ := strings.Cut(l, " ")
			f.addImage(ref, id)
		}
	case strings.HasPrefix(line, "create "), strings.HasPrefix(line, "rm -f"):
	case strings.HasPrefix(line, "cp "):
		if f.noDeploy {
			return errors.New("no such path")
		}
		dst := args[len(args)-1]
		// The container was created from the newest loaded server image.
		var ver string
		for ref := range f.images {
			if v, ok := strings.CutPrefix(ref, ServerImage+":"); ok && release.Newer(v, ver) {
				ver = v
			}
		}
		_ = os.WriteFile(filepath.Join(dst, "docker-compose.yml"), []byte("compose "+ver+"\n"), 0o644)
		_ = os.WriteFile(filepath.Join(dst, UpdaterBinary), []byte("updater "+ver), 0o755)
	case strings.Contains(line, "-tAc"):
		fmt.Fprint(stdout, "123456\n")
	case strings.HasPrefix(line, "compose exec -T postgres pg_dump"):
		if f.failDump {
			return errors.New("pg_dump: connection lost")
		}
		if f.running != "" {
			return errors.New("dump taken while the gateway is serving traffic")
		}
		fmt.Fprintf(stdout, "DUMP-OF-%s", f.envVersion())
	case strings.HasPrefix(line, "compose exec -T postgres pg_restore"):
		f.restored, _ = io.ReadAll(stdin)
	case strings.HasPrefix(line, "compose exec -T postgres psql"):
	case line == "compose up -d":
		v := f.envVersion()
		if v == f.failUp {
			return errors.New("container failed to start")
		}
		f.running = v
	case line == "compose stop rst-ai-fabric":
		f.running = ""
	case line == "compose start rst-ai-fabric":
		f.running = f.envVersion()
	default:
		return fmt.Errorf("unexpected docker %s", line)
	}
	return nil
}

func (f *fakeDocker) called(prefix string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			return true
		}
	}
	return false
}

type keypair struct {
	priv ed25519.PrivateKey
	v    *release.Verifier
}

func newKeypair(t *testing.T) keypair {
	t.Helper()
	pub, privPEM, err := release.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	priv, err := release.ParsePrivateKey(privPEM)
	if err != nil {
		t.Fatal(err)
	}
	v, err := release.NewVerifier(pub)
	if err != nil {
		t.Fatal(err)
	}
	return keypair{priv, v}
}

func (k keypair) sign(b []byte, purpose string) []byte {
	d := sha256.Sum256(b)
	return release.SignDigest(k.priv, purpose, d[:])
}

func gz(t *testing.T, b []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	w.Write(b)
	w.Close()
	return buf.Bytes()
}

const (
	pgRef = "postgres:17-alpine"
	pgID  = "sha256:1111111111111111111111111111111111111111111111111111111111111111"
	oldID = "sha256:2222222222222222222222222222222222222222222222222222222222222222"
	newID = "sha256:3333333333333333333333333333333333333333333333333333333333333333"
)

// setup creates an install dir at version 1.2.0 with the old images loaded.
func setup(t *testing.T) (*Runner, *fakeDocker, string) {
	t.Helper()
	dir := t.TempDir()
	env := "POSTGRES_PASSWORD=secret\nRST_FABRIC_PORT=8080\nRST_FABRIC_VERSION=1.2.0\nCOMPOSE_PROJECT_NAME=rst-ai-fabric\n"
	os.WriteFile(filepath.Join(dir, ".env"), []byte(env), 0o600)
	os.WriteFile(filepath.Join(dir, "docker-compose.yml"), []byte("compose 1.2.0\n"), 0o644)
	fd := newFakeDocker(dir)
	fd.addImage(pgRef, pgID)
	fd.addImage(ServerImage+":1.2.0", oldID)
	fd.running = "1.2.0"
	exe := filepath.Join(dir, "bin-updater")
	os.WriteFile(exe, []byte("updater 1.2.0"), 0o755)
	clock := time.Date(2026, 11, 9, 10, 0, 0, 0, time.UTC)
	var cmu sync.Mutex
	r := &Runner{
		InstallDir: dir, Arch: "amd64", Version: "1.2.0", Cmd: fd, ExePath: exe,
		Poll: time.Millisecond, HealthTimeout: 50 * time.Millisecond,
		Now: func() time.Time {
			cmu.Lock()
			defer cmu.Unlock()
			clock = clock.Add(10 * time.Millisecond)
			return clock
		},
		Health: func(context.Context) (int, string, error) {
			fd.mu.Lock()
			defer fd.mu.Unlock()
			if fd.running == "" {
				return 0, "", errors.New("connection refused")
			}
			return 200, fd.running, nil
		},
	}
	if err := r.Prepare(-1); err != nil {
		t.Fatal(err)
	}
	return r, fd, dir
}

// releaseSite serves a signed manifest for 1.3.0 with the server image and
// the (unchanged) postgres image.
type releaseSite struct {
	*httptest.Server
	hits     map[string]int
	mu       sync.Mutex
	badImage bool
}

func newReleaseSite(t *testing.T, k keypair) *releaseSite {
	t.Helper()
	srvImg := gz(t, []byte(ServerImage+":1.3.0 "+newID+"\n"))
	pgImg := gz(t, []byte(pgRef+" "+pgID+"\n"))
	hexsum := func(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }
	m := release.Manifest{
		Schema: 1, Product: release.Product, Version: "1.3.0", PublishedAt: time.Now().UTC(),
		Packages: []release.Artifact{
			{Kind: "image", OS: "linux", Arch: "amd64", URL: "1.3.0/server.image.tar.gz", Size: int64(len(srvImg)), SHA256: hexsum(srvImg), Name: ServerImage, Tag: "1.3.0", RootFS: release.RootFSDigest([]string{newID})},
			{Kind: "image", OS: "linux", Arch: "amd64", URL: "images/pg.image.tar.gz", Size: int64(len(pgImg)), SHA256: hexsum(pgImg), Name: "postgres", Tag: "17-alpine", RootFS: release.RootFSDigest([]string{pgID})},
		},
	}
	mb, _ := json.Marshal(m)
	files := map[string][]byte{
		"/releases/latest.json":                   mb,
		"/releases/latest.json.sig":               k.sign(mb, release.PurposeManifest),
		"/releases/1.3.0/server.image.tar.gz":     srvImg,
		"/releases/1.3.0/server.image.tar.gz.sig": k.sign(srvImg, release.PurposeFile),
		"/releases/images/pg.image.tar.gz":        pgImg,
		"/releases/images/pg.image.tar.gz.sig":    k.sign(pgImg, release.PurposeFile),
	}
	s := &releaseSite{hits: map[string]int{}}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.hits[r.URL.Path]++
		bad := s.badImage
		s.mu.Unlock()
		b, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if bad && strings.HasSuffix(r.URL.Path, "server.image.tar.gz.sig") {
			b = k.sign([]byte("something else"), release.PurposeFile)
		}
		w.Write(b)
	}))
	t.Cleanup(s.Close)
	return s
}

func useSite(t *testing.T, r *Runner, site *releaseSite) {
	envPath := filepath.Join(r.InstallDir, ".env")
	b, _ := os.ReadFile(envPath)
	os.WriteFile(envPath, SetEnv(b, "RST_FABRIC_UPDATE_URL", site.URL+"/releases/latest.json"), 0o600)
}

func req(source, version string) *Request {
	return &Request{ID: NewID(), Source: source, Version: version, RequestedBy: "admin", RequestedAt: time.Now()}
}

func stepState(j Job, key string) string {
	for _, s := range j.Steps {
		if s.Key == key {
			return s.State
		}
	}
	return ""
}

func TestOnlineUpgradeSkipsUnchangedPostgres(t *testing.T) {
	k := newKeypair(t)
	r, fd, dir := setup(t)
	r.Verifier = k.v
	site := newReleaseSite(t, k)
	useSite(t, r, site)

	j := r.Execute(context.Background(), req(SourceOnline, "1.3.0"))
	if j.State != StateSucceeded {
		t.Fatalf("state %s: %s", j.State, j.Error)
	}
	if site.hits["/releases/images/pg.image.tar.gz"] != 0 {
		t.Error("unchanged postgres image was downloaded")
	}
	if site.hits["/releases/1.3.0/server.image.tar.gz"] != 1 {
		t.Error("server image not downloaded")
	}
	if j.From != "1.2.0" || j.To != "1.3.0" || j.Downloaded == 0 {
		t.Errorf("job = %+v", j)
	}
	env, _ := os.ReadFile(filepath.Join(dir, ".env"))
	if EnvValue(env, "RST_FABRIC_VERSION") != "1.3.0" || EnvValue(env, "POSTGRES_PASSWORD") != "secret" {
		t.Errorf(".env = %s", env)
	}
	compose, _ := os.ReadFile(filepath.Join(dir, "docker-compose.yml"))
	if string(compose) != "compose 1.3.0\n" {
		t.Errorf("compose = %q", compose)
	}
	if _, err := os.Stat(filepath.Join(dir, "docker-compose.yml.bak-1.2.0")); err != nil {
		t.Error("old compose not kept")
	}
	dump, _ := os.ReadFile(filepath.Join(dir, "backups", j.Backup))
	if string(dump) != "DUMP-OF-1.2.0" {
		t.Errorf("backup = %q (%s)", dump, j.Backup)
	}
	if fd.running != "1.3.0" {
		t.Errorf("running %q", fd.running)
	}
	exe, _ := os.ReadFile(r.ExePath)
	if string(exe) != "updater 1.3.0" || !r.Restart {
		t.Errorf("updater not self-updated: %q restart=%v", exe, r.Restart)
	}
	if _, err := os.Stat(filepath.Join(dir, ".upgrade")); !os.IsNotExist(err) {
		t.Error("work dir not cleaned")
	}
	st, _ := r.Shared().ReadStatus()
	if st == nil || st.Job == nil || st.Job.State != StateSucceeded {
		t.Fatalf("status.json = %+v", st)
	}
	for _, s := range st.Job.Steps {
		if s.State != StepDone {
			t.Errorf("step %s = %s", s.Key, s.State)
		}
	}
}

func TestOnlineUpgradeRollsBackWhenUnhealthy(t *testing.T) {
	k := newKeypair(t)
	r, fd, dir := setup(t)
	r.Verifier = k.v
	useSite(t, r, newReleaseSite(t, k))
	health := r.Health
	r.Health = func(ctx context.Context) (int, string, error) {
		code, v, err := health(ctx)
		if v == "1.3.0" {
			return 500, v, nil // new version starts but never becomes healthy
		}
		return code, v, err
	}
	envBefore, _ := os.ReadFile(filepath.Join(dir, ".env"))

	j := r.Execute(context.Background(), req(SourceOnline, "1.3.0"))
	if j.State != StateRolledBack {
		t.Fatalf("state %s: %s", j.State, j.Error)
	}
	if stepState(j, StepHealth) != StepFailed || stepState(j, StepRollback) != StepDone {
		t.Errorf("steps = %+v", j.Steps)
	}
	envAfter, _ := os.ReadFile(filepath.Join(dir, ".env"))
	if !bytes.Equal(envBefore, envAfter) {
		t.Errorf(".env not restored: %s", envAfter)
	}
	compose, _ := os.ReadFile(filepath.Join(dir, "docker-compose.yml"))
	if string(compose) != "compose 1.2.0\n" {
		t.Errorf("compose not restored: %q", compose)
	}
	if string(fd.restored) != "DUMP-OF-1.2.0" {
		t.Errorf("database restored from %q", fd.restored)
	}
	if fd.running != "1.2.0" {
		t.Errorf("running %q", fd.running)
	}
	if r.Restart {
		t.Error("updater must not self-update after a failed upgrade")
	}
	if !strings.Contains(j.Error, "没有正常启动") {
		t.Errorf("error = %q", j.Error)
	}
}

func TestOnlineUpgradeRejectsBadImageSignature(t *testing.T) {
	k := newKeypair(t)
	r, fd, dir := setup(t)
	r.Verifier = k.v
	site := newReleaseSite(t, k)
	site.badImage = true
	useSite(t, r, site)

	j := r.Execute(context.Background(), req(SourceOnline, "1.3.0"))
	if j.State != StateFailed || stepState(j, StepDownload) != StepFailed {
		t.Fatalf("state %s steps %+v", j.State, j.Steps)
	}
	if fd.called("load") || fd.called("compose up") || fd.called("compose exec -T postgres pg_dump") {
		t.Errorf("acted on an unverified image: %v", fd.calls)
	}
	env, _ := os.ReadFile(filepath.Join(dir, ".env"))
	if EnvValue(env, "RST_FABRIC_VERSION") != "1.2.0" {
		t.Error("version changed")
	}
}

func TestOnlineUpgradeRejectsVersionMismatchAndDowngrade(t *testing.T) {
	k := newKeypair(t)
	r, fd, _ := setup(t)
	r.Verifier = k.v
	useSite(t, r, newReleaseSite(t, k))

	if j := r.Execute(context.Background(), req(SourceOnline, "1.4.0")); j.State != StateFailed || !strings.Contains(j.Error, "1.3.0") {
		t.Errorf("mismatch: %s %s", j.State, j.Error)
	}
	if j := r.Execute(context.Background(), req(SourceOnline, "1.1.0")); j.State != StateFailed || !strings.Contains(j.Error, "降级") {
		t.Errorf("downgrade: %s %s", j.State, j.Error)
	}
	if fd.called("load") {
		t.Error("loaded images")
	}
}

func TestUpgradeFailsCleanlyWithoutDeployFiles(t *testing.T) {
	k := newKeypair(t)
	r, fd, _ := setup(t)
	r.Verifier = k.v
	fd.noDeploy = true
	useSite(t, r, newReleaseSite(t, k))
	j := r.Execute(context.Background(), req(SourceOnline, "1.3.0"))
	if j.State != StateFailed || stepState(j, StepLoad) != StepFailed || fd.called("compose up") {
		t.Fatalf("state %s steps %+v", j.State, j.Steps)
	}
}

func TestRollbackWhenNewVersionDoesNotStart(t *testing.T) {
	k := newKeypair(t)
	r, fd, _ := setup(t)
	r.Verifier = k.v
	fd.failUp = "1.3.0"
	useSite(t, r, newReleaseSite(t, k))
	j := r.Execute(context.Background(), req(SourceOnline, "1.3.0"))
	if j.State != StateRolledBack || stepState(j, StepSwitch) != StepFailed || fd.running != "1.2.0" {
		t.Fatalf("state %s running %q steps %+v", j.State, fd.running, j.Steps)
	}
}

// offlinePackage builds rst-ai-fabric-<v>-linux-<arch>.tar.gz.
func offlinePackage(t *testing.T, version, arch string, images []byte, extra ...string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	top := "rst-ai-fabric-" + version + "-linux-" + arch
	add := func(name string, b []byte) {
		tw.WriteHeader(&tar.Header{Name: top + "/" + name, Mode: 0o644, Size: int64(len(b)), Typeflag: tar.TypeReg})
		tw.Write(b)
	}
	tw.WriteHeader(&tar.Header{Name: top + "/", Mode: 0o755, Typeflag: tar.TypeDir})
	add("docker-compose.yml", []byte("compose\n"))
	add(".env.example", []byte("POSTGRES_PASSWORD=change-me\nRST_FABRIC_VERSION="+version+"\n"))
	add("images.tar.gz", images)
	add("install.sh", []byte("#!/bin/sh\n"))
	for i := 0; i+1 < len(extra); i += 2 { // name, content pairs
		add(extra[i], []byte(extra[i+1]))
	}
	tw.Close()
	zw.Close()
	return buf.Bytes()
}

func placePackage(t *testing.T, r *Runner, pkg, sig []byte) {
	t.Helper()
	d := r.Shared()
	os.WriteFile(d.Path(PackageFile), pkg, 0o600)
	os.WriteFile(d.Path(SigFile), sig, 0o600)
}

func TestOfflineUpgrade(t *testing.T) {
	k := newKeypair(t)
	r, fd, dir := setup(t)
	r.Verifier = k.v
	images := gz(t, []byte(ServerImage+":1.3.0 "+newID+"\n"+pgRef+" "+pgID+"\n"))
	pkg := offlinePackage(t, "1.3.0", "amd64", images)
	placePackage(t, r, pkg, k.sign(pkg, release.PurposeFile))

	info, err := ScanPackage(r.Shared().Path(PackageFile), nil)
	if err != nil || info.Version != "1.3.0" || info.Arch != "amd64" {
		t.Fatalf("ScanPackage = %+v, %v", info, err)
	}

	j := r.Execute(context.Background(), req(SourceOffline, "1.3.0"))
	if j.State != StateSucceeded {
		t.Fatalf("state %s: %s", j.State, j.Error)
	}
	if fd.running != "1.3.0" || j.Downloaded != 0 {
		t.Errorf("running %q downloaded %d", fd.running, j.Downloaded)
	}
	if _, err := os.Stat(r.Shared().Path(PackageFile)); !os.IsNotExist(err) {
		t.Error("uploaded package not removed after success")
	}
	env, _ := os.ReadFile(filepath.Join(dir, ".env"))
	if EnvValue(env, "RST_FABRIC_VERSION") != "1.3.0" {
		t.Error("version not switched")
	}
}

func TestOfflineUpgradeRejectsTamperedOrForeignPackage(t *testing.T) {
	k := newKeypair(t)
	r, fd, _ := setup(t)
	r.Verifier = k.v
	images := gz(t, []byte(ServerImage+":1.3.0 "+newID+"\n"))

	pkg := offlinePackage(t, "1.3.0", "amd64", images)
	sig := k.sign(pkg, release.PurposeFile)
	pkg[len(pkg)/2] ^= 0xff
	placePackage(t, r, pkg, sig)
	if j := r.Execute(context.Background(), req(SourceOffline, "1.3.0")); j.State != StateFailed || stepState(j, StepVerify) != StepFailed {
		t.Errorf("tampered: %s %+v", j.State, j.Steps)
	}

	arm := offlinePackage(t, "1.3.0", "arm64", images)
	placePackage(t, r, arm, k.sign(arm, release.PurposeFile))
	if j := r.Execute(context.Background(), req(SourceOffline, "1.3.0")); j.State != StateFailed || !strings.Contains(j.Error, "arm64") {
		t.Errorf("foreign arch: %s %s", j.State, j.Error)
	}

	other := newKeypair(t)
	pkg = offlinePackage(t, "1.3.0", "amd64", images)
	placePackage(t, r, pkg, other.sign(pkg, release.PurposeFile))
	if j := r.Execute(context.Background(), req(SourceOffline, "1.3.0")); j.State != StateFailed {
		t.Errorf("foreign key: %s", j.State)
	}
	if fd.called("load") {
		t.Error("loaded images from a rejected package")
	}
}

func TestLoadMarksInterruptedJob(t *testing.T) {
	r, fd, _ := setup(t)
	fd.running = "" // paused for the backup when the updater died
	r.Shared().WriteStatus(&Status{Job: &Job{ID: "abc", State: StateRunning, Steps: []Step{
		{Key: StepBackup, State: StepActive}, {Key: StepSwitch, State: StepPending}}}})
	r.Load()
	st, _ := r.Shared().ReadStatus()
	if st.Job.State != StateInterrupted || st.Job.Steps[0].State != StepFailed || !st.Fresh(r.now()) {
		t.Errorf("status = %+v", st.Job)
	}
	if fd.running != "1.2.0" {
		t.Errorf("paused gateway not restarted: running %q", fd.running)
	}

	// Interrupted after the switch started: leave the gateway to the admin.
	r2, fd2, _ := setup(t)
	fd2.running = ""
	r2.Shared().WriteStatus(&Status{Job: &Job{ID: "abd", State: StateRunning, Steps: []Step{
		{Key: StepBackup, State: StepDone}, {Key: StepSwitch, State: StepActive}}}})
	r2.Load()
	if fd2.called("compose start") {
		t.Error("restarted the gateway in the middle of a switch")
	}
}

func TestBackupPausesGatewayAndResumesOnFailure(t *testing.T) {
	k := newKeypair(t)
	r, fd, dir := setup(t)
	r.Verifier = k.v
	fd.failDump = true
	images := gz(t, []byte(ServerImage+":1.3.0 "+newID+"\n"))
	pkg := offlinePackage(t, "1.3.0", "amd64", images)
	placePackage(t, r, pkg, k.sign(pkg, release.PurposeFile))

	j := r.Execute(context.Background(), req(SourceOffline, "1.3.0"))
	if j.State != StateFailed || stepState(j, StepBackup) != StepFailed {
		t.Fatalf("state %s steps %+v", j.State, j.Steps)
	}
	if !fd.called("compose stop rst-ai-fabric") || fd.running != "1.2.0" {
		t.Errorf("gateway not paused and resumed: running %q calls %v", fd.running, fd.calls)
	}
	if fd.called("compose up") {
		t.Error("switched after a failed backup")
	}
	env, _ := os.ReadFile(filepath.Join(dir, ".env"))
	if EnvValue(env, "RST_FABRIC_VERSION") != "1.2.0" {
		t.Error("version changed")
	}
	if entries, _ := os.ReadDir(filepath.Join(dir, "backups")); len(entries) != 0 {
		t.Errorf("partial backup left: %v", entries)
	}
}

func TestOfflineUpgradeEnforcesMinUpgradeFrom(t *testing.T) {
	k := newKeypair(t)
	r, fd, _ := setup(t)
	r.Verifier = k.v
	images := gz(t, []byte(ServerImage+":1.3.0 "+newID+"\n"))
	pkg := offlinePackage(t, "1.3.0", "amd64", images, MinUpgradeFile, "1.2.5\n")
	placePackage(t, r, pkg, k.sign(pkg, release.PurposeFile))
	if info, err := ScanPackage(r.Shared().Path(PackageFile), nil); err != nil || info.MinUpgradeFrom != "1.2.5" {
		t.Fatalf("ScanPackage = %+v, %v", info, err)
	}
	j := r.Execute(context.Background(), req(SourceOffline, "1.3.0"))
	if j.State != StateFailed || !strings.Contains(j.Error, "1.2.5") {
		t.Fatalf("state %s: %s", j.State, j.Error)
	}
	if fd.called("load") || fd.called("compose stop") {
		t.Errorf("acted on a package this version may not upgrade to: %v", fd.calls)
	}

	pkg = offlinePackage(t, "1.3.0", "amd64", images, MinUpgradeFile, "1.2.0")
	placePackage(t, r, pkg, k.sign(pkg, release.PurposeFile))
	if j := r.Execute(context.Background(), req(SourceOffline, "1.3.0")); j.State != StateSucceeded {
		t.Fatalf("allowed start version: %s %s", j.State, j.Error)
	}

	bad := offlinePackage(t, "1.3.0", "amd64", images, MinUpgradeFile, "soon")
	path := filepath.Join(t.TempDir(), "p.tar.gz")
	os.WriteFile(path, bad, 0o600)
	if _, err := ScanPackage(path, nil); !errors.Is(err, ErrNotPackage) {
		t.Errorf("bad %s accepted: %v", MinUpgradeFile, err)
	}
}

func TestOfflineUpgradeChecksDiskSpace(t *testing.T) {
	k := newKeypair(t)
	r, fd, _ := setup(t)
	r.Verifier = k.v
	images := gz(t, []byte(ServerImage+":1.3.0 "+newID+"\n"))
	pkg := offlinePackage(t, "1.3.0", "amd64", images)
	placePackage(t, r, pkg, k.sign(pkg, release.PurposeFile))
	diskFree = func(string) (uint64, bool) { return 1 << 20, true }
	t.Cleanup(func() { diskFree = freeBytes })

	j := r.Execute(context.Background(), req(SourceOffline, "1.3.0"))
	if j.State != StateFailed || stepState(j, StepVerify) != StepFailed || !strings.Contains(j.Error, "磁盘剩余") {
		t.Fatalf("state %s: %s", j.State, j.Error)
	}
	if fd.called("load") {
		t.Error("loaded images")
	}
}

func TestRequestRoundTrip(t *testing.T) {
	d := Dir(t.TempDir())
	os.MkdirAll(d.Path(SpoolDir), 0o700)
	if r, err := d.TakeRequest(); r != nil || err != nil {
		t.Fatalf("empty spool: %v %v", r, err)
	}
	in := req(SourceOnline, "1.3.0")
	if err := d.WriteRequest(in); err != nil {
		t.Fatal(err)
	}
	if err := d.WriteRequest(in); err == nil {
		t.Error("second pending request accepted")
	}
	out, err := d.TakeRequest()
	if err != nil || out.ID != in.ID || out.Version != "1.3.0" {
		t.Fatalf("took %+v, %v", out, err)
	}
	if d.PendingRequest() {
		t.Error("request not removed")
	}

	for _, bad := range []string{
		`{"id":"x","source":"online","version":"1.3.0"}`,
		`{"id":"0123456789abcdef","source":"shell","version":"1.3.0"}`,
		`{"id":"0123456789abcdef","source":"online","version":"1.3.0+$(reboot)"}`,
		`not json`,
	} {
		os.WriteFile(d.Path(RequestFile), []byte(bad), 0o600)
		if r, err := d.TakeRequest(); err == nil {
			t.Errorf("accepted %s: %+v", bad, r)
		}
		if d.PendingRequest() {
			t.Errorf("invalid request %s left behind", bad)
		}
	}
}

func TestEnvHelpers(t *testing.T) {
	env := []byte("# RST_FABRIC_VERSION=old\nA=1\r\nRST_FABRIC_VERSION=\"1.2.0\"\nRST_FABRIC_UPDATE_URL=\n")
	if v := EnvValue(env, "RST_FABRIC_VERSION"); v != "1.2.0" {
		t.Errorf("version %q", v)
	}
	if v, ok := EnvLookup(env, "RST_FABRIC_UPDATE_URL"); !ok || v != "" {
		t.Errorf("empty value: %q %v", v, ok)
	}
	if _, ok := EnvLookup(env, "MISSING"); ok {
		t.Error("missing key found")
	}
	out := string(SetEnv(env, "RST_FABRIC_VERSION", "1.3.0"))
	if !strings.Contains(out, "# RST_FABRIC_VERSION=old\n") || !strings.Contains(out, "\nRST_FABRIC_VERSION=1.3.0\n") || !strings.Contains(out, "A=1\r\n") {
		t.Errorf("SetEnv = %q", out)
	}
	if out := string(SetEnv([]byte("A=1"), "B", "2")); out != "A=1\nB=2\n" {
		t.Errorf("append = %q", out)
	}
}

func TestPruneBackups(t *testing.T) {
	r, _, dir := setup(t)
	r.KeepBackups = 2
	b := filepath.Join(dir, "backups")
	for i, n := range []string{"upgrade-a.dump", "upgrade-b.dump", "upgrade-c.dump", "daily.dump"} {
		p := filepath.Join(b, n)
		os.WriteFile(p, []byte("x"), 0o600)
		ts := time.Now().Add(time.Duration(i) * time.Hour)
		os.Chtimes(p, ts, ts)
	}
	r.pruneBackups()
	left, _ := os.ReadDir(b)
	var names []string
	for _, e := range left {
		names = append(names, e.Name())
	}
	if strings.Join(names, ",") != "daily.dump,upgrade-b.dump,upgrade-c.dump" {
		t.Errorf("left %v", names)
	}
}

func TestUpgradeMovesLegacyUpdateURL(t *testing.T) {
	k := newKeypair(t)
	r, _, dir := setup(t)
	r.Verifier = k.v
	envPath := filepath.Join(dir, ".env")
	b, _ := os.ReadFile(envPath)
	os.WriteFile(envPath, append(SetEnv(b, "RST_FABRIC_UPDATE_URL", release.LegacyUpdateURL), []byte("OTHER=1\n")...), 0o600)

	images := gz(t, []byte(ServerImage+":1.3.0 "+newID+"\n"))
	pkg := offlinePackage(t, "1.3.0", "amd64", images)
	placePackage(t, r, pkg, k.sign(pkg, release.PurposeFile))
	if j := r.Execute(context.Background(), req(SourceOffline, "1.3.0")); j.State != StateSucceeded {
		t.Fatalf("state %s: %s", j.State, j.Error)
	}
	env, _ := os.ReadFile(envPath)
	if EnvValue(env, "RST_FABRIC_UPDATE_URL") != release.DefaultUpdateURL || EnvValue(env, "OTHER") != "1" || EnvValue(env, "RST_FABRIC_VERSION") != "1.3.0" {
		t.Fatalf("legacy URL not moved: %s", env)
	}
}

func TestUpgradeKeepsCustomUpdateURL(t *testing.T) {
	k := newKeypair(t)
	r, _, dir := setup(t)
	r.Verifier = k.v
	site := newReleaseSite(t, k)
	useSite(t, r, site) // a mirror URL
	if j := r.Execute(context.Background(), req(SourceOnline, "1.3.0")); j.State != StateSucceeded {
		t.Fatalf("state %s: %s", j.State, j.Error)
	}
	env, _ := os.ReadFile(filepath.Join(dir, ".env"))
	if EnvValue(env, "RST_FABRIC_UPDATE_URL") != site.URL+"/releases/latest.json" {
		t.Fatalf("custom URL changed: %s", env)
	}
}
