// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

// Package modelcatalog holds the models that the console offers for a
// deployment, with the figures it needs to size them for a node's GPUs.
//
// The list in catalog.json is built in. A newer one is published next to the
// update manifest as models.json, signed with the release key, so that new
// models do not need a new gateway version. Figures come from each
// repository's config.json and file listing on huggingface.co.
package modelcatalog

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/reallysec/rst-ai-fabric/internal/release"
)

// FileName is the published catalog, next to latest.json.
const FileName = "models.json"

const (
	maxSize    = 1 << 20
	maxModels  = 1000
	maxEngines = 100
)

type Model struct {
	ID              string  `json:"id"` // HuggingFace repository, or a /models/... path on the node
	ServedModelName string  `json:"served_model_name"`
	Kind            string  `json:"kind"`  // chat | embed | rerank
	Dtype           string  `json:"dtype"` // quantization of the checkpoint, shown next to the name
	ParamsB         float64 `json:"params_b"`
	WeightGB        float64 `json:"weight_gb"` // size of the weight files, 10^9 bytes
	NativeContext   int     `json:"native_context"`
	// Attention layers holding a KV cache; 0 = no KV cache (pooling models).
	KVLayers  int      `json:"kv_layers"`
	KVHeads   int      `json:"kv_heads"`
	HeadDim   int      `json:"head_dim"`
	TP        []int    `json:"tp"`                   // allowed tensor parallel sizes, ascending
	ExtraArgs []string `json:"extra_args,omitempty"` // vLLM only
}

// EngineImage is an engine version the console offers for a deployment's
// image, newest first for each engine and vendor.
type EngineImage struct {
	Engine string `json:"engine"`           // vllm | sglang | trtllm
	Vendor string `json:"vendor,omitempty"` // GPU vendor: "" is NVIDIA, "amd"
	Image  string `json:"image"`
}

type Catalog struct {
	Revision int           `json:"revision"` // yyyymmdd; a higher one replaces a lower one
	Models   []Model       `json:"models"`
	Engines  []EngineImage `json:"engines,omitempty"`
}

//go:embed catalog.json
var builtin []byte

// Builtin returns the catalog this gateway was released with.
func Builtin() *Catalog {
	c, err := Parse(builtin)
	if err != nil {
		panic(err) // checked by the tests
	}
	return c
}

var (
	reID     = regexp.MustCompile(`^[A-Za-z0-9_./@:][A-Za-z0-9_./@:-]{0,299}$`)
	reServed = regexp.MustCompile(`^[A-Za-z0-9_.][A-Za-z0-9_.:/-]{0,199}$`)
	reWord   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,19}$`)
	reImage  = regexp.MustCompile(`^[a-z0-9][a-z0-9._/:-]{0,199}(:[A-Za-z0-9_][A-Za-z0-9._-]{0,127})?$`)
)

// problem names the field of m that is missing or out of range, or "".
// Kinds and dtypes are not limited to the known ones: a newer catalog may
// have more.
func (m Model) problem() string {
	switch {
	case !reID.MatchString(m.ID):
		return "id"
	case !reServed.MatchString(m.ServedModelName):
		return "served_model_name"
	case !reWord.MatchString(m.Kind):
		return "kind"
	case !reWord.MatchString(m.Dtype):
		return "dtype"
	case m.ParamsB < 0:
		return "params_b"
	case m.WeightGB <= 0 || m.WeightGB > 1e5:
		return "weight_gb"
	case m.NativeContext <= 0 || m.NativeContext > 1<<30:
		return "native_context"
	case m.KVLayers < 0 || m.KVLayers > 1000:
		return "kv_layers"
	case m.KVLayers > 0 && m.KVHeads <= 0:
		return "kv_heads"
	case m.KVLayers > 0 && m.HeadDim <= 0:
		return "head_dim"
	case len(m.TP) == 0 || len(m.TP) > 16:
		return "tp"
	case len(m.ExtraArgs) > 50:
		return "extra_args"
	}
	for i, n := range m.TP {
		if n < 1 || i > 0 && n <= m.TP[i-1] {
			return "tp"
		}
	}
	return ""
}

// FieldError is a model entry that Parse rejects.
type FieldError struct {
	Index     int // 1-based
	ID, Field string
}

func (e *FieldError) Error() string {
	return fmt.Sprintf("model #%d %q: %s is missing or invalid", e.Index, e.ID, e.Field)
}

// Parse reads a catalog. Unknown fields are ignored, so that an older
// gateway can read a newer catalog.
func Parse(b []byte) (*Catalog, error) {
	var c Catalog
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, err
	}
	if len(c.Models) == 0 || len(c.Models) > maxModels {
		return nil, fmt.Errorf("a catalog has 1 to %d models, not %d", maxModels, len(c.Models))
	}
	seen := map[string]bool{}
	for i, m := range c.Models {
		if f := m.problem(); f != "" {
			return nil, &FieldError{i + 1, m.ID, f}
		}
		if seen[m.ID] {
			return nil, &FieldError{i + 1, m.ID, "id"}
		}
		seen[m.ID] = true
	}
	if len(c.Engines) > maxEngines {
		return nil, fmt.Errorf("a catalog has at most %d engine images, not %d", maxEngines, len(c.Engines))
	}
	for i, e := range c.Engines {
		if !reWord.MatchString(e.Engine) || e.Vendor != "" && !reWord.MatchString(e.Vendor) || !reImage.MatchString(e.Image) {
			return nil, fmt.Errorf("engine image #%d %q is invalid", i+1, e.Image)
		}
	}
	return &c, nil
}

// Merge returns base with the models of custom added; a custom model replaces
// the one with the same ID.
func Merge(base, custom []Model) []Model {
	at := map[string]int{}
	out := append([]Model{}, base...)
	for i, m := range out {
		at[m.ID] = i
	}
	for _, m := range custom {
		if i, ok := at[m.ID]; ok {
			out[i] = m
		} else {
			out = append(out, m)
		}
	}
	return out
}

// Fetch downloads the published catalog from the directory of manifestURL
// and verifies its signature.
func Fetch(ctx context.Context, hc *http.Client, v *release.Verifier, manifestURL, userAgent string) (*Catalog, error) {
	if !v.HasKeys() {
		return nil, release.ErrNoKeys
	}
	base, err := url.Parse(manifestURL)
	if err != nil || base.Host == "" || (base.Scheme != "https" && base.Scheme != "http") {
		return nil, errors.New("the update URL must be an http(s) URL")
	}
	u := base.ResolveReference(&url.URL{Path: FileName}).String()
	raw, err := release.Fetch(ctx, hc, u, userAgent, maxSize)
	if err != nil {
		return nil, err
	}
	sig, err := release.Fetch(ctx, hc, u+".sig", userAgent, release.MaxSignatureSize)
	if err != nil {
		return nil, err
	}
	if err := v.VerifyReader(release.PurposeCatalog, strings.NewReader(string(raw)), sig); err != nil {
		return nil, err
	}
	return Parse(raw)
}
