// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package main

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// AMD GPUs are read from the amdgpu driver's sysfs files: unlike the output
// of rocm-smi and amd-smi, which has changed between ROCm releases, these
// are a stable kernel interface and need no ROCm tools on the host.
// sysRoot and rocmRoot are replaced in tests.
var (
	sysRoot  = "/sys"
	rocmRoot = "/opt/rocm"
)

// amdCard is one AMD GPU; its index is its position in amdCards.
type amdCard struct {
	slot   string // PCI address, e.g. 0000:03:00.0
	dev    string // the sysfs device directory
	render string // e.g. renderD128, the node a container is given
}

// minVRAM leaves out integrated GPUs, which have a small carve-out of
// system memory and cannot hold a model.
const minVRAM = 2 << 30

func readTrim(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func readNum(path string) (float64, bool) {
	f, err := strconv.ParseFloat(readTrim(path), 64)
	return f, err == nil
}

// amdCards lists the host's AMD GPUs in PCI order.
func amdCards(root string) []amdCard {
	nodes, _ := filepath.Glob(filepath.Join(root, "class", "drm", "renderD*"))
	var cards []amdCard
	for _, n := range nodes {
		dev := filepath.Join(n, "device")
		if readTrim(filepath.Join(dev, "vendor")) != "0x1002" {
			continue
		}
		if v, _ := readNum(filepath.Join(dev, "mem_info_vram_total")); v < minVRAM {
			continue
		}
		slot := filepath.Base(n)
		for _, line := range strings.Split(readTrim(filepath.Join(dev, "uevent")), "\n") {
			if s, ok := strings.CutPrefix(line, "PCI_SLOT_NAME="); ok {
				slot = s
			}
		}
		cards = append(cards, amdCard{slot: slot, dev: dev, render: filepath.Base(n)})
	}
	sort.Slice(cards, func(i, j int) bool { return cards[i].slot < cards[j].slot })
	return cards
}

// nvidiaDevice exists on a host with the NVIDIA driver loaded; tests replace it.
var nvidiaDevice = "/dev/nvidiactl"

// amdHost returns the AMD GPUs containers run on: none on a host that also
// has NVIDIA GPUs, which are then the ones reported and used.
func amdHost() []amdCard {
	if _, err := os.Stat(nvidiaDevice); err == nil {
		return nil
	}
	return amdCards(sysRoot)
}

// amdNames names the common data-center and workstation cards whose
// sysfs has no product_name.
var amdNames = map[string]string{
	"0x738c": "AMD Instinct MI100",
	"0x740c": "AMD Instinct MI250X / MI250",
	"0x740f": "AMD Instinct MI210",
	"0x74a1": "AMD Instinct MI300X",
	"0x744c": "AMD Radeon RX 7900 XTX / XT",
	"0x7448": "AMD Radeon PRO W7900",
}

// amdGPUs reports the AMD GPUs, false when there are none.
func amdGPUs(root string) ([]store.GPU, bool) {
	cards := amdCards(root)
	if len(cards) == 0 {
		return nil, false
	}
	gpus := make([]store.GPU, 0, len(cards))
	for i, c := range cards {
		g := store.GPU{Index: i, Name: readTrim(filepath.Join(c.dev, "product_name")), UUID: c.slot}
		if g.Name == "" {
			id := readTrim(filepath.Join(c.dev, "device"))
			if g.Name = amdNames[id]; g.Name == "" {
				g.Name = "AMD GPU " + id
			}
		}
		if id := readTrim(filepath.Join(c.dev, "unique_id")); id != "" {
			g.UUID = "AMD-" + id
		}
		g.Utilization, _ = readNum(filepath.Join(c.dev, "gpu_busy_percent"))
		if v, ok := readNum(filepath.Join(c.dev, "mem_info_vram_total")); ok {
			g.MemoryTotal = v / (1 << 20)
		}
		if v, ok := readNum(filepath.Join(c.dev, "mem_info_vram_used")); ok {
			g.MemoryUsed = v / (1 << 20)
		}
		if hw, _ := filepath.Glob(filepath.Join(c.dev, "hwmon", "hwmon*")); len(hw) > 0 {
			if v, ok := readNum(filepath.Join(hw[0], "temp1_input")); ok {
				g.Temperature = v / 1000 // millidegrees
			}
			for _, f := range []string{"power1_average", "power1_input"} { // microwatts
				if v, ok := readNum(filepath.Join(hw[0], f)); ok {
					g.PowerDraw = v / 1e6
					break
				}
			}
			if v, ok := readNum(filepath.Join(hw[0], "power1_cap")); ok && v > 0 {
				w := v / 1e6
				g.PowerLimit = &w
			}
		}
		gpus = append(gpus, g)
	}
	return gpus, true
}

// amdVersions returns the amdgpu driver version (only a DKMS driver has one;
// an in-kernel driver goes with the kernel version) and the ROCm version.
func amdVersions(root, rocm string) (driver, rocmVersion string) {
	driver = readTrim(filepath.Join(root, "module", "amdgpu", "version"))
	rocmVersion, _, _ = strings.Cut(readTrim(filepath.Join(rocm, ".info", "version")), "-")
	return driver, rocmVersion
}

// amdDockerArgs gives the container the selected GPUs ("all" or "0,2"): the
// compute interface plus each GPU's render node, so a container cannot use
// the other GPUs. The error says why the selection does not fit this host.
func amdDockerArgs(cards []amdCard, gpus string) ([]string, string) {
	args := []string{"--device", "/dev/kfd", "--group-add", "video", "--security-opt", "seccomp=unconfined"}
	if gpus == "all" {
		for _, c := range cards {
			args = append(args, "--device", "/dev/dri/"+c.render)
		}
		return args, ""
	}
	for _, s := range strings.Split(gpus, ",") {
		if strings.Contains(s, ":") {
			return nil, "AMD GPU 没有 MIG 切片，请按编号选择"
		}
		i, _ := strconv.Atoi(s)
		if i >= len(cards) {
			return nil, "本节点没有编号为 " + s + " 的 GPU"
		}
		args = append(args, "--device", "/dev/dri/"+cards[i].render)
	}
	return args, ""
}

// sampleAMD reads the GPUs' utilization n times, utilSampleEvery apart.
func (s *utilSampler) sampleAMD(ctx context.Context, cards []amdCard, n int) {
	for range n {
		now := time.Now()
		for i, c := range cards {
			if v, ok := readNum(filepath.Join(c.dev, "gpu_busy_percent")); ok {
				s.add(strconv.Itoa(i)+","+strconv.FormatFloat(v, 'f', -1, 64), now)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(utilSampleEvery):
		}
	}
}
