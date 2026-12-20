// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package store

import "testing"

func TestValidateRejectsReservedArgSpellings(t *testing.T) {
	base := DeploymentSpec{Name: "qwen", Image: "vllm/vllm-openai:v0.32.0", Model: "Qwen/Qwen2.5-0.5B-Instruct",
		ServedModelName: "qwen", Port: 18002, GPUs: "all", DesiredState: "running"}
	for _, args := range [][]string{
		{"--served_model_name=other"},
		{"--served_model_name", "other"},
		{"--served-model", "other"}, // argparse prefix
		{"--HOST=0.0.0.0"},
		{"--po", "9000"},
		{"--model=/etc"},
	} {
		s := base
		s.Args = args
		if s.Validate() == "" {
			t.Errorf("%q accepted", args)
		}
	}
	for _, args := range [][]string{
		{"--max-model-len", "4096"},
		{"--max_model_len=4096"},
		{"--model-impl", "vllm"},
		{"--enable-prefix-caching"},
		{"--port-range"}, // not a prefix of a reserved flag
	} {
		s := base
		s.Args = args
		if msg := s.Validate(); msg != "" {
			t.Errorf("%q rejected: %s", args, msg)
		}
	}
}

func TestValidateGPUs(t *testing.T) {
	base := DeploymentSpec{Name: "qwen", Image: "vllm/vllm-openai:v0.32.0", Model: "Qwen/Qwen2.5-0.5B-Instruct",
		ServedModelName: "qwen", Port: 18002, DesiredState: "running"}
	for _, g := range []string{"all", "0", "0,1", "0:1", "0:0,1:2", "1,2:0"} {
		base.GPUs = g
		if msg := base.Validate(); msg != "" {
			t.Errorf("%q rejected: %s", g, msg)
		}
	}
	for _, g := range []string{"", "0:", ":1", "0::1", "0:1:2", "MIG-abc", "0, 1", "0;1"} {
		base.GPUs = g
		if base.Validate() == "" {
			t.Errorf("%q accepted", g)
		}
	}
}
