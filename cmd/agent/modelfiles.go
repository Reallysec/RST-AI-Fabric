// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package main

import (
	"cmp"
	"context"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// Model files: the agent reports the models in its cache (RST_FABRIC_HF_CACHE)
// and runs download/delete tasks from the gateway, each in a container of an
// allowed image that mounts the cache like a deployment does.
//
// Task containers are named rst-fabric-mf-<task id> and carry labelTask, never
// labelID: the deployment reconcile lists containers by labelID only, so it
// neither adopts nor removes them as orphans. ReconcileModelTasks removes a
// task container once its result is known or when the gateway no longer lists
// the task (canceled).

const (
	labelTask = "rst-fabric.modeltask"
	// maxDownloads is how many downloads run at once on a node.
	maxDownloads = 2
	// rescanEvery: sizes are expensive on a big cache; between scans a
	// cheap check of the top-level directories triggers one on change.
	rescanEvery = 5 * time.Minute
	cacheMount  = "/root/.cache/huggingface" // where containers see the cache
	msTemp      = "._____temp"               // ModelScope's download directory
)

// downloadScript runs in the task container: source, model id and revision
// arrive as arguments (never as code).
const downloadScript = `import sys
src, repo, rev = sys.argv[1], sys.argv[2], sys.argv[3]
kw = {"revision": rev} if rev else {}
if src == "modelscope":
    from modelscope import snapshot_download
else:
    from huggingface_hub import list_repo_files, snapshot_download
    # Engines load safetensors when a repository has them: skip the same
    # weights in other formats, which can double the download.
    try:
        files = list_repo_files(repo, **kw)
    except Exception:
        files = []
    if any(f.endswith(".safetensors") for f in files):
        kw["ignore_patterns"] = ["*.bin", "*.pth", "*.pt", "original/*"]
print("downloaded:", snapshot_download(repo, **kw), flush=True)
`

// deleteScript removes the given cache directories.
const deleteScript = `import os, shutil, sys
for p in sys.argv[1:]:
    if os.path.lexists(p):
        shutil.rmtree(p)
        print("removed:", p, flush=True)
`

// modelFiles is the manager's model file state; the zero value is ready.
type modelFiles struct {
	mu       sync.Mutex
	cache    *store.ModelCache
	sig      string // top-level listing the cache was scanned with
	scanning bool
	dirty    bool                             // rescan: a task changed the cache
	results  map[string]store.ModelTaskStatus // task id -> latest status
	running  sync.Mutex                       // one task reconcile at a time
	scan     func(root string) []store.CachedModel
}

// modelFilesEnabled: the cache lives on this host's disk (not a cluster).
func (m *manager) modelFilesEnabled() bool { return m.enabled && m.kube == nil }

// modelCache returns the latest scan (nil before the first one finishes) and
// starts a background rescan when it is stale, the cache changed, or a task
// marked it dirty.
func (m *manager) modelCache() *store.ModelCache {
	f := &m.files
	sig := cacheSignature(m.hfCache)
	f.mu.Lock()
	defer f.mu.Unlock()
	stale := f.cache == nil || f.dirty || f.sig != sig || time.Since(f.cache.ScannedAt) > rescanEvery
	if stale && !f.scanning {
		f.scanning, f.dirty = true, false
		scan := f.scan
		if scan == nil {
			scan = scanCache
		}
		go func() {
			models := scan(m.hfCache)
			f.mu.Lock()
			f.cache = &store.ModelCache{Models: models, ScannedAt: time.Now().UTC().Truncate(time.Second)}
			f.sig, f.scanning = sig, false
			f.mu.Unlock()
		}()
	}
	return f.cache
}

// cacheSignature lists the cache's model directories with their times: cheap,
// and it changes when a model directory is added or removed.
func cacheSignature(root string) string {
	var b strings.Builder
	for _, dir := range []string{"hub", "modelscope", "modelscope/models"} {
		entries, _ := os.ReadDir(filepath.Join(root, filepath.FromSlash(dir)))
		for _, e := range entries {
			if info, err := e.Info(); err == nil {
				b.WriteString(dir + "/" + e.Name() + "@" + strconv.FormatInt(info.ModTime().UnixNano(), 36) + "\n")
			}
		}
	}
	return b.String()
}

// scanCache lists the models in a cache directory: HuggingFace's hub layout
// (hub/models--org--name) and ModelScope's (modelscope/models/org/name, or
// modelscope/org/name from older versions; "." in names is written "___").
func scanCache(root string) []store.CachedModel {
	out := []store.CachedModel{}
	hub := filepath.Join(root, "hub")
	entries, _ := os.ReadDir(hub)
	for _, e := range entries {
		name, ok := strings.CutPrefix(e.Name(), "models--")
		if !e.IsDir() || !ok {
			continue
		}
		id := strings.ReplaceAll(name, "--", "/")
		if store.ValidateModelRef(store.ModelSourceHF, id) != "" {
			continue
		}
		dir := filepath.Join(hub, e.Name())
		u := usage(dir)
		snaps, _ := os.ReadDir(filepath.Join(dir, "snapshots"))
		out = append(out, store.CachedModel{Source: store.ModelSourceHF, Model: id, Bytes: u.bytes,
			Complete: !u.incomplete && len(snaps) > 0, ModifiedAt: u.modified()})
	}
	seen := map[string]bool{}
	ms := filepath.Join(root, "modelscope")
	for _, base := range []string{filepath.Join(ms, "models"), ms} {
		orgs, _ := os.ReadDir(base)
		for _, org := range orgs {
			if !org.IsDir() || strings.HasPrefix(org.Name(), ".") || base == ms && slices.Contains([]string{"models", "datasets", "hub"}, org.Name()) {
				continue
			}
			names, _ := os.ReadDir(filepath.Join(base, org.Name()))
			for _, n := range names {
				id := org.Name() + "/" + strings.ReplaceAll(n.Name(), "___", ".")
				if !n.IsDir() || seen[strings.ToLower(id)] || store.ValidateModelRef(store.ModelSourceMS, id) != "" {
					continue
				}
				seen[strings.ToLower(id)] = true
				dir := filepath.Join(base, org.Name(), n.Name())
				u := usage(dir)
				tmp := usage(filepath.Join(base, msTemp, org.Name(), n.Name()))
				u.bytes += tmp.bytes
				_, mv := os.Stat(filepath.Join(dir, ".mv"))
				_, msc := os.Stat(filepath.Join(dir, ".msc"))
				out = append(out, store.CachedModel{Source: store.ModelSourceMS, Model: id, Bytes: u.bytes,
					Complete: tmp.files == 0 && (mv == nil || msc == nil), ModifiedAt: u.modified()})
			}
		}
	}
	slices.SortFunc(out, func(a, b store.CachedModel) int {
		return strings.Compare(a.Source+"\x00"+strings.ToLower(a.Model), b.Source+"\x00"+strings.ToLower(b.Model))
	})
	if len(out) > store.MaxCachedModels {
		out = out[:store.MaxCachedModels]
	}
	return out
}

type dirUsage struct {
	bytes      int64
	files      int
	incomplete bool // HuggingFace's unfinished blobs end in .incomplete
	latest     time.Time
}

func (u dirUsage) modified() *time.Time {
	if u.latest.IsZero() {
		return nil
	}
	t := u.latest.UTC().Truncate(time.Second)
	return &t
}

// usage sums the regular files under dir (symlinks, such as HuggingFace's
// snapshot links into blobs, are not followed or counted).
func usage(dir string) dirUsage {
	var u dirUsage
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		u.bytes += info.Size()
		u.files++
		u.incomplete = u.incomplete || strings.HasSuffix(d.Name(), ".incomplete")
		if info.ModTime().After(u.latest) {
			u.latest = info.ModTime()
		}
		return nil
	})
	return u
}

// modelDirs are a model's directories in the cache, relative to it (slash
// separated). The id must have passed store.ValidateModelRef: it is the only
// input, so nothing outside the cache can come out.
func modelDirs(source, model string) []string {
	if source == store.ModelSourceHF {
		enc := "models--" + strings.ReplaceAll(model, "/", "--")
		return []string{"hub/" + enc, "hub/.locks/" + enc}
	}
	org, name, _ := strings.Cut(model, "/")
	var out []string
	for _, base := range []string{"modelscope/models", "modelscope"} {
		for _, n := range slices.Compact([]string{strings.ReplaceAll(name, ".", "___"), name}) {
			out = append(out, base+"/"+org+"/"+n, base+"/"+msTemp+"/"+org+"/"+n)
		}
	}
	return out
}

// modelBytes is a model's size in the cache so far.
func (m *manager) modelBytes(source, model string) int64 {
	var n int64
	for _, d := range modelDirs(source, model) {
		n += usage(filepath.Join(m.hfCache, filepath.FromSlash(d))).bytes
	}
	return n
}

// modelTaskSnapshot returns task statuses to report with the next heartbeat.
func (m *manager) modelTaskSnapshot() []store.ModelTaskStatus {
	f := &m.files
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]store.ModelTaskStatus, 0, len(f.results))
	for _, st := range f.results {
		out = append(out, st)
	}
	slices.SortFunc(out, func(a, b store.ModelTaskStatus) int { return strings.Compare(a.ID, b.ID) })
	return out
}

func (m *manager) setTaskStatus(st store.ModelTaskStatus) {
	if len(st.Message) > 3000 {
		st.Message = st.Message[len(st.Message)-3000:]
	}
	f := &m.files
	f.mu.Lock()
	if f.results == nil {
		f.results = map[string]store.ModelTaskStatus{}
	}
	changed := f.results[st.ID].State != st.State
	f.results[st.ID] = st
	if store.ModelTaskFinal(st.State) {
		f.dirty = true // the cache changed: rescan
	}
	f.mu.Unlock()
	if changed {
		select {
		case m.changed <- struct{}{}:
		default:
		}
	}
}

type taskContainer struct{ id, taskID, state, status string }

func (m *manager) listTaskContainers(ctx context.Context) (map[string]taskContainer, error) {
	out, err := m.dockerCmd(ctx, 20*time.Second, "ps", "-a", "--filter", "label="+labelTask,
		"--format", `{{.ID}}	{{.Label "`+labelTask+`"}}	{{.State}}	{{.Status}}`)
	if err != nil {
		return nil, err
	}
	res := map[string]taskContainer{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Split(line, "\t")
		if len(f) == 4 && f[1] != "" {
			res[f[1]] = taskContainer{id: f[0], taskID: f[1], state: f[2], status: f[3]}
		}
	}
	return res, nil
}

var reExited = regexp.MustCompile(`Exited \((-?[0-9]+)\)`)
var reTaskID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// ReconcileModelTasks converges task containers to the gateway's list of
// unfinished tasks: starts queued ones (at most maxDownloads downloads at a
// time), records results of finished containers and removes containers of
// tasks the gateway no longer lists. It returns at once if a previous run is
// still in progress.
func (m *manager) ReconcileModelTasks(tasks []store.ModelTaskSpec) {
	f := &m.files
	if !f.running.TryLock() {
		return
	}
	defer f.running.Unlock()
	ctx := context.Background()
	have, err := m.listTaskContainers(ctx)
	if err != nil {
		slog.Warn("model tasks", "err", err)
		return
	}
	want := map[string]bool{}
	for _, t := range tasks {
		want[t.ID] = true
	}
	for id, c := range have { // canceled, or ended and already reported
		if !want[id] {
			if out, err := m.dockerCmd(ctx, time.Minute, "rm", "-f", c.id); err != nil {
				slog.Warn("remove model task container", "id", c.id, "err", err, "out", out)
			}
		}
	}
	f.mu.Lock()
	for id := range f.results {
		if !want[id] {
			delete(f.results, id)
		}
	}
	f.mu.Unlock()

	busy := 0
	for _, c := range have {
		if want[c.taskID] && c.state == "running" {
			busy++
		}
	}
	for _, t := range tasks {
		f.mu.Lock()
		prev, known := f.results[t.ID]
		f.mu.Unlock()
		if known && store.ModelTaskFinal(prev.State) {
			continue // reported until the gateway drops it
		}
		st := store.ModelTaskStatus{ID: t.ID}
		if msg := t.Validate(); msg != "" || !reTaskID.MatchString(t.ID) {
			if msg == "" {
				msg = "任务编号无效"
			}
			st.State, st.Message = store.ModelTaskFailed, msg
			m.setTaskStatus(st)
			continue
		}
		active := store.ModelTaskDownloading
		if t.Action == store.ModelTaskDelete {
			active = store.ModelTaskDeleting
		}
		if c, ok := have[t.ID]; ok {
			st.Bytes = m.modelBytes(t.Source, t.Model)
			switch c.state {
			case "running", "created", "restarting":
				st.State = active
			default: // exited, dead
				code := -1
				if sm := reExited.FindStringSubmatch(c.status); sm != nil {
					code, _ = strconv.Atoi(sm[1])
				}
				if code == 0 {
					st.State = store.ModelTaskDone
				} else {
					logs, _ := m.dockerCmd(ctx, 10*time.Second, "logs", "--tail", "30", c.id)
					st.State, st.Message = store.ModelTaskFailed, hideToken(t, logs)
					if st.Message == "" {
						st.Message = "容器已退出（" + c.status + "）"
					}
				}
				_, _ = m.dockerCmd(ctx, time.Minute, "rm", "-f", c.id)
			}
			m.setTaskStatus(st)
			continue
		}
		if t.Action == store.ModelTaskDownload && busy >= maxDownloads {
			st.State, st.Message = store.ModelTaskQueued, "等待其他下载完成"
			m.setTaskStatus(st)
			continue
		}
		img, msg := m.taskImage(ctx, t)
		if msg != "" {
			st.State, st.Message = store.ModelTaskFailed, msg
			m.setTaskStatus(st)
			continue
		}
		if ready, pullErr := m.ensureImage(ctx, img); !ready {
			if pullErr != "" {
				st.State, st.Message = store.ModelTaskFailed, "拉取镜像失败："+pullErr
			} else {
				st.State, st.Message = store.ModelTaskQueued, "正在拉取镜像 "+img
			}
			m.setTaskStatus(st)
			continue
		}
		if out, err := m.dockerCmd(ctx, 10*time.Minute, m.taskArgs(t, img)...); err != nil {
			st.State, st.Message = store.ModelTaskFailed, "启动失败："+hideToken(t, out)
			m.setTaskStatus(st)
			continue
		}
		if t.Action == store.ModelTaskDownload {
			busy++
		}
		st.State = active
		st.Bytes = m.modelBytes(t.Source, t.Model)
		m.setTaskStatus(st)
	}
}

func hideToken(t store.ModelTaskSpec, s string) string {
	if tok := taskToken(t); tok != "" {
		s = strings.ReplaceAll(s, tok, "***")
	}
	return s
}

// taskToken and taskEndpoint: the task's own, else the agent's environment. The
// agent's token is only for the agent's endpoint, not for one a task names.
func taskToken(t store.ModelTaskSpec) string {
	if t.HFToken == "" && t.HFEndpoint != "" && t.HFEndpoint != os.Getenv("HF_ENDPOINT") {
		return ""
	}
	return cmp.Or(t.HFToken, os.Getenv("HF_TOKEN"))
}
func taskEndpoint(t store.ModelTaskSpec) string {
	return cmp.Or(t.HFEndpoint, os.Getenv("HF_ENDPOINT"))
}

// taskImage picks the image a task runs in: the task's own if allowed, else
// an allowed image already on the node (vLLM first: it ships huggingface_hub
// and modelscope), else the first allowed image, which is then pulled.
func (m *manager) taskImage(ctx context.Context, t store.ModelTaskSpec) (string, string) {
	if t.Image != "" {
		if !m.imageAllowed(t.Image) {
			return "", "镜像不在本节点允许列表中：" + strings.Join(m.allowedImages, ", ")
		}
		return t.Image, ""
	}
	if len(m.allowedImages) == 0 {
		return "", "本节点没有允许的镜像（RST_FABRIC_ALLOWED_IMAGES）"
	}
	out, _ := m.dockerCmd(ctx, 20*time.Second, "images", "--format", "{{.Repository}}:{{.Tag}}")
	var local []string
	for _, img := range strings.Split(out, "\n") {
		img = strings.TrimSpace(img)
		if !strings.HasSuffix(img, ":<none>") && m.imageAllowed(img) {
			local = append(local, img)
		}
	}
	for _, kind := range []string{"vllm", "sglang", ""} {
		for _, img := range local {
			if strings.Contains(img, kind) {
				return img, ""
			}
		}
	}
	return m.allowedImages[0], ""
}

// taskArgs is the docker run command of a task. Only validated values reach
// it, and the image comes before anything from the task besides env values.
func (m *manager) taskArgs(t store.ModelTaskSpec, img string) []string {
	args := []string{"run", "-d", "--name", "rst-fabric-mf-" + t.ID, "--label", labelTask + "=" + t.ID,
		"-v", m.hfCache + ":" + cacheMount, "-e", "HF_HOME=" + cacheMount, "-e", "MODELSCOPE_CACHE=" + cacheMount + "/modelscope"}
	if t.Action == store.ModelTaskDelete {
		args = append(args, "--network", "none", "--entrypoint", "python3", img, "-c", deleteScript)
		for _, d := range modelDirs(t.Source, t.Model) {
			args = append(args, path.Join(cacheMount, d))
		}
		return args
	}
	endpoint, token := taskEndpoint(t), taskToken(t)
	if endpoint != "" && t.Source == store.ModelSourceHF {
		args = append(args, "-e", "HF_ENDPOINT="+endpoint)
	}
	if token != "" && t.Source == store.ModelSourceHF {
		args = append(args, "-e", "HF_TOKEN="+token)
	}
	return append(args, "--entrypoint", "python3", img, "-c", downloadScript, t.Source, t.Model, t.Revision)
}
