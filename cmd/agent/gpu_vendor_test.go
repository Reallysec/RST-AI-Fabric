// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

func TestParseMIG(t *testing.T) {
	out := "GPU 0: NVIDIA A100-SXM4-40GB (UUID: GPU-5d5ba0d6-1111)\r\n" +
		"  MIG 3g.20gb     Device  0: (UUID: MIG-c6d4f1ef-aaaa)\r\n" +
		"  MIG 1g.5gb      Device  1: (UUID: MIG-0b2a-bbbb)\r\n" +
		"GPU 1: NVIDIA A100-SXM4-40GB (UUID: GPU-2222)\n" +
		"GPU 2: NVIDIA H100 80GB HBM3 (UUID: GPU-3333)\n" +
		"  MIG 1g.10gb+me  Device  0: (UUID: MIG-cccc)\n"
	got := parseMIG(out)
	want := map[int][]store.MIGDevice{
		0: {{ID: "0:0", Profile: "3g.20gb", UUID: "MIG-c6d4f1ef-aaaa", MemoryMiB: 20480},
			{ID: "0:1", Profile: "1g.5gb", UUID: "MIG-0b2a-bbbb", MemoryMiB: 5120}},
		2: {{ID: "2:0", Profile: "1g.10gb+me", UUID: "MIG-cccc", MemoryMiB: 10240}},
	}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for k, v := range want {
		if !slices.Equal(got[k], v) {
			t.Errorf("GPU %d: got %v, want %v", k, got[k], v)
		}
	}
	if len(parseMIG("GPU 0: Tesla T4 (UUID: GPU-x)\n")) != 0 {
		t.Error("a GPU without MIG has no slices")
	}
}

// fakeCard writes the sysfs files of one GPU under root.
func fakeCard(t *testing.T, root, render, vendor, slot string, files map[string]string) {
	t.Helper()
	dev := filepath.Join(root, "class", "drm", render, "device")
	all := map[string]string{"vendor": vendor, "uevent": "DRIVER=amdgpu\nPCI_SLOT_NAME=" + slot + "\n"}
	for k, v := range files {
		all[k] = v
	}
	for name, content := range all {
		p := filepath.Join(dev, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAMDGPUs(t *testing.T) {
	root := t.TempDir()
	const gib = "206158430208" // 192 GiB
	fakeCard(t, root, "renderD129", "0x1002", "0000:83:00.0", map[string]string{
		"device": "0x74a1", "mem_info_vram_total": gib, "mem_info_vram_used": "1073741824", "gpu_busy_percent": "37",
		"unique_id": "93b5d1e6", "hwmon/hwmon3/temp1_input": "45000", "hwmon/hwmon3/power1_average": "142000000",
		"hwmon/hwmon3/power1_cap": "750000000",
	})
	fakeCard(t, root, "renderD128", "0x1002", "0000:03:00.0", map[string]string{
		"device": "0x1234", "product_name": "AMD Instinct MI325X", "mem_info_vram_total": gib,
		"hwmon/hwmon1/power1_input": "50000000",
	})
	fakeCard(t, root, "renderD130", "0x1002", "0000:c1:00.0", map[string]string{"mem_info_vram_total": "536870912"}) // integrated
	fakeCard(t, root, "renderD131", "0x10de", "0000:41:00.0", map[string]string{"mem_info_vram_total": gib})         // not AMD

	gpus, ok := amdGPUs(root)
	if !ok || len(gpus) != 2 {
		t.Fatalf("got %v %v", ok, gpus)
	}
	a, b := gpus[0], gpus[1] // PCI order
	if a.Index != 0 || a.Name != "AMD Instinct MI325X" || a.UUID != "0000:03:00.0" || a.PowerDraw != 50 || a.PowerLimit != nil {
		t.Errorf("first GPU %+v", a)
	}
	if b.Index != 1 || b.Name != "AMD Instinct MI300X" || b.UUID != "AMD-93b5d1e6" || b.Utilization != 37 ||
		b.MemoryTotal != 196608 || b.MemoryUsed != 1024 || b.Temperature != 45 || b.PowerDraw != 142 || b.PowerLimit == nil || *b.PowerLimit != 750 {
		t.Errorf("second GPU %+v", b)
	}
	if _, ok := amdGPUs(t.TempDir()); ok {
		t.Error("no AMD GPUs on an empty host")
	}

	cards := amdCards(root)
	args, msg := amdDockerArgs(cards, "1")
	if msg != "" || !strings.HasSuffix(strings.Join(args, " "), "--device /dev/dri/renderD129") || slices.Contains(args, "/dev/dri/renderD128") {
		t.Errorf("one GPU: %v %q", args, msg)
	}
	args, _ = amdDockerArgs(cards, "all")
	if !slices.Contains(args, "/dev/kfd") || !slices.Contains(args, "/dev/dri/renderD128") || !slices.Contains(args, "/dev/dri/renderD129") {
		t.Errorf("all: %v", args)
	}
	for _, sel := range []string{"2", "0:1"} {
		if _, msg := amdDockerArgs(cards, sel); msg == "" {
			t.Errorf("%s should be refused", sel)
		}
	}
}

// On an AMD host the container gets the AMD devices instead of --gpus, and
// the deployment's hash (its container label) is unchanged.
func TestAMDRunArgs(t *testing.T) {
	root := t.TempDir()
	fakeCard(t, root, "renderD128", "0x1002", "0000:03:00.0", map[string]string{"mem_info_vram_total": "206158430208"})
	oldSys, oldNV := sysRoot, nvidiaDevice
	sysRoot, nvidiaDevice = root, filepath.Join(root, "no-nvidia")
	t.Cleanup(func() { sysRoot, nvidiaDevice = oldSys, oldNV })

	m := &manager{allowedImages: []string{"vllm/vllm-openai-rocm"}, hfCache: "/hf"}
	sp := store.DeploymentSpec{ID: "d1", Name: "qwen", Image: "vllm/vllm-openai-rocm:latest", Model: "Qwen/Qwen3-8B",
		ServedModelName: "qwen", Port: 18000, GPUs: "0", DesiredState: "running"}
	args := strings.Join(m.runArgs(sp), " ")
	if strings.Contains(args, "--gpus") || !strings.Contains(args, "--device /dev/kfd") || !strings.Contains(args, "--device /dev/dri/renderD128") ||
		!strings.Contains(args, "rst-fabric.spec="+sp.Hash()) {
		t.Errorf("args: %s", args)
	}
	if msg := m.refuse(sp); msg != "" {
		t.Errorf("refused: %s", msg)
	}
	sp.GPUs = "1"
	if m.refuse(sp) == "" {
		t.Error("a GPU the host does not have must be refused")
	}
	if slices.Contains(m.engines(), store.EngineTRTLLM) {
		t.Error("TensorRT-LLM offered on AMD")
	}

	_ = os.WriteFile(nvidiaDevice, nil, 0o644) // NVIDIA as well: NVIDIA wins
	sp.GPUs = "0"
	if args := strings.Join(m.runArgs(sp), " "); !strings.Contains(args, `--gpus "device=0"`) {
		t.Errorf("mixed host args: %s", args)
	}
}

func TestAMDVersions(t *testing.T) {
	root, rocm := t.TempDir(), t.TempDir()
	if d, r := amdVersions(root, rocm); d != "" || r != "" {
		t.Errorf("nothing installed: %q %q", d, r)
	}
	for p, v := range map[string]string{filepath.Join(root, "module", "amdgpu", "version"): "6.12.12",
		filepath.Join(rocm, ".info", "version"): "7.0.2-56"} {
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		_ = os.WriteFile(p, []byte(v+"\n"), 0o644)
	}
	if d, r := amdVersions(root, rocm); d != "6.12.12" || r != "7.0.2" {
		t.Errorf("got %q %q", d, r)
	}
}
