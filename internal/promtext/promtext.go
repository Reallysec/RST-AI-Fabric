// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

// Package promtext writes the Prometheus text exposition format (0.0.4)
// without the client library: families with HELP/TYPE, counters, gauges,
// histograms and summaries, plus Go runtime and process collectors. Parse
// reads the format back for tests and validation.
package promtext

import (
	"math"
	"sort"
	"strconv"
	"strings"
)

// ContentType is the Content-Type of the text exposition format.
const ContentType = "text/plain; version=0.0.4; charset=utf-8"

// Labels is an ordered list of name/value pairs: L("model", "m", "status", "2xx").
type Labels []string

// L builds Labels from alternating names and values.
func L(kv ...string) Labels { return Labels(kv) }

func (l Labels) String() string {
	if len(l) == 0 {
		return ""
	}
	var b strings.Builder
	for i := 0; i+1 < len(l); i += 2 {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(l[i])
		b.WriteString(`="`)
		b.WriteString(escapeLabel(l[i+1]))
		b.WriteByte('"')
	}
	return b.String()
}

var labelEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)
var helpEscaper = strings.NewReplacer(`\`, `\\`, "\n", `\n`)

func escapeLabel(s string) string { return labelEscaper.Replace(s) }

// FormatValue renders a sample value (+Inf, -Inf and NaN included).
func FormatValue(v float64) string {
	switch {
	case math.IsInf(v, 1):
		return "+Inf"
	case math.IsInf(v, -1):
		return "-Inf"
	case math.IsNaN(v):
		return "NaN"
	}
	return strconv.FormatFloat(v, 'g', -1, 64)
}

// Sample is one series of a counter or gauge family.
type Sample struct {
	Labels Labels
	Value  float64
}

// Writer accumulates families. Output within a family is sorted by labels so
// scrapes are stable.
type Writer struct {
	b strings.Builder
}

func (w *Writer) String() string { return w.b.String() }

func (w *Writer) header(name, typ, help string) {
	w.b.WriteString("# HELP ")
	w.b.WriteString(name)
	w.b.WriteByte(' ')
	w.b.WriteString(helpEscaper.Replace(help))
	w.b.WriteString("\n# TYPE ")
	w.b.WriteString(name)
	w.b.WriteByte(' ')
	w.b.WriteString(typ)
	w.b.WriteByte('\n')
}

func (w *Writer) line(name string, labels string, v float64) {
	w.b.WriteString(name)
	if labels != "" {
		w.b.WriteByte('{')
		w.b.WriteString(labels)
		w.b.WriteByte('}')
	}
	w.b.WriteByte(' ')
	w.b.WriteString(FormatValue(v))
	w.b.WriteByte('\n')
}

// Counter writes a counter family; name must end in _total. Families with no
// samples are omitted.
func (w *Writer) Counter(name, help string, samples []Sample) {
	w.simple(name, "counter", help, samples)
}

// Gauge writes a gauge family. Families with no samples are omitted.
func (w *Writer) Gauge(name, help string, samples []Sample) { w.simple(name, "gauge", help, samples) }

func (w *Writer) simple(name, typ, help string, samples []Sample) {
	if len(samples) == 0 {
		return
	}
	w.header(name, typ, help)
	vals := make(map[string]float64, len(samples))
	for _, s := range samples {
		vals[s.Labels.String()] += s.Value // identical label sets are merged, never duplicated
	}
	keys := make([]string, 0, len(vals))
	for k := range vals {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		w.line(name, k, vals[k])
	}
}

// HistogramSample is one labelled series of a histogram family.
type HistogramSample struct {
	Labels Labels
	H      *Histogram
}

// Histogram writes a histogram family (_bucket with cumulative le buckets
// ending in +Inf, _sum and _count). Families with no samples are omitted.
func (w *Writer) Histogram(name, help string, samples []HistogramSample) {
	if len(samples) == 0 {
		return
	}
	w.header(name, "histogram", help)
	sort.Slice(samples, func(i, j int) bool { return samples[i].Labels.String() < samples[j].Labels.String() })
	for _, s := range samples {
		base := s.Labels.String()
		sep := ""
		if base != "" {
			sep = ","
		}
		var cum uint64
		for i, ub := range s.H.bounds {
			cum += s.H.counts[i]
			w.line(name+"_bucket", base+sep+`le="`+FormatValue(ub)+`"`, float64(cum))
		}
		w.line(name+"_bucket", base+sep+`le="+Inf"`, float64(s.H.count))
		w.line(name+"_sum", base, s.H.sum)
		w.line(name+"_count", base, float64(s.H.count))
	}
}

// Summary writes a single-series summary family with the given quantiles.
func (w *Writer) Summary(name, help string, quantiles [][2]float64, sum float64, count uint64) {
	w.header(name, "summary", help)
	for _, q := range quantiles {
		w.line(name, `quantile="`+FormatValue(q[0])+`"`, q[1])
	}
	w.line(name+"_sum", "", sum)
	w.line(name+"_count", "", float64(count))
}

// Histogram counts observations into fixed upper bounds. It is not safe for
// concurrent use; callers guard it with their own lock.
type Histogram struct {
	bounds []float64 // ascending, without +Inf
	counts []uint64  // per bucket (not cumulative)
	sum    float64
	count  uint64
}

// NewHistogram returns a histogram over the ascending upper bounds.
func NewHistogram(bounds []float64) *Histogram {
	return &Histogram{bounds: bounds, counts: make([]uint64, len(bounds))}
}

// Observe records v. Values above the last bound only count toward +Inf.
func (h *Histogram) Observe(v float64) {
	if math.IsNaN(v) {
		return
	}
	h.sum += v
	h.count++
	if i := sort.SearchFloat64s(h.bounds, v); i < len(h.bounds) { // first bound >= v (le is inclusive)
		h.counts[i]++
	}
}

// Count is the number of observations.
func (h *Histogram) Count() uint64 { return h.count }

// Sum is the total of all observations.
func (h *Histogram) Sum() float64 { return h.sum }
