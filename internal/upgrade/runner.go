// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package upgrade

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/release"
)

// Names fixed by deploy/docker-compose.yml and the Dockerfile.
const (
	ServerImage   = "rst-ai-fabric"
	ServerService = "rst-ai-fabric"
	DBService     = "postgres"
	DBUser        = "fabric"
	DBName        = "fabric"
	// DeployDirInImage holds docker-compose.yml, .env.example and the
	// updater binary of that release (see Dockerfile).
	DeployDirInImage = "/usr/local/share/rst-ai-fabric/deploy"
	UpdaterBinary    = "rst-ai-fabric-updater"
	backupPrefix     = "upgrade-"
)

// Commander runs external commands (docker). Tests substitute a fake.
type Commander interface {
	Run(ctx context.Context, dir string, stdin io.Reader, stdout io.Writer, name string, args ...string) error
}

// ExecCommander runs commands with os/exec; a failure includes the tail of
// stderr.
type ExecCommander struct{}

func (ExecCommander) Run(ctx context.Context, dir string, stdin io.Reader, stdout io.Writer, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir, cmd.Stdin, cmd.Stdout = dir, stdin, stdout
	var stderr tailBuffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			return fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
		}
		return fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, msg)
	}
	return nil
}

// tailBuffer keeps the last 2 KB written.
type tailBuffer struct{ b []byte }

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if len(t.b) > 2048 {
		t.b = t.b[len(t.b)-2048:]
	}
	return len(p), nil
}
func (t *tailBuffer) String() string { return string(t.b) }

// Runner executes upgrade jobs on the gateway host.
type Runner struct {
	InstallDir string // holds .env and docker-compose.yml
	Arch       string // linux architecture of this host (runtime.GOARCH)
	Version    string // updater version, reported in status.json
	Verifier   *release.Verifier
	HTTP       *http.Client
	Cmd        Commander
	// Health probes the gateway; nil uses GET http://127.0.0.1:<port>/healthz.
	Health        func(ctx context.Context) (status int, version string, err error)
	HealthTimeout time.Duration // default 5 minutes
	KeepBackups   int           // upgrade backups kept (default 3)
	// ExePath is the running updater binary, replaced by the release's
	// updater after a successful upgrade ("" disables self-update).
	ExePath string
	Now     func() time.Time
	// Poll is the health probe interval (default 2s).
	Poll time.Duration

	mu     sync.Mutex
	status Status
	// Restart is set when the updater binary was replaced and should exit
	// so systemd starts the new one.
	Restart bool
}

// Shared is the directory shared with the gateway.
func (r *Runner) Shared() Dir { return Dir(filepath.Join(r.InstallDir, "updater")) }

func (r *Runner) workDir() string   { return filepath.Join(r.InstallDir, ".upgrade") }
func (r *Runner) backupDir() string { return filepath.Join(r.InstallDir, "backups") }

func (r *Runner) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func (r *Runner) cmd() Commander {
	if r.Cmd == nil {
		return ExecCommander{}
	}
	return r.Cmd
}

func (r *Runner) verifier() *release.Verifier {
	if r.Verifier == nil {
		return release.DefaultVerifier()
	}
	return r.Verifier
}

// Prepare creates the shared layout. spoolOwner (uid/gid of the gateway
// container user) gets the spool; -1 skips chown (tests, non-Linux).
func (r *Runner) Prepare(spoolOwner int) error {
	d := r.Shared()
	if err := os.MkdirAll(string(d), 0o755); err != nil {
		return err
	}
	if err := d.prepareSpool(spoolOwner); err != nil {
		return err
	}
	for _, p := range []string{r.workDir(), r.backupDir()} {
		if err := os.MkdirAll(p, 0o700); err != nil {
			return err
		}
	}
	return nil
}

// Load reads status.json and marks a job left running by a previous
// process as interrupted.
func (r *Runner) Load() {
	st, err := r.Shared().ReadStatus()
	if err != nil {
		slog.Warn("status.json unreadable; starting fresh", "err", err)
	}
	r.mu.Lock()
	if st != nil {
		r.status = *st
	}
	restart := false
	if j := r.status.Job; j != nil && j.State == StateRunning {
		now := r.now()
		j.State, j.FinishedAt = StateInterrupted, &now
		j.Error = "升级助手在升级过程中被中断（主机重启或服务被停止），请按《部署运维手册》检查版本与数据"
		started := map[string]bool{}
		for i := range j.Steps {
			if j.Steps[i].State == StepActive {
				j.Steps[i].State = StepFailed
			}
			started[j.Steps[i].Key] = j.Steps[i].State != StepPending
		}
		// Interrupted during the backup: the old gateway was paused and nothing
		// was switched yet, so it is safe (and needed) to start it again.
		restart = started[StepBackup] && !started[StepSwitch]
	}
	r.mu.Unlock()
	if restart {
		if err := r.compose(context.Background(), nil, io.Discard, "start", ServerService); err != nil {
			slog.Error("restart gateway paused by the interrupted upgrade", "err", err)
		} else {
			slog.Info("restarted the gateway paused by the interrupted upgrade")
		}
	}
	r.Heartbeat()
}

// Heartbeat rewrites status.json with a fresh timestamp.
func (r *Runner) Heartbeat() { r.update(func(*Status) {}) }

// Status returns a copy of the current status.
func (r *Runner) Status() Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	st := r.status
	if st.Job != nil {
		j := *st.Job
		j.Steps = append([]Step(nil), j.Steps...)
		st.Job = &j
	}
	return st
}

func (r *Runner) update(fn func(*Status)) {
	r.mu.Lock()
	fn(&r.status)
	r.status.UpdaterVersion = r.Version
	r.status.HeartbeatAt = r.now().UTC()
	st := r.status
	err := r.Shared().WriteStatus(&st)
	r.mu.Unlock()
	if err != nil {
		slog.Warn("write status.json", "err", err)
	}
}

// failure is an error with a user-facing message (shown in the console).
type failure struct {
	msg string
	err error
}

func (f *failure) Error() string {
	if f.err == nil {
		return f.msg
	}
	return f.msg + ": " + f.err.Error()
}
func (f *failure) Unwrap() error { return f.err }

func fail(err error, format string, args ...any) error {
	return &failure{msg: fmt.Sprintf(format, args...), err: err}
}

// job holds per-run state.
type job struct {
	req      *Request
	env      []byte // .env as found
	envMode  os.FileMode
	compose  []byte // docker-compose.yml as found
	from     string
	work     string
	manifest *release.Manifest
	base     *url.URL
	fetch    []release.Artifact
	images   []string          // tarballs to docker load
	expectID map[string]string // image ref -> image identity (online, see release.RootFSDigest)
	deploy   string            // deploy files extracted from the new image
	backup   string            // backup path
	paused   bool              // the running gateway was stopped for the backup
	switched bool
}

// Execute runs one upgrade request to completion and returns the final job.
func (r *Runner) Execute(ctx context.Context, req *Request) Job {
	start := r.now().UTC()
	steps := []Step{}
	for _, k := range []string{StepVerify, StepDownload, StepLoad, StepBackup, StepSwitch, StepHealth} {
		steps = append(steps, Step{Key: k, State: StepPending})
	}
	r.update(func(st *Status) {
		st.Job = &Job{
			ID: req.ID, Source: req.Source, To: req.Version, RequestedBy: req.RequestedBy,
			State: StateRunning, Steps: steps, StartedAt: start,
		}
	})
	slog.Info("upgrade started", "id", req.ID, "source", req.Source, "to", req.Version, "by", req.RequestedBy)

	j := &job{req: req, work: r.workDir()}
	err := r.run(ctx, j)
	state := StateSucceeded
	if err != nil {
		state = StateFailed
		slog.Error("upgrade failed", "id", req.ID, "err", err)
		if j.paused && !j.switched {
			// Nothing was changed yet: bring the old gateway back.
			if rerr := r.compose(context.WithoutCancel(ctx), nil, io.Discard, "start", ServerService); rerr != nil {
				slog.Error("restart old gateway failed", "id", req.ID, "err", rerr)
				err = fmt.Errorf("%w；重新启动原版本网关也失败了，请在安装目录执行 docker compose start %s：%v", err, ServerService, rerr)
			}
		}
		if j.switched {
			r.update(func(st *Status) {
				st.Job.Steps = append(st.Job.Steps, Step{Key: StepRollback, State: StepPending})
			})
			if rerr := r.rollback(context.WithoutCancel(ctx), j); rerr != nil {
				slog.Error("rollback failed", "id", req.ID, "err", rerr)
				state = StateRollbackFailed
				err = fmt.Errorf("%w；自动回滚也失败了：%v", err, rerr)
			} else {
				state = StateRolledBack
			}
		}
	}
	if state == StateSucceeded {
		r.selfUpdate(j)
		for _, f := range []string{PackageFile, SigFile, UploadInfo} {
			r.Shared().removeSpoolFile(f)
		}
	}
	if state == StateSucceeded || state == StateFailed || state == StateRolledBack {
		clearDir(j.work)
	}
	end := r.now().UTC()
	r.update(func(st *Status) {
		st.Job.State, st.Job.FinishedAt = state, &end
		if err != nil {
			st.Job.Error = err.Error()
		}
		for i := range st.Job.Steps {
			if st.Job.Steps[i].State == StepPending {
				st.Job.Steps[i].State = StepSkipped
			}
		}
	})
	slog.Info("upgrade finished", "id", req.ID, "state", state)
	return *r.Status().Job
}

// step runs fn as step key, recording progress in status.json.
func (r *Runner) step(key string, fn func(detail func(string)) error) error {
	t := r.now().UTC()
	r.setStep(key, func(s *Step) { s.State, s.StartedAt, s.Detail = StepActive, &t, "" })
	err := fn(func(d string) { r.setStep(key, func(s *Step) { s.Detail = d }) })
	e := r.now().UTC()
	r.setStep(key, func(s *Step) {
		s.FinishedAt = &e
		s.State = StepDone
		if err != nil {
			s.State = StepFailed
		}
	})
	return err
}

func (r *Runner) skip(key, detail string) {
	r.setStep(key, func(s *Step) { s.State, s.Detail = StepSkipped, detail })
}

func (r *Runner) setStep(key string, fn func(*Step)) {
	r.update(func(st *Status) {
		if st.Job == nil {
			return
		}
		for i := range st.Job.Steps {
			if st.Job.Steps[i].Key == key {
				fn(&st.Job.Steps[i])
			}
		}
	})
}

func (r *Runner) run(ctx context.Context, j *job) error {
	envPath := filepath.Join(r.InstallDir, ".env")
	fi, err := os.Stat(envPath)
	if err != nil {
		return fail(err, "读取安装目录的 .env 失败")
	}
	j.envMode = fi.Mode().Perm()
	if j.env, err = os.ReadFile(envPath); err != nil {
		return fail(err, "读取 .env 失败")
	}
	if j.compose, err = os.ReadFile(filepath.Join(r.InstallDir, "docker-compose.yml")); err != nil {
		return fail(err, "读取 docker-compose.yml 失败")
	}
	j.from = EnvValue(j.env, "RST_FABRIC_VERSION")
	r.update(func(st *Status) { st.Job.From = j.from })
	if !ValidVersion(j.from) {
		return fail(nil, "当前安装的版本号 %q 不是正式版本，无法一键升级", j.from)
	}
	if !release.Newer(j.req.Version, j.from) {
		return fail(nil, "目标版本 %s 不比当前版本 %s 新，不支持降级或重装", j.req.Version, j.from)
	}
	clearDir(j.work)
	if err := os.MkdirAll(j.work, 0o700); err != nil {
		return err
	}

	if err := r.step(StepVerify, func(detail func(string)) error { return r.verify(ctx, j, detail) }); err != nil {
		return err
	}
	if err := r.step(StepDownload, func(detail func(string)) error { return r.download(ctx, j, detail) }); err != nil {
		return err
	}
	if err := r.step(StepLoad, func(detail func(string)) error { return r.load(ctx, j, detail) }); err != nil {
		return err
	}
	if err := r.step(StepBackup, func(detail func(string)) error { return r.backupDB(ctx, j, detail) }); err != nil {
		return err
	}
	if err := r.step(StepSwitch, func(detail func(string)) error { return r.switchVersion(ctx, j, detail) }); err != nil {
		return err
	}
	return r.step(StepHealth, func(detail func(string)) error {
		return r.waitHealthy(ctx, j.req.Version, true, detail)
	})
}

func (r *Runner) verify(ctx context.Context, j *job, detail func(string)) error {
	switch j.req.Source {
	case SourceOnline:
		raw, set := EnvLookup(j.env, "RST_FABRIC_UPDATE_URL")
		if !set {
			raw = release.DefaultUpdateURL
		}
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return fail(nil, "在线更新已关闭（.env 中 RST_FABRIC_UPDATE_URL 为空），请使用离线升级包")
		}
		base, err := url.Parse(raw)
		if err != nil || (base.Scheme != "https" && base.Scheme != "http") || base.Host == "" {
			return fail(err, "RST_FABRIC_UPDATE_URL 不是有效的 http(s) 地址")
		}
		fctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		m, err := release.FetchManifest(fctx, r.HTTP, r.verifier(), raw, release.UserAgent("updater", r.Version))
		if err != nil {
			return fail(err, "获取或校验版本信息失败")
		}
		if m.Version != j.req.Version {
			return fail(nil, "发布站当前的最新版本是 %s，不是请求的 %s，请重新检查更新", m.Version, j.req.Version)
		}
		if !m.DirectUpgrade(j.from) {
			return fail(nil, "%s 不能直接升级到 %s，需先升级到 %s 或更高版本", j.from, m.Version, m.MinUpgradeFrom)
		}
		imgs := m.Images("linux", r.Arch)
		hasServer := false
		j.expectID = map[string]string{}
		local := map[string]string{}
		for _, a := range imgs {
			if a.Name == ServerImage && a.Tag == m.Version {
				hasServer = true
			}
			j.expectID[a.ImageRef()] = a.RootFS
			if id, err := r.imageRootFS(ctx, a.ImageRef()); err == nil {
				local[a.ImageRef()] = id
			}
		}
		if !hasServer {
			return fail(nil, "版本 %s 没有 linux/%s 的网关镜像", m.Version, r.Arch)
		}
		j.manifest, j.base = m, base
		j.fetch = release.ImagesToFetch(m, "linux", r.Arch, local)
		detail(fmt.Sprintf("版本信息签名有效：%s，需下载 %d 个镜像", m.Version, len(j.fetch)))
	case SourceOffline:
		d := r.Shared()
		sig, err := d.readSpoolFile(SigFile, release.MaxSignatureSize)
		if err != nil {
			return fail(err, "读取离线升级包签名失败")
		}
		pkg, err := d.openSpoolFile(PackageFile)
		if err != nil {
			return fail(err, "读取离线升级包失败")
		}
		// The verified copy and the images unpacked from it sit side by side.
		if fi, err := pkg.Stat(); err == nil {
			if err := r.checkSpace(j.work, 2*fi.Size()); err != nil {
				pkg.Close()
				return err
			}
		}
		dst := filepath.Join(j.work, "package.tar.gz")
		n, err := CopyVerified(r.verifier(), pkg, dst, sig, MaxPackageSize)
		pkg.Close()
		if err != nil {
			return fail(err, "离线升级包签名校验失败")
		}
		detail(fmt.Sprintf("离线升级包签名有效（%s）", humanBytes(n)))
	}
	return nil
}

func (r *Runner) download(ctx context.Context, j *job, detail func(string)) error {
	if j.req.Source == SourceOffline {
		pkg := filepath.Join(j.work, "package.tar.gz")
		dst := filepath.Join(j.work, "images.tar.gz")
		f, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
		if err != nil {
			return err
		}
		info, err := ScanPackage(pkg, f)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return fail(err, "解开离线升级包失败")
		}
		if info.Version != j.req.Version {
			return fail(nil, "离线升级包版本是 %s，不是请求的 %s", info.Version, j.req.Version)
		}
		if info.Arch != r.Arch {
			return fail(nil, "离线升级包是 linux/%s 的，本机是 linux/%s", info.Arch, r.Arch)
		}
		if info.MinUpgradeFrom != "" && release.Compare(j.from, info.MinUpgradeFrom) < 0 {
			return fail(nil, "%s 不能直接升级到 %s，需先升级到 %s 或更高版本", j.from, info.Version, info.MinUpgradeFrom)
		}
		os.Remove(pkg)
		j.images = append(j.images, dst)
		detail("已解出镜像（离线包，无需下载）")
		return nil
	}
	if len(j.fetch) == 0 {
		detail("所需镜像本机都已存在，无需下载")
		return nil
	}
	var total int64
	for _, a := range j.fetch {
		total += a.Size
	}
	if err := r.checkSpace(j.work, total*2); err != nil {
		return err
	}
	var skipped []string
	for ref := range j.expectID {
		found := false
		for _, a := range j.fetch {
			if a.ImageRef() == ref {
				found = true
			}
		}
		if !found {
			skipped = append(skipped, ref)
		}
	}
	sort.Strings(skipped)
	var done int64
	for i, a := range j.fetch {
		u, err := release.ResolveURL(j.base, a.URL)
		if err != nil {
			return fail(err, "镜像地址无效")
		}
		dst := filepath.Join(j.work, fmt.Sprintf("image-%d.tar.gz", i))
		f, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
		if err != nil {
			return err
		}
		pw := &progress{every: time.Second, now: r.now, report: func(n int64) {
			msg := fmt.Sprintf("正在下载 %s：%s / %s", a.ImageRef(), humanBytes(done+n), humanBytes(total))
			if len(skipped) > 0 {
				msg += "（跳过未变化的 " + strings.Join(skipped, "、") + "）"
			}
			detail(msg)
		}}
		dctx, cancel := context.WithTimeout(ctx, 2*time.Hour)
		sum, err := release.Download(dctx, r.HTTP, u, release.UserAgent("updater", r.Version), io.MultiWriter(f, pw), a.Size, a.SHA256)
		cancel()
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return fail(err, "下载 %s 失败", a.ImageRef())
		}
		sctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		sig, err := release.Fetch(sctx, r.HTTP, u+".sig", release.UserAgent("updater", r.Version), release.MaxSignatureSize)
		cancel()
		if err != nil {
			return fail(err, "下载 %s 的签名失败", a.ImageRef())
		}
		if err := r.verifier().VerifyDigest(release.PurposeFile, sum, sig); err != nil {
			return fail(err, "%s 签名校验失败", a.ImageRef())
		}
		done += a.Size
		j.images = append(j.images, dst)
		r.update(func(st *Status) { st.Job.Downloaded = done })
	}
	msg := fmt.Sprintf("已下载并校验 %d 个镜像，共 %s", len(j.fetch), humanBytes(done))
	if len(skipped) > 0 {
		msg += "；未变化、已跳过：" + strings.Join(skipped, "、")
	}
	detail(msg)
	return nil
}

func (r *Runner) load(ctx context.Context, j *job, detail func(string)) error {
	for _, img := range j.images {
		detail("正在导入镜像…")
		if err := r.cmd().Run(ctx, r.InstallDir, nil, io.Discard, "docker", "load", "-i", img); err != nil {
			return fail(err, "导入镜像失败")
		}
		os.Remove(img)
	}
	ref := ServerImage + ":" + j.req.Version
	id, err := r.imageID(ctx, ref)
	if err != nil {
		return fail(err, "导入后找不到镜像 %s", ref)
	}
	for want, wantID := range j.expectID {
		got, err := r.imageRootFS(ctx, want)
		if err != nil || !strings.EqualFold(got, wantID) {
			return fail(err, "镜像 %s 的内容与已签名的版本信息不一致", want)
		}
	}
	// Deploy files of the new release, from the (verified) image itself.
	name := "rst-ai-fabric-upgrade-" + j.req.ID
	j.deploy = filepath.Join(j.work, "deploy")
	if err := os.MkdirAll(j.deploy, 0o700); err != nil {
		return err
	}
	_ = r.cmd().Run(ctx, r.InstallDir, nil, io.Discard, "docker", "rm", "-f", name)
	if err := r.cmd().Run(ctx, r.InstallDir, nil, io.Discard, "docker", "create", "--name", name, id); err != nil {
		return fail(err, "读取新版本部署文件失败")
	}
	cpErr := r.cmd().Run(ctx, r.InstallDir, nil, io.Discard, "docker", "cp", name+":"+DeployDirInImage+"/.", j.deploy)
	_ = r.cmd().Run(context.WithoutCancel(ctx), r.InstallDir, nil, io.Discard, "docker", "rm", "-f", name)
	if cpErr != nil {
		return fail(cpErr, "新版本镜像中没有部署文件，不能一键升级，请使用离线升级包手动升级")
	}
	if _, err := os.Stat(filepath.Join(j.deploy, "docker-compose.yml")); err != nil {
		return fail(err, "新版本镜像中缺少 docker-compose.yml")
	}
	detail("镜像已导入：" + ref)
	return nil
}

func (r *Runner) backupDB(ctx context.Context, j *job, detail func(string)) error {
	var sizeOut bytes.Buffer
	if err := r.compose(ctx, nil, &sizeOut, "exec", "-T", DBService, "psql", "-U", DBUser, "-d", DBName, "-tAc",
		"SELECT pg_database_size(current_database())"); err != nil {
		return fail(err, "连接数据库失败")
	}
	dbSize, _ := strconv.ParseInt(strings.TrimSpace(sizeOut.String()), 10, 64)
	if err := r.checkSpace(r.backupDir(), dbSize); err != nil {
		return err
	}
	if err := os.MkdirAll(r.backupDir(), 0o700); err != nil {
		return err
	}
	name := fmt.Sprintf("%s%s-to-%s-%s.dump", backupPrefix, j.from, j.req.Version, r.now().Format("20060102-150405"))
	path := filepath.Join(r.backupDir(), name)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	// Pause the gateway so the dump is consistent and no write made after it
	// is lost if the upgrade rolls back. Execute starts it again if anything
	// fails before the switch.
	detail("正在暂停网关以备份数据库（备份期间网关暂停服务）…")
	j.paused = true
	if err := r.compose(ctx, nil, io.Discard, "stop", ServerService); err != nil {
		f.Close()
		os.Remove(path)
		return fail(err, "暂停网关失败")
	}
	detail("网关已暂停，正在备份数据库（" + humanBytes(dbSize) + "）…")
	cw := &countWriter{w: f}
	err = r.compose(ctx, nil, cw, "exec", "-T", DBService, "pg_dump", "-U", DBUser, "-Fc", DBName)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && cw.n == 0 {
		err = errors.New("empty dump")
	}
	if err != nil {
		os.Remove(path)
		return fail(err, "数据库备份失败")
	}
	j.backup = path
	r.update(func(st *Status) { st.Job.Backup = name })
	r.pruneBackups()
	detail(fmt.Sprintf("已备份到 backups/%s（%s），网关保持暂停直到新版本启动", name, humanBytes(cw.n)))
	return nil
}

func (r *Runner) switchVersion(ctx context.Context, j *job, detail func(string)) error {
	rb := filepath.Join(j.work, "rollback")
	if err := os.MkdirAll(rb, 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(rb, ".env"), j.env, 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(rb, "docker-compose.yml"), j.compose, 0o600); err != nil {
		return err
	}
	compose, err := os.ReadFile(filepath.Join(j.deploy, "docker-compose.yml"))
	if err != nil {
		return err
	}
	j.switched = true // from here on a failure restores the previous files and data
	if !bytes.Equal(compose, j.compose) {
		_ = os.WriteFile(filepath.Join(r.InstallDir, "docker-compose.yml.bak-"+j.from), j.compose, 0o644)
		if err := WriteFileAtomic(filepath.Join(r.InstallDir, "docker-compose.yml"), compose, 0o644); err != nil {
			return fail(err, "写入 docker-compose.yml 失败")
		}
	}
	env := SetEnv(j.env, "RST_FABRIC_VERSION", j.req.Version)
	// Installs from 1.2.0 carry the pre-product-directory default; move them
	// to the current one (a custom mirror or an empty value is left alone).
	if v, ok := EnvLookup(env, "RST_FABRIC_UPDATE_URL"); ok && strings.TrimSpace(v) == release.LegacyUpdateURL {
		env = SetEnv(env, "RST_FABRIC_UPDATE_URL", release.DefaultUpdateURL)
	}
	if err := WriteFileAtomic(filepath.Join(r.InstallDir, ".env"), env, j.envMode); err != nil {
		return fail(err, "写入 .env 失败")
	}
	detail("正在启动 " + j.req.Version + "…")
	if err := r.compose(ctx, nil, io.Discard, "up", "-d"); err != nil {
		return fail(err, "启动新版本失败")
	}
	detail("已切换到 " + j.req.Version)
	return nil
}

func (r *Runner) rollback(ctx context.Context, j *job) error {
	return r.step(StepRollback, func(detail func(string)) error {
		detail("正在停止新版本…")
		_ = r.compose(ctx, nil, io.Discard, "stop", ServerService)
		if err := WriteFileAtomic(filepath.Join(r.InstallDir, "docker-compose.yml"), j.compose, 0o644); err != nil {
			return fail(err, "恢复 docker-compose.yml 失败")
		}
		if err := WriteFileAtomic(filepath.Join(r.InstallDir, ".env"), j.env, j.envMode); err != nil {
			return fail(err, "恢复 .env 失败")
		}
		if j.backup != "" {
			detail("正在恢复数据库备份…")
			if err := r.compose(ctx, nil, io.Discard, "exec", "-T", DBService, "psql", "-U", DBUser, "-d", "postgres",
				"-v", "ON_ERROR_STOP=1",
				"-c", "DROP DATABASE IF EXISTS "+DBName+" WITH (FORCE)",
				"-c", "CREATE DATABASE "+DBName+" OWNER "+DBUser); err != nil {
				return fail(err, "重建数据库失败，备份文件 %s", j.backup)
			}
			f, err := os.Open(j.backup)
			if err != nil {
				return err
			}
			err = r.compose(ctx, f, io.Discard, "exec", "-T", DBService, "pg_restore", "-U", DBUser, "-d", DBName,
				"--no-owner", "--exit-on-error")
			f.Close()
			if err != nil {
				return fail(err, "恢复数据库失败，备份文件 %s", j.backup)
			}
		}
		detail("正在启动 " + j.from + "…")
		if err := r.compose(ctx, nil, io.Discard, "up", "-d"); err != nil {
			return fail(err, "启动原版本失败")
		}
		if err := r.waitHealthy(ctx, j.from, false, detail); err != nil {
			return err
		}
		detail("已恢复到 " + j.from + "，数据已恢复到升级前的备份")
		return nil
	})
}

// waitHealthy polls /healthz until it answers 200 three times in a row
// (with the expected version when strict; old releases send no header).
func (r *Runner) waitHealthy(ctx context.Context, version string, strict bool, detail func(string)) error {
	timeout := r.HealthTimeout
	if timeout == 0 {
		timeout = 5 * time.Minute
	}
	poll := r.Poll
	if poll == 0 {
		poll = 2 * time.Second
	}
	deadline := r.now().Add(timeout)
	ok, last := 0, ""
	detail("等待 " + version + " 就绪（含数据库结构升级）…")
	for {
		code, v, err := r.probe(ctx)
		switch {
		case err != nil:
			ok, last = 0, err.Error()
		case code != http.StatusOK:
			ok, last = 0, fmt.Sprintf("HTTP %d", code)
		case v != version && (strict || v != ""):
			ok, last = 0, fmt.Sprintf("运行的是 %q", v)
		default:
			ok++
		}
		if ok >= 3 {
			detail(version + " 运行正常")
			return nil
		}
		if r.now().After(deadline) {
			return fail(nil, "%s 在 %s 内没有正常启动（最后一次检查：%s）", version, timeout, last)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(poll):
		}
	}
}

func (r *Runner) probe(ctx context.Context) (int, string, error) {
	if r.Health != nil {
		return r.Health(ctx)
	}
	env, _ := os.ReadFile(filepath.Join(r.InstallDir, ".env"))
	port := strings.TrimSpace(EnvValue(env, "RST_FABRIC_PORT"))
	if port == "" {
		port = "8080"
	}
	hostPort := "127.0.0.1:" + port
	if strings.Contains(port, ":") { // "127.0.0.1:8080" style binding
		hostPort = port
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+hostPort+"/healthz", nil)
	if err != nil {
		return 0, "", err
	}
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		return 0, "", err
	}
	resp.Body.Close()
	return resp.StatusCode, resp.Header.Get(VersionHeader), nil
}

func (r *Runner) compose(ctx context.Context, stdin io.Reader, stdout io.Writer, args ...string) error {
	return r.cmd().Run(ctx, r.InstallDir, stdin, stdout, "docker", append([]string{"compose"}, args...)...)
}

func (r *Runner) imageID(ctx context.Context, ref string) (string, error) {
	var out bytes.Buffer
	if err := r.cmd().Run(ctx, r.InstallDir, nil, &out, "docker", "image", "inspect", "--format", "{{.Id}}", ref); err != nil {
		return "", err
	}
	return strings.TrimSpace(out.String()), nil
}

// imageRootFS returns the store-independent identity of a local image
// (release.RootFSDigest of its layer diff IDs).
func (r *Runner) imageRootFS(ctx context.Context, ref string) (string, error) {
	var out bytes.Buffer
	if err := r.cmd().Run(ctx, r.InstallDir, nil, &out, "docker", "image", "inspect", "--format",
		"{{range .RootFS.Layers}}{{println .}}{{end}}", ref); err != nil {
		return "", err
	}
	return release.RootFSFromInspect(out.String())
}

// diskFree reports free space (a variable so tests can simulate a full disk).
var diskFree = freeBytes

func (r *Runner) checkSpace(dir string, need int64) error {
	free, ok := diskFree(dir)
	if !ok {
		return nil
	}
	const reserve = 1 << 30
	if need < 0 {
		need = 0
	}
	if free < uint64(need)+reserve {
		return fail(nil, "%s 所在磁盘剩余 %s，至少需要 %s", dir, humanBytes(int64(free)), humanBytes(need+reserve))
	}
	return nil
}

// pruneBackups keeps the newest KeepBackups upgrade backups.
func (r *Runner) pruneBackups() {
	keep := r.KeepBackups
	if keep <= 0 {
		keep = 3
	}
	entries, err := os.ReadDir(r.backupDir())
	if err != nil {
		return
	}
	type f struct {
		name string
		mod  time.Time
	}
	var files []f
	for _, e := range entries {
		if e.Type().IsRegular() && strings.HasPrefix(e.Name(), backupPrefix) && strings.HasSuffix(e.Name(), ".dump") {
			if fi, err := e.Info(); err == nil {
				files = append(files, f{e.Name(), fi.ModTime()})
			}
		}
	}
	sort.Slice(files, func(a, b int) bool { return files[a].mod.After(files[b].mod) })
	for i := keep; i < len(files); i++ {
		os.Remove(filepath.Join(r.backupDir(), files[i].name))
	}
}

// selfUpdate replaces the updater binary with the one shipped in the new
// release (it came from the signature-verified image).
func (r *Runner) selfUpdate(j *job) {
	if r.ExePath == "" || j.deploy == "" {
		return
	}
	nb, err := os.ReadFile(filepath.Join(j.deploy, UpdaterBinary))
	if err != nil {
		return
	}
	cur, _ := os.ReadFile(r.ExePath)
	if bytes.Equal(nb, cur) {
		return
	}
	tmp := r.ExePath + ".new"
	if err := os.WriteFile(tmp, nb, 0o755); err != nil {
		slog.Warn("self-update: write", "err", err)
		return
	}
	if err := os.Rename(tmp, r.ExePath); err != nil {
		os.Remove(tmp)
		slog.Warn("self-update: rename", "err", err)
		return
	}
	slog.Info("updater binary replaced; restarting")
	r.Restart = true
}

func clearDir(dir string) {
	if dir != "" {
		_ = os.RemoveAll(dir)
	}
}

type countWriter struct {
	w io.Writer
	n int64
}

func (c *countWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

// progress reports bytes written at most once per interval.
type progress struct {
	n      int64
	last   time.Time
	every  time.Duration
	now    func() time.Time
	report func(int64)
}

func (p *progress) Write(b []byte) (int, error) {
	p.n += int64(len(b))
	if t := p.now(); t.Sub(p.last) >= p.every {
		p.last = t
		p.report(p.n)
	}
	return len(b), nil
}

func humanBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}
