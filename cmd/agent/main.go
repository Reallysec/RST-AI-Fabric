// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

// Command agent runs on each GPU server and reports GPU and host telemetry
// to RST AI Fabric every 15 seconds. In a Kubernetes cluster (see kube.go) one
// agent stands for the whole cluster.
//
//	RST_FABRIC_SERVER=https://ai.example.com RST_FABRIC_NODE_TOKEN=fnd_... rst-ai-fabric-agent
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

var Version = "dev"

var mgr = newManager()

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	server := strings.TrimRight(os.Getenv("RST_FABRIC_SERVER"), "/")
	token := os.Getenv("RST_FABRIC_NODE_TOKEN")
	if server == "" || token == "" {
		fmt.Fprintln(os.Stderr, "set RST_FABRIC_SERVER (e.g. https://ai.example.com) and RST_FABRIC_NODE_TOKEN (created in 控制台 → 节点)")
		os.Exit(2)
	}
	if mgr.kube = clusterFromEnv(); mgr.kube != nil {
		mgr.enabled = true
	}
	if len(os.Args) > 1 && os.Args[1] == "-once" {
		info := collect()
		_ = json.NewEncoder(os.Stdout).Encode(info)
		return
	}
	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// restart ends the loop after an update is staged; systemd (Restart=always)
	// starts the installed binary again, which execs the staged one.
	ctx, restart := context.WithCancel(sigCtx)
	defer restart()
	upd := newUpdater(server, token, os.Getenv, restart)
	upd.execStagedAtStart(os.Getenv) // returns only if this binary keeps running
	hc := &http.Client{Timeout: 10 * time.Second}
	if mgr.kube == nil {
		go utilization.run(ctx)
	}
	interval := 15 * time.Second
	slog.Info("agent started", "server", server, "version", Version, "manage", mgr.enabled,
		"auto_update", upd.enabled, "state_dir", upd.dir)
	if !upd.enabled {
		slog.Info("agent auto-update unavailable", "reason", upd.why)
	}
	for {
		if next, adv, err := report(ctx, hc, server, token); err != nil {
			if ctx.Err() == nil {
				slog.Warn("report failed", "err", err)
			}
		} else {
			if next > 0 {
				interval = next
			}
			upd.heartbeatOK()
			upd.offer(ctx, adv)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		case <-mgr.changed: // or the console shows a container that is being recreated as running
		}
	}
}

func report(ctx context.Context, hc *http.Client, server, token string) (time.Duration, *agentAdvert, error) {
	host, _ := os.Hostname()
	payload := map[string]any{"hostname": host, "info": collect()}
	if mgr.enabled {
		payload["deployments"] = mgr.snapshot()
	}
	if mgr.modelFilesEnabled() { // a gateway without model files ignores both
		if c := mgr.modelCache(); c != nil {
			payload["model_cache"] = c
		}
		payload["model_tasks"] = mgr.modelTaskSnapshot()
	}
	body, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server+"/api/agent/heartbeat", bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("User-Agent", "rst-ai-fabric-agent/"+Version)
	resp, err := hc.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return 0, nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, b)
	}
	var out struct {
		Interval    int                    `json:"interval_seconds"`
		Deployments []store.DeploymentSpec `json:"deployments"`
		AgentUpdate *agentAdvert           `json:"agent_update"`
		// Unfinished model file tasks; absent (nil) from a gateway without
		// model files, which must not cancel anything.
		ModelTasks []store.ModelTaskSpec `json:"model_tasks"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return 0, nil, err
	}
	if mgr.enabled && out.Deployments != nil {
		go mgr.Reconcile(out.Deployments)
	}
	if mgr.modelFilesEnabled() && out.ModelTasks != nil {
		go mgr.ReconcileModelTasks(out.ModelTasks)
	}
	return time.Duration(out.Interval) * time.Second, out.AgentUpdate, nil
}

func collect() store.NodeInfo {
	if mgr.kube != nil {
		return mgr.kube.collect(context.Background(), mgr)
	}
	info := store.NodeInfo{OS: runtime.GOOS, Arch: runtime.GOARCH, AgentVersion: Version, CPUs: runtime.NumCPU(), GPUs: []store.GPU{}}
	readHost(&info)
	gpus, driver, err := nvidiaSMI()
	if err != nil && len(amdHost()) > 0 {
		if amd, ok := amdGPUs(sysRoot); ok {
			gpus, err, info.GPUVendor = amd, nil, "amd"
			driver, info.ROCm = amdVersions(sysRoot, rocmRoot)
		}
	}
	if err != nil {
		info.Error = err.Error()
	}
	if err == nil {
		if info.GPUVendor == "" {
			extendGPUs(gpus)
			addMIG(gpus)
			info.CUDA = cuda()
		}
		now := time.Now()
		for i := range gpus {
			if a, ok := utilization.avg(gpus[i].Index, now); ok {
				gpus[i].UtilizationAvg = &a
			}
		}
	}
	readHostDetails(&info)
	info.GPUs, info.Driver = gpus, driver
	if mgr.enabled {
		info.Engines, info.Loras = mgr.engines(), true
		info.Manage, info.Docker, info.AllowedImages, info.AdvertiseHost = true, mgr.dockerVersion(), mgr.allowedImages, mgr.advertiseHost
		info.ModelFiles = true
	}
	return info
}

func nvidiaSMI() ([]store.GPU, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "nvidia-smi",
		"--query-gpu=index,name,uuid,utilization.gpu,memory.used,memory.total,temperature.gpu,power.draw,driver_version",
		"--format=csv,noheader,nounits").Output()
	if err != nil {
		return []store.GPU{}, "", fmt.Errorf("nvidia-smi: %w", err)
	}
	rows, err := csv.NewReader(bytes.NewReader(out)).ReadAll()
	if err != nil {
		return []store.GPU{}, "", err
	}
	num := func(s string) float64 {
		f, _ := strconv.ParseFloat(strings.TrimSpace(s), 64) // "[N/A]" -> 0
		return f
	}
	gpus := []store.GPU{}
	driver := ""
	for _, r := range rows {
		if len(r) < 9 {
			continue
		}
		idx, _ := strconv.Atoi(strings.TrimSpace(r[0]))
		gpus = append(gpus, store.GPU{Index: idx, Name: strings.TrimSpace(r[1]), UUID: strings.TrimSpace(r[2]),
			Utilization: num(r[3]), MemoryUsed: num(r[4]), MemoryTotal: num(r[5]), Temperature: num(r[6]), PowerDraw: num(r[7])})
		driver = strings.TrimSpace(r[8])
	}
	return gpus, driver, nil
}

// readHost fills memory and load from /proc (Linux only; zero elsewhere).
func readHost(info *store.NodeInfo) {
	if f, err := os.Open("/proc/meminfo"); err == nil {
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			fields := strings.Fields(sc.Text())
			if len(fields) < 2 {
				continue
			}
			kb, _ := strconv.ParseFloat(fields[1], 64)
			switch fields[0] {
			case "MemTotal:":
				info.MemTotalMiB = kb / 1024
			case "MemAvailable:":
				info.MemAvailMiB = kb / 1024
			}
		}
		f.Close()
	}
	if b, err := os.ReadFile("/proc/loadavg"); err == nil {
		if f := strings.Fields(string(b)); len(f) > 0 {
			info.Load1, _ = strconv.ParseFloat(f[0], 64)
			if len(f) > 2 {
				info.Load5, _ = strconv.ParseFloat(f[1], 64)
				info.Load15, _ = strconv.ParseFloat(f[2], 64)
			}
		}
	}
}
