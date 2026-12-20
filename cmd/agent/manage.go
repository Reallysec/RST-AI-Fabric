// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

const (
	labelID   = "rst-fabric.deployment"
	labelSpec = "rst-fabric.spec"
	// defaultImages are the engines' official images.
	defaultImages = "vllm/vllm-openai,vllm/vllm-openai-rocm,lmsysorg/sglang,nvcr.io/nvidia/tensorrt-llm/release"
)

// manager reconciles inference containers on this node with the desired specs
// from the gateway. It only ever runs `docker` with an argument list built
// here (no shell), only for allowed images, and user arguments are placed
// after the image name, so they reach the engine and never Docker.
type manager struct {
	enabled       bool
	allowedImages []string
	allowCustom   bool          // accept the custom engine
	changed       chan struct{} // a deployment's status changed: report it now
	hfCache       string        // host dir mounted at /root/.cache/huggingface
	modelDir      string        // optional host dir mounted read-only at /models
	kube          *cluster      // set when the node is a Kubernetes cluster: Docker is not used
	advertiseHost string

	running  sync.Mutex // one reconcile at a time
	mu       sync.Mutex // guards statuses and pulls
	statuses map[string]store.DeploymentStatus
	// pulls tracks image pulls running in the background, so a long pull
	// does not hold the reconcile lock (stop/delete of other deployments
	// would wait for it).
	pulls map[string]*imagePull
	hc    *http.Client
	// run executes docker (tests substitute a fake); nil uses docker().
	run func(ctx context.Context, timeout time.Duration, args ...string) (string, error)
	// files: the model cache and model file tasks (modelfiles.go).
	files modelFiles
}

type imagePull struct {
	done bool
	err  string // output of a failed pull
}

func newManager() *manager {
	m := &manager{
		enabled:       os.Getenv("RST_FABRIC_AGENT_MANAGE") == "1",
		allowCustom:   os.Getenv("RST_FABRIC_ALLOW_CUSTOM_ENGINE") == "1",
		changed:       make(chan struct{}, 1),
		hfCache:       envOr("RST_FABRIC_HF_CACHE", "/var/lib/rst-ai-fabric/hf-cache"),
		modelDir:      os.Getenv("RST_FABRIC_MODEL_DIR"),
		advertiseHost: os.Getenv("RST_FABRIC_ADVERTISE_HOST"),
		statuses:      map[string]store.DeploymentStatus{},
		pulls:         map[string]*imagePull{},
		hc:            &http.Client{Timeout: 3 * time.Second},
	}
	for _, p := range strings.Split(envOr("RST_FABRIC_ALLOWED_IMAGES", defaultImages), ",") {
		if p = strings.TrimSpace(p); p != "" {
			m.allowedImages = append(m.allowedImages, p)
		}
	}
	if m.enabled && m.advertiseHost != "" && m.bindIP() == nil {
		slog.Warn("RST_FABRIC_ADVERTISE_HOST is not an IP address; model ports are published on all interfaces", "host", m.advertiseHost)
	}
	return m
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func docker(ctx context.Context, timeout time.Duration, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	args, env := hideSecrets(args)
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

var reSecretEnv = regexp.MustCompile(`^[A-Z0-9_]*(TOKEN|KEY|SECRET|PASSWORD)$`)

// hideSecrets takes the values of secret variables out of a docker run command
// line, which every user of the machine can read, and returns them as
// environment of the docker command. Only names that mean nothing to docker
// itself are moved.
func hideSecrets(args []string) (out, env []string) {
	if len(args) == 0 || args[0] != "run" {
		return args, nil
	}
	out = slices.Clone(args)
	for i := 1; i < len(out) && strings.HasPrefix(out[i], "-"); i++ { // up to the image
		if out[i] == "-d" || strings.Contains(out[i], "=") {
			continue // no separate value
		}
		i++
		if i < len(out) && out[i-1] == "-e" {
			if k, _, ok := strings.Cut(out[i], "="); ok && reSecretEnv.MatchString(k) && !strings.HasPrefix(k, "DOCKER_") {
				env = append(env, out[i])
				out[i] = k
			}
		}
	}
	return out, env
}

func (m *manager) dockerCmd(ctx context.Context, timeout time.Duration, args ...string) (string, error) {
	if m.run != nil {
		return m.run(ctx, timeout, args...)
	}
	return docker(ctx, timeout, args...)
}

// ensureImage reports whether img is present locally. If it is not, a
// background pull is started (once per image) and later calls report its
// result: pullErr is the output of a failed pull, reported once, after which
// the next call starts a new pull.
func (m *manager) ensureImage(ctx context.Context, img string) (ready bool, pullErr string) {
	m.mu.Lock()
	if p := m.pulls[img]; p != nil {
		if !p.done {
			m.mu.Unlock()
			return false, ""
		}
		delete(m.pulls, img)
		if p.err != "" {
			m.mu.Unlock()
			return false, p.err
		}
	}
	m.mu.Unlock()
	if _, err := m.dockerCmd(ctx, 30*time.Second, "image", "inspect", "--format", "{{.Id}}", img); err == nil {
		return true, ""
	}
	p := &imagePull{}
	m.mu.Lock()
	if m.pulls == nil {
		m.pulls = map[string]*imagePull{}
	}
	m.pulls[img] = p
	m.mu.Unlock()
	go func() {
		out, err := m.dockerCmd(context.Background(), 60*time.Minute, "pull", img)
		if err != nil {
			slog.Warn("image pull failed", "image", img, "err", err)
			if out == "" {
				out = err.Error()
			}
		}
		m.mu.Lock()
		p.done = true
		if err != nil {
			p.err = out
		}
		m.mu.Unlock()
	}()
	return false, ""
}

func (m *manager) dockerVersion() string {
	v, err := m.dockerCmd(context.Background(), 5*time.Second, "version", "--format", "{{.Server.Version}}")
	if err != nil {
		return ""
	}
	return v
}

func (m *manager) imageAllowed(img string) bool {
	for _, p := range m.allowedImages {
		if img == p || strings.HasPrefix(img, p+":") || strings.HasPrefix(img, p+"@") {
			return true
		}
	}
	return false
}

func (m *manager) setStatus(st store.DeploymentStatus) {
	if len(st.LogsTail) > 4000 {
		st.LogsTail = st.LogsTail[len(st.LogsTail)-4000:]
	}
	m.mu.Lock()
	changed := m.statuses[st.ID].Status != st.Status
	m.statuses[st.ID] = st
	m.mu.Unlock()
	if changed {
		select {
		case m.changed <- struct{}{}:
		default: // one is waiting already
		}
	}
}

// snapshot returns statuses to report with the next heartbeat.
func (m *manager) snapshot() []store.DeploymentStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]store.DeploymentStatus, 0, len(m.statuses))
	for _, s := range m.statuses {
		out = append(out, s)
	}
	return out
}

type container struct{ id, depID, spec, state string }

func (m *manager) list(ctx context.Context) (map[string]container, error) {
	out, err := m.dockerCmd(ctx, 20*time.Second, "ps", "-a", "--filter", "label="+labelID,
		"--format", `{{.ID}}	{{.Label "`+labelID+`"}}	{{.Label "`+labelSpec+`"}}	{{.State}}`)
	if err != nil {
		return nil, fmt.Errorf("docker ps: %v: %s", err, out)
	}
	res := map[string]container{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Split(line, "\t")
		if len(f) == 4 && f[1] != "" {
			res[f[1]] = container{id: f[0], depID: f[1], spec: f[2], state: f[3]}
		}
	}
	return res, nil
}

// logsTail returns the container's last lines without the deployment's key,
// which an engine may print with its settings.
func (m *manager) logsTail(ctx context.Context, sp store.DeploymentSpec, id string) string {
	out, _ := m.dockerCmd(ctx, 10*time.Second, "logs", "--tail", "30", id)
	return hideKey(sp, out)
}

func hideKey(sp store.DeploymentSpec, logs string) string {
	if key := sp.Env[store.DeploymentKeyEnv]; key != "" {
		return strings.ReplaceAll(logs, key, "***")
	}
	return logs
}

// Reconcile converges containers to specs. It returns immediately if a
// previous run is still in progress (image pulls run outside it, see
// ensureImage).
func (m *manager) Reconcile(specs []store.DeploymentSpec) {
	if !m.running.TryLock() {
		return
	}
	defer m.running.Unlock()
	ctx := context.Background()
	if m.kube != nil {
		m.kube.reconcile(ctx, m, specs)
		return
	}
	have, err := m.list(ctx)
	if err != nil {
		slog.Warn("reconcile", "err", err)
		return
	}
	want := map[string]bool{}
	for _, sp := range specs {
		want[sp.ID] = true
		m.reconcileOne(ctx, sp, have)
	}
	for depID, c := range have { // deleted in the console
		if !want[depID] {
			if out, err := m.dockerCmd(ctx, time.Minute, "rm", "-f", c.id); err != nil {
				slog.Warn("remove orphan container", "id", c.id, "err", err, "out", out)
			}
			m.forget(depID)
		}
	}
}

// forget stops reporting a deployment.
func (m *manager) forget(id string) {
	m.mu.Lock()
	delete(m.statuses, id)
	m.mu.Unlock()
}

// refuse says why this node will not run sp, "" if it will.
func (m *manager) refuse(sp store.DeploymentSpec) string {
	if msg := sp.Validate(); msg != "" {
		return "配置无效：" + msg
	}
	if !slices.Contains(m.engines(), sp.EngineName()) {
		return "本节点未允许自定义引擎（在节点上设置 RST_FABRIC_ALLOW_CUSTOM_ENGINE=1 后重启 agent）"
	}
	if !m.imageAllowed(sp.Image) {
		return "镜像不在本节点允许列表中：" + strings.Join(m.allowedImages, ", ")
	}
	if m.kube == nil {
		if cards := amdHost(); len(cards) > 0 {
			_, msg := amdDockerArgs(cards, sp.GPUs)
			return msg
		}
	}
	return ""
}

func (m *manager) reconcileOne(ctx context.Context, sp store.DeploymentSpec, have map[string]container) {
	st := store.DeploymentStatus{ID: sp.ID}
	c, exists := have[sp.ID]
	// Stopping comes before validation: it only removes the container docker
	// reports for this deployment and uses nothing else from the spec, and a
	// spec that no longer validates (narrowed RST_FABRIC_ALLOWED_IMAGES, a
	// newly reserved argument) must still be stoppable.
	if sp.DesiredState == "stopped" {
		if exists {
			if out, err := m.dockerCmd(ctx, time.Minute, "rm", "-f", c.id); err != nil {
				st.Status, st.Message = "error", "停止失败："+out
				m.setStatus(st)
				return
			}
		}
		st.Status, st.Message = "stopped", ""
		m.setStatus(st)
		return
	}
	if msg := m.refuse(sp); msg != "" {
		st.Status, st.Message = "error", msg
		m.setStatus(st)
		return
	}
	if !exists || c.spec != sp.Hash() { // new, or configuration changed: (re)create
		// The image is pulled in the background first; until it is there a
		// changed deployment keeps its old container.
		if ready, pullErr := m.ensureImage(ctx, sp.Image); !ready {
			st.ContainerID = c.id
			if pullErr != "" {
				st.Status, st.Message, st.LogsTail = "error", "拉取镜像失败", pullErr
			} else {
				st.Status, st.Message = "starting", "正在拉取镜像 "+sp.Image
			}
			m.setStatus(st)
			return
		}
		if exists {
			_, _ = m.dockerCmd(ctx, time.Minute, "rm", "-f", c.id)
		}
		st.Status, st.Message = "starting", "正在启动容器"
		m.setStatus(st)
		out, err := m.dockerCmd(ctx, 10*time.Minute, m.runArgs(sp)...)
		if err != nil {
			st.Status, st.Message, st.LogsTail = "error", "启动失败", out
			m.setStatus(st)
			return
		}
		st.ContainerID = shortID(out)
		st.Status, st.Message = "starting", "容器已启动，正在加载模型"
		st.LogsTail = m.logsTail(ctx, sp, st.ContainerID)
		m.setStatus(st)
		return
	}
	st.ContainerID = c.id
	switch c.state {
	case "running":
		if m.healthy(sp.Port, sp.Health()) {
			st.Status, st.Message = "running", ""
		} else {
			st.Status, st.Message = "starting", "正在加载模型"
			st.LogsTail = m.logsTail(ctx, sp, c.id)
		}
	case "restarting", "created":
		st.Status, st.Message, st.LogsTail = "starting", "容器重启中", m.logsTail(ctx, sp, c.id)
	default: // exited, dead, paused
		st.Status, st.Message, st.LogsTail = "error", "容器已退出（"+c.state+"），见日志", m.logsTail(ctx, sp, c.id)
	}
	m.setStatus(st)
}

func (m *manager) runArgs(sp store.DeploymentSpec) []string {
	args := []string{"run", "-d", "--name", "rst-fabric-" + sp.ID,
		"--label", labelID + "=" + sp.ID, "--label", labelSpec + "=" + sp.Hash(),
		"--restart", "unless-stopped", "--ipc=host", "-p", m.publish(sp.Port)}
	if cards := amdHost(); len(cards) > 0 {
		amd, _ := amdDockerArgs(cards, sp.GPUs) // refuse checked the selection
		args = append(args, amd...)
	} else if sp.GPUs == "all" {
		args = append(args, "--gpus", "all")
	} else {
		args = append(args, "--gpus", `"device=`+sp.GPUs+`"`)
	}
	args = append(args, "-v", m.hfCache+":/root/.cache/huggingface")
	if m.modelDir != "" {
		args = append(args, "-v", m.modelDir+":/models:ro")
	}
	for k, v := range sp.Env {
		args = append(args, "-e", k+"="+v)
	}
	return append(append(args, sp.Image), engineArgs(sp)...)
}

// bindIP is the host address model ports are published on: the advertise
// host when it is an IP address (the address the gateway uses), else all
// interfaces ("").
func (m *manager) bindIP() net.IP {
	ip := net.ParseIP(strings.TrimSpace(m.advertiseHost))
	if ip == nil || ip.IsUnspecified() {
		return nil
	}
	return ip
}

// publish is the docker -p value for a deployment port.
func (m *manager) publish(port int) string {
	ip := m.bindIP()
	if ip == nil {
		return fmt.Sprintf("%d:8000", port)
	}
	if ip.To4() == nil {
		return fmt.Sprintf("[%s]:%d:8000", ip, port)
	}
	return fmt.Sprintf("%s:%d:8000", ip, port)
}

func (m *manager) healthy(port int, path string) bool {
	host := "127.0.0.1"
	if ip := m.bindIP(); ip != nil {
		host = ip.String()
	}
	resp, err := m.hc.Get("http://" + net.JoinHostPort(host, strconv.Itoa(port)) + path)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func shortID(out string) string {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	id := lines[len(lines)-1]
	if len(id) > 12 {
		id = id[:12]
	}
	return id
}
