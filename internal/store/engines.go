// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package store

import (
	"regexp"
	"slices"
	"strings"
)

// Inference engines a deployment can run.
const (
	EngineVLLM   = "vllm"
	EngineSGLang = "sglang"
	EngineTRTLLM = "trtllm"
	// EngineCustom runs an image with a command the administrator writes.
	// A node accepts it only with RST_FABRIC_ALLOW_CUSTOM_ENGINE=1, because the
	// command is not limited to the arguments of a known server.
	EngineCustom = "custom"
)

// DefaultHealthPath answers 200 once the model is loaded, on every known engine.
const DefaultHealthPath = "/health"

// reservedArgs are the flags the agent sets itself; overriding them would
// break routing.
var reservedArgs = map[string][]string{
	EngineVLLM:   {"--host", "--port", "--model", "--served-model-name"},
	EngineSGLang: {"--host", "--port", "--model", "--model-path", "--served-model-name", "--api-key"},
	EngineTRTLLM: {"--host", "--port", "--served-model-name"},
	EngineCustom: nil,
}

var reHealthPath = regexp.MustCompile(`^/[A-Za-z0-9_./-]{0,99}$`)

// EngineName is the engine of d; agents and databases from before engines
// existed leave it empty, which means vLLM.
func (d DeploymentSpec) EngineName() string {
	if d.Engine == "" {
		return EngineVLLM
	}
	return d.Engine
}

// Health is the path that answers 200 when the container is ready.
func (d DeploymentSpec) Health() string {
	if d.EngineName() == EngineCustom && d.HealthPath != "" {
		return d.HealthPath
	}
	return DefaultHealthPath
}

// Runs reports whether the node's agent can run engine. Agents from before
// engines existed report none and run vLLM only.
func (n NodeInfo) Runs(engine string) bool {
	return engine == EngineVLLM || slices.Contains(n.Engines, engine)
}

// reservedArg returns the reserved flag that argument a would set, or "".
// "_" and "-" in flag names are alike to these parsers (--served_model_name)
// and argparse accepts unambiguous prefixes (--served-model), so both forms
// are matched.
func reservedArg(engine, a string) string {
	name, _, _ := strings.Cut(a, "=")
	if !strings.HasPrefix(name, "--") || len(name) < 4 {
		return ""
	}
	name = strings.ToLower(strings.ReplaceAll(name, "_", "-"))
	for _, r := range reservedArgs[engine] {
		if strings.HasPrefix(r, name) {
			return r
		}
	}
	return ""
}
