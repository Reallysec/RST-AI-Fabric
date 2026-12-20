// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package store

import "testing"

func TestValidateEngines(t *testing.T) {
	base := DeploymentSpec{Name: "qwen", Image: "lmsysorg/sglang:latest", Model: "Qwen/Qwen3-8B",
		ServedModelName: "qwen", Port: 18002, GPUs: "all", DesiredState: "running"}
	for _, tc := range []struct {
		engine, health, arg string
		ok                  bool
	}{
		{EngineSGLang, "", "--tp-size=2", true},
		{EngineSGLang, "", "--model-path=/x", false},
		{EngineSGLang, "", "--api-key=x", false},
		{EngineSGLang, "", "--admin-api-key=x", true},
		{EngineTRTLLM, "", "--tensor_parallel_size=2", true},
		{EngineTRTLLM, "", "--served_model_name=x", false},
		{EngineCustom, "/v1/ready", "--port=9000", true},
		{EngineCustom, "http://x/", "", false},
		{EngineVLLM, "/ready", "", false}, // known engines have a fixed path
		{"ollama", "", "", false},
	} {
		d := base
		d.Engine, d.HealthPath = tc.engine, tc.health
		if tc.arg != "" {
			d.Args = []string{tc.arg}
		}
		if msg := d.Validate(); (msg == "") != tc.ok {
			t.Errorf("%+v: %q", tc, msg)
		}
	}
}

func TestNodeRuns(t *testing.T) {
	old, current := NodeInfo{}, NodeInfo{Engines: []string{EngineVLLM, EngineSGLang}}
	if !old.Runs(EngineVLLM) || old.Runs(EngineSGLang) || !current.Runs(EngineSGLang) || current.Runs(EngineCustom) {
		t.Fatal("Runs")
	}
}
