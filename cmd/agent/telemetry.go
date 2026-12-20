// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package main

import (
	"bytes"
	"context"
	"encoding/csv"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// Extended GPU telemetry is queried separately from the base query: older
// drivers reject unknown fields and fail the whole query, and the base
// numbers must keep working there.
const extendedFields = "index,power.limit,fan.speed,ecc.errors.uncorrected.volatile.total,clocks.sm,clocks.max.sm,clocks.mem,pstate,pcie.link.gen.current,pcie.link.width.current"

func smi(args ...string) ([][]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "nvidia-smi", args...).Output()
	if err != nil {
		return nil, err
	}
	r := csv.NewReader(bytes.NewReader(out))
	r.TrimLeadingSpace = true
	r.FieldsPerRecord = -1
	return r.ReadAll()
}

// optNum parses a field that may be "[N/A]", "N/A" or "[Not Supported]".
func optNum(s string) *float64 {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return nil
	}
	return &f
}

func extendGPUs(gpus []store.GPU) {
	if len(gpus) == 0 {
		return
	}
	byIndex := map[int]*store.GPU{}
	byUUID := map[string]*store.GPU{}
	for i := range gpus {
		byIndex[gpus[i].Index] = &gpus[i]
		byUUID[gpus[i].UUID] = &gpus[i]
	}
	if rows, err := smi("--query-gpu="+extendedFields, "--format=csv,noheader,nounits"); err == nil {
		for _, r := range rows {
			if len(r) < 10 {
				continue
			}
			idx, _ := strconv.Atoi(strings.TrimSpace(r[0]))
			g := byIndex[idx]
			if g == nil {
				continue
			}
			g.PowerLimit = optNum(r[1])
			g.FanPct = optNum(r[2])
			if e := optNum(r[3]); e != nil {
				n := int64(*e)
				g.ECCErrors = &n
			}
			if v := optNum(r[4]); v != nil {
				g.SMClock = *v
			}
			if v := optNum(r[5]); v != nil {
				g.SMClockMax = *v
			}
			if v := optNum(r[6]); v != nil {
				g.MemClock = *v
			}
			if p := strings.TrimSpace(r[7]); strings.HasPrefix(p, "P") {
				g.PState = p
			}
			gen, width := optNum(r[8]), optNum(r[9])
			if gen != nil && width != nil {
				g.PCIe = "Gen" + strconv.Itoa(int(*gen)) + " x" + strconv.Itoa(int(*width))
			}
		}
	}
	if rows, err := smi("--query-compute-apps=gpu_uuid,pid,process_name,used_memory", "--format=csv,noheader,nounits"); err == nil {
		for _, r := range rows {
			if len(r) < 4 {
				continue
			}
			g := byUUID[strings.TrimSpace(r[0])]
			if g == nil {
				continue
			}
			pid, _ := strconv.Atoi(strings.TrimSpace(r[1]))
			mem := 0.0
			if v := optNum(r[3]); v != nil {
				mem = *v
			}
			// Windows (WDDM) also lists graphics apps with no attributable memory.
			if mem <= 0 || len(g.Processes) >= 32 {
				continue
			}
			name := strings.TrimSpace(r[2])
			if len(name) > 200 {
				name = name[:200]
			}
			g.Processes = append(g.Processes, store.GPUProcess{PID: pid, Name: name, MemoryMiB: mem})
		}
	}
}

var (
	cudaOnce    sync.Once
	cudaVersion string
	cudaRe      = regexp.MustCompile(`CUDA Version:\s*([0-9.]+)`)
)

// cuda reads the driver's CUDA version from the nvidia-smi banner once.
func cuda() string {
	cudaOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if out, err := exec.CommandContext(ctx, "nvidia-smi").Output(); err == nil {
			if m := cudaRe.FindSubmatch(out); m != nil {
				cudaVersion = string(m[1])
			}
		}
	})
	return cudaVersion
}

// readHostDetails fills OS, kernel, CPU model and uptime from /proc and
// /etc (Linux only; left empty elsewhere).
func readHostDetails(info *store.NodeInfo) {
	if b, err := os.ReadFile("/etc/os-release"); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			if v, ok := strings.CutPrefix(line, "PRETTY_NAME="); ok {
				info.OSName = strings.Trim(strings.TrimSpace(v), `"`)
			}
		}
	}
	if b, err := os.ReadFile("/proc/sys/kernel/osrelease"); err == nil {
		info.Kernel = strings.TrimSpace(string(b))
	}
	if b, err := os.ReadFile("/proc/cpuinfo"); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			if k, v, ok := strings.Cut(line, ":"); ok && strings.TrimSpace(k) == "model name" {
				info.CPUModel = strings.TrimSpace(v)
				break
			}
		}
	}
	if b, err := os.ReadFile("/proc/uptime"); err == nil {
		if f := strings.Fields(string(b)); len(f) > 0 {
			info.UptimeSeconds, _ = strconv.ParseFloat(f[0], 64)
		}
	}
	info.Disks = disks([]string{"/", "/var/lib/docker", mgr.hfCache, mgr.modelDir})
}
