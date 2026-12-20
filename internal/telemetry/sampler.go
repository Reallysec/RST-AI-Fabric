// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package telemetry

import (
	"encoding/binary"
	"fmt"
	"strconv"
	"strings"
)

// Sampler decides whether a new span is recorded and exported.
type Sampler interface {
	ShouldSample(parent SpanContext, trace TraceID) bool
	Description() string
}

type alwaysOn struct{}
type alwaysOff struct{}

func (alwaysOn) ShouldSample(SpanContext, TraceID) bool  { return true }
func (alwaysOn) Description() string                     { return "AlwaysOnSampler" }
func (alwaysOff) ShouldSample(SpanContext, TraceID) bool { return false }
func (alwaysOff) Description() string                    { return "AlwaysOffSampler" }

// AlwaysOn samples everything; AlwaysOff nothing.
func AlwaysOn() Sampler  { return alwaysOn{} }
func AlwaysOff() Sampler { return alwaysOff{} }

type ratio struct {
	fraction float64
	bound    uint64
}

// TraceIDRatio samples a deterministic fraction of trace ids, compatible
// with the OTel SDKs (lower 63 bits of the low 8 bytes against the bound),
// so every service in a trace makes the same decision.
func TraceIDRatio(fraction float64) Sampler {
	switch {
	case fraction >= 1:
		return alwaysOn{}
	case fraction <= 0:
		return alwaysOff{}
	}
	return ratio{fraction: fraction, bound: uint64(fraction * (1 << 63))}
}

func (r ratio) ShouldSample(_ SpanContext, t TraceID) bool {
	return binary.BigEndian.Uint64(t[8:16])>>1 < r.bound
}
func (r ratio) Description() string { return fmt.Sprintf("TraceIdRatioBased{%g}", r.fraction) }

type parentBased struct{ root Sampler }

// ParentBased follows a valid parent's sampled flag and uses root otherwise.
func ParentBased(root Sampler) Sampler { return parentBased{root: root} }

func (p parentBased) ShouldSample(parent SpanContext, t TraceID) bool {
	if parent.IsValid() {
		return parent.IsSampled()
	}
	return p.root.ShouldSample(parent, t)
}
func (p parentBased) Description() string { return "ParentBased{root:" + p.root.Description() + "}" }

// SamplerFromEnv builds the sampler named by OTEL_TRACES_SAMPLER and
// OTEL_TRACES_SAMPLER_ARG. The default is parentbased_always_on. Unknown
// names and bad ratios fall back to the default with a warning.
func SamplerFromEnv(name, arg string) (Sampler, string) {
	name = strings.ToLower(strings.TrimSpace(name))
	frac := 1.0
	var warn string
	if strings.HasSuffix(name, "traceidratio") {
		if a := strings.TrimSpace(arg); a != "" {
			f, err := strconv.ParseFloat(a, 64)
			if err != nil || f < 0 || f > 1 {
				warn = fmt.Sprintf("OTEL_TRACES_SAMPLER_ARG %q is not a ratio in [0,1]; using 1.0", arg)
			} else {
				frac = f
			}
		}
	}
	switch name {
	case "", "parentbased_always_on":
		return ParentBased(AlwaysOn()), warn
	case "always_on":
		return AlwaysOn(), warn
	case "always_off":
		return AlwaysOff(), warn
	case "traceidratio":
		return TraceIDRatio(frac), warn
	case "parentbased_always_off":
		return ParentBased(AlwaysOff()), warn
	case "parentbased_traceidratio":
		return ParentBased(TraceIDRatio(frac)), warn
	}
	return ParentBased(AlwaysOn()), fmt.Sprintf("OTEL_TRACES_SAMPLER %q is not supported; using parentbased_always_on", name)
}
