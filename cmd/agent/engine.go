// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package main

import (
	"strconv"
	"strings"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// containerPort is the port every engine listens on inside its container.
const containerPort = "8000"

// engines lists what this agent can run, reported to the gateway.
func (m *manager) engines() []string {
	out := []string{store.EngineVLLM, store.EngineSGLang}
	if m.kube != nil || len(amdHost()) == 0 { // TensorRT-LLM runs on NVIDIA only
		out = append(out, store.EngineTRTLLM)
	}
	if m.allowCustom {
		out = append(out, store.EngineCustom)
	}
	return out
}

// engineArgs is everything after the image name: it goes to the engine,
// never to Docker. The address is the one inside the container (it must
// accept Docker's port forwarding); what the host exposes is decided by -p.
func engineArgs(sp store.DeploymentSpec) []string {
	key := sp.Env[store.DeploymentKeyEnv]
	var args []string
	switch sp.EngineName() {
	case store.EngineSGLang:
		// The image has no entrypoint. SGLang takes its key only as an argument;
		// /health and /metrics answer without it.
		args = []string{"python3", "-m", "sglang.launch_server", "--host", "0.0.0.0", "--port", containerPort,
			"--model-path", sp.Model, "--served-model-name", sp.ServedModelName, "--enable-metrics"}
		if key != "" {
			args = append(args, "--api-key", key)
		}
	case store.EngineTRTLLM:
		// trtllm-serve has no key for inference requests.
		args = []string{"trtllm-serve", sp.Model, "--host", "0.0.0.0", "--port", containerPort, "--served_model_name", sp.ServedModelName}
	case store.EngineCustom:
		r := strings.NewReplacer("{model}", sp.Model, "{name}", sp.ServedModelName, "{port}", containerPort, "{key}", key)
		for _, a := range sp.Args {
			args = append(args, r.Replace(a))
		}
		return args
	default: // the vLLM image's entrypoint is the server; it reads the key from VLLM_API_KEY
		args = []string{"--host", "0.0.0.0", "--port", containerPort, "--model", sp.Model, "--served-model-name", sp.ServedModelName}
		args = append(args, loraArgs(sp.Loras)...)
	}
	return append(args, sp.Args...)
}

// loraArgs makes vLLM serve the adapters. Its own defaults would refuse most
// of them (rank 16) and compute one adapter at a time. The user's arguments
// come later and win.
func loraArgs(loras []store.Lora) []string {
	if len(loras) == 0 {
		return nil
	}
	const onGPU = 4 // each one takes memory from the KV cache
	args := []string{"--enable-lora", "--max-lora-rank", "64", "--max-loras", strconv.Itoa(min(len(loras), onGPU))}
	if len(loras) > onGPU {
		args = append(args, "--max-cpu-loras", strconv.Itoa(len(loras)))
	}
	args = append(args, "--lora-modules")
	for _, l := range loras {
		args = append(args, l.Name+"="+l.Path)
	}
	return args
}
