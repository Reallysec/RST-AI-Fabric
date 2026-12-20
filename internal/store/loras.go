// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package store

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Lora is an adapter that a deployment serves next to its base model, under a
// name of its own. vLLM only.
type Lora struct {
	Name string `json:"name" yaml:"name"`
	Path string `json:"path" yaml:"path"` // HuggingFace repository or /models/... on the node
}

const maxLoras = 20

// Names are the model names the deployment answers to.
func (d DeploymentSpec) Names() []string {
	out := []string{d.ServedModelName}
	for _, l := range d.Loras {
		out = append(out, l.Name)
	}
	return out
}

func (d DeploymentSpec) validateLoras() string {
	switch {
	case len(d.Loras) == 0:
		return ""
	case d.EngineName() != EngineVLLM:
		return "LoRA 适配器目前只支持 vLLM"
	case len(d.Loras) > maxLoras:
		return fmt.Sprintf("LoRA 适配器最多 %d 个", maxLoras)
	}
	seen := map[string]bool{d.ServedModelName: true}
	for _, l := range d.Loras {
		if !reServed.MatchString(l.Name) || !reModelRef.MatchString(l.Path) || strings.Contains(l.Path, "..") {
			return "LoRA 适配器的名称或路径格式不正确：" + l.Name
		}
		if seen[l.Name] {
			return "LoRA 适配器的名称重复，或与对外模型名相同：" + l.Name
		}
		seen[l.Name] = true
	}
	for _, a := range d.Args {
		name, _, _ := strings.Cut(strings.ReplaceAll(a, "_", "-"), "=")
		if name == "--lora-modules" {
			return "参数 --lora-modules 由系统设置，不能自定义"
		}
	}
	return ""
}

// LoraInUseError refuses a change that would leave a model asking for an
// adapter the deployment no longer serves.
type LoraInUseError struct{ Lora, Model string }

func (e *LoraInUseError) Error() string {
	return fmt.Sprintf("adapter %s is an upstream of model %s", e.Lora, e.Model)
}

// servedAs is the name under which d serves what old served as name: a
// renamed base model or adapter is recognised by what it loads. ok is false
// when d no longer serves it.
func servedAs(old, d *Deployment, name string) (string, bool) {
	if name == old.ServedModelName {
		return d.ServedModelName, true
	}
	i := slices.IndexFunc(old.Loras, func(l Lora) bool { return l.Name == name })
	if i < 0 || slices.Contains(d.Names(), name) {
		return name, true // not ours to change, or unchanged
	}
	for _, l := range d.Loras {
		if l.Path == old.Loras[i].Path && !slices.Contains(old.Names(), l.Name) {
			return l.Name, true
		}
	}
	return "", false
}

func upstreamModelName(ctx context.Context, tx pgx.Tx, upstreamID string) (name string, err error) {
	err = tx.QueryRow(ctx, `SELECT m.name FROM models m JOIN model_upstreams u ON u.model_id = m.id WHERE u.id = $1`, upstreamID).Scan(&name)
	return name, err
}
