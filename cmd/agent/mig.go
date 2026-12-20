// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package main

import (
	"context"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// nvidia-smi -L lists each GPU followed by its MIG slices:
//
//	GPU 0: NVIDIA A100-SXM4-40GB (UUID: GPU-5d5b...)
//	  MIG 3g.20gb     Device  0: (UUID: MIG-c6d4...)
var (
	reListGPU = regexp.MustCompile(`^GPU (\d+):`)
	reListMIG = regexp.MustCompile(`^\s+MIG (\S+)\s+Device\s+(\d+): \(UUID: ([^)]+)\)`)
	reMIGMem  = regexp.MustCompile(`\.(\d+)gb`)
)

// parseMIG returns the MIG slices of each GPU index.
func parseMIG(out string) map[int][]store.MIGDevice {
	res := map[int][]store.MIGDevice{}
	gpu := -1
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		if m := reListGPU.FindStringSubmatch(line); m != nil {
			gpu, _ = strconv.Atoi(m[1])
			continue
		}
		m := reListMIG.FindStringSubmatch(line)
		if m == nil || gpu < 0 {
			continue
		}
		d := store.MIGDevice{ID: strconv.Itoa(gpu) + ":" + m[2], Profile: m[1], UUID: m[3]}
		if g := reMIGMem.FindStringSubmatch(m[1]); g != nil {
			gb, _ := strconv.ParseFloat(g[1], 64)
			d.MemoryMiB = gb * 1024
		}
		res[gpu] = append(res[gpu], d)
	}
	return res
}

// addMIG attaches the MIG slices to the GPUs.
func addMIG(gpus []store.GPU) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "nvidia-smi", "-L").Output()
	if err != nil {
		return
	}
	mig := parseMIG(string(out))
	for i := range gpus {
		gpus[i].MIG = mig[gpus[i].Index]
	}
}
