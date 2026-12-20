// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package promtext

import (
	"math"
	"runtime"
	"strings"
	"testing"
)

func TestHistogramBuckets(t *testing.T) {
	h := NewHistogram([]float64{0.1, 1, 10})
	for _, v := range []float64{0.05, 0.1, 0.5, 1, 5, 50, math.NaN()} {
		h.Observe(v)
	}
	if h.Count() != 6 || math.Abs(h.Sum()-56.65) > 1e-9 {
		t.Fatalf("count=%d sum=%v", h.Count(), h.Sum())
	}
	var w Writer
	w.Histogram("x_seconds", "x.", []HistogramSample{{Labels: L("model", "m"), H: h}})
	want := `# HELP x_seconds x.
# TYPE x_seconds histogram
x_seconds_bucket{model="m",le="0.1"} 2
x_seconds_bucket{model="m",le="1"} 4
x_seconds_bucket{model="m",le="10"} 5
x_seconds_bucket{model="m",le="+Inf"} 6
x_seconds_sum{model="m"} 56.65
x_seconds_count{model="m"} 6
`
	if w.String() != want {
		t.Fatalf("got\n%s\nwant\n%s", w.String(), want)
	}
	if _, err := Parse(w.String()); err != nil {
		t.Fatal(err)
	}
}

func TestWriterEscapesAndMerges(t *testing.T) {
	var w Writer
	w.Counter("a_total", "Help with \\ and\nnewline.", []Sample{
		{Labels: L("v", "q\"uo\\te\nx"), Value: 1},
		{Labels: L("v", "q\"uo\\te\nx"), Value: 2},
		{Labels: L("v", "b"), Value: math.Inf(1)},
	})
	w.Gauge("empty", "never written", nil)
	out := w.String()
	if strings.Contains(out, "empty") {
		t.Fatal("empty family written")
	}
	fams, err := Parse(out)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	f := fams["a_total"]
	if f.Help != `Help with \\ and\nnewline.` || len(f.Samples) != 2 {
		t.Fatalf("%+v", f)
	}
	for _, s := range f.Samples {
		if s.Labels["v"] == "q\"uo\\te\nx" && s.Value != 3 {
			t.Fatalf("merge: %v", s.Value)
		}
	}
}

func TestParseRejects(t *testing.T) {
	bad := map[string]string{
		"no type":          "# HELP a_total x\na_total 1\n",
		"no help":          "# TYPE a_total counter\na_total 1\n",
		"counter suffix":   "# HELP a x\n# TYPE a counter\na 1\n",
		"no newline":       "# HELP a x\n# TYPE a gauge\na 1",
		"dup series":       "# HELP a x\n# TYPE a gauge\na{x=\"1\"} 1\na{x=\"1\"} 2\n",
		"non contiguous":   "# HELP a x\n# TYPE a gauge\na 1\n# HELP b x\n# TYPE b gauge\nb 1\n# HELP a x\n",
		"foreign sample":   "# HELP a x\n# TYPE a gauge\nb 1\n",
		"bad value":        "# HELP a x\n# TYPE a gauge\na one\n",
		"bad escape":       "# HELP a x\n# TYPE a gauge\na{x=\"\\t\"} 1\n",
		"no inf":           "# HELP h x\n# TYPE h histogram\nh_bucket{le=\"1\"} 1\nh_sum 1\nh_count 1\n",
		"not cumulative":   "# HELP h x\n# TYPE h histogram\nh_bucket{le=\"1\"} 2\nh_bucket{le=\"2\"} 1\nh_bucket{le=\"+Inf\"} 2\nh_sum 1\nh_count 2\n",
		"inf != count":     "# HELP h x\n# TYPE h histogram\nh_bucket{le=\"+Inf\"} 2\nh_sum 1\nh_count 3\n",
		"le not ascending": "# HELP h x\n# TYPE h histogram\nh_bucket{le=\"2\"} 1\nh_bucket{le=\"1\"} 1\nh_bucket{le=\"+Inf\"} 1\nh_sum 1\nh_count 1\n",
	}
	for name, text := range bad {
		if _, err := Parse(text); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestRuntimeAndProcessMetrics(t *testing.T) {
	var w Writer
	WriteGoRuntime(&w)
	WriteProcess(&w)
	fams, err := Parse(w.String())
	if err != nil {
		t.Fatalf("%v\n%s", err, w.String())
	}
	want := []string{"go_info", "go_goroutines", "go_threads", "go_gc_duration_seconds", "go_memstats_heap_alloc_bytes",
		"go_memstats_sys_bytes", "go_memstats_alloc_bytes_total", "process_start_time_seconds"}
	if runtime.GOOS == "linux" {
		want = append(want, "process_cpu_seconds_total", "process_resident_memory_bytes", "process_open_fds", "process_max_fds")
	}
	for _, n := range want {
		if fams[n] == nil {
			t.Errorf("missing %s", n)
		}
	}
	if g := fams["go_goroutines"]; g == nil || g.Samples[0].Value < 1 {
		t.Fatal("go_goroutines should be >= 1")
	}
	if h := fams["go_memstats_heap_alloc_bytes"]; h.Samples[0].Value <= 0 {
		t.Fatal("heap alloc should be positive")
	}
}

func TestProcParsers(t *testing.T) {
	stat := "4242 (rst (ai) fabric) S 1 4242 4242 0 -1 4194560 1000 0 0 0 250 150 0 0 20 0 12 0 360000 104857600 2560 18446744073709551615 0 0 0"
	st, err := ParseProcStat(stat)
	if err != nil {
		t.Fatal(err)
	}
	if st.CPUSeconds != 4 || st.StartTicks != 360000 || st.VirtualBytes != 104857600 || st.ResidentPages != 2560 {
		t.Fatalf("%+v", st)
	}
	if b, err := ParseBootTime("cpu  1 2 3\nbtime 1700000000\nprocesses 10\n"); err != nil || b != 1700000000 {
		t.Fatalf("btime %v %v", b, err)
	}
	limits := "Limit                     Soft Limit           Hard Limit           Units\nMax open files            1048576              1048576              files\n"
	if n := ParseMaxFDs(limits); n != 1048576 {
		t.Fatalf("max fds %v", n)
	}
	if _, err := ParseProcStat("garbage"); err == nil {
		t.Fatal("garbage accepted")
	}
}
