// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package promtext

import (
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"time"
)

// runtimeSamples are read with runtime/metrics, which does not stop the world.
var runtimeSamples = []string{
	"/sched/goroutines:goroutines",
	"/memory/classes/heap/objects:bytes",
	"/memory/classes/heap/unused:bytes",
	"/memory/classes/total:bytes",
	"/gc/heap/allocs:bytes",
	"/gc/heap/allocs:objects",
	"/gc/heap/goal:bytes",
	"/gc/cycles/total:gc-cycles",
	"/sched/gomaxprocs:threads",
}

// WriteGoRuntime writes the standard go_* families (names follow
// client_golang so existing dashboards work).
func WriteGoRuntime(w *Writer) {
	s := make([]metrics.Sample, len(runtimeSamples))
	for i, n := range runtimeSamples {
		s[i].Name = n
	}
	metrics.Read(s)
	v := map[string]float64{}
	for _, x := range s {
		switch x.Value.Kind() {
		case metrics.KindUint64:
			v[x.Name] = float64(x.Value.Uint64())
		case metrics.KindFloat64:
			v[x.Name] = x.Value.Float64()
		}
	}
	one := func(val float64) []Sample { return []Sample{{Value: val}} }
	w.Gauge("go_info", "Information about the Go environment.", []Sample{{Labels: L("version", runtime.Version()), Value: 1}})
	w.Gauge("go_goroutines", "Number of goroutines that currently exist.", one(v["/sched/goroutines:goroutines"]))
	threads, _ := runtime.ThreadCreateProfile(nil)
	w.Gauge("go_threads", "Number of OS threads created.", one(float64(threads)))
	w.Gauge("go_sched_gomaxprocs_threads", "The current runtime.GOMAXPROCS setting.", one(v["/sched/gomaxprocs:threads"]))

	var gc debug.GCStats
	gc.PauseQuantiles = make([]time.Duration, 5)
	debug.ReadGCStats(&gc)
	qs := [][2]float64{}
	for i, q := range []float64{0, 0.25, 0.5, 0.75, 1} {
		qs = append(qs, [2]float64{q, gc.PauseQuantiles[i].Seconds()})
	}
	w.Summary("go_gc_duration_seconds", "A summary of the wall-time pause (stop-the-world) duration in garbage collection cycles.", qs, gc.PauseTotal.Seconds(), uint64(gc.NumGC))
	w.Counter("go_gc_cycles_total", "Count of completed GC cycles.", one(v["/gc/cycles/total:gc-cycles"]))

	heap := v["/memory/classes/heap/objects:bytes"]
	w.Gauge("go_memstats_heap_alloc_bytes", "Number of heap bytes allocated and currently in use.", one(heap))
	w.Gauge("go_memstats_heap_inuse_bytes", "Number of heap bytes in in-use spans.", one(heap+v["/memory/classes/heap/unused:bytes"]))
	w.Gauge("go_memstats_sys_bytes", "Number of bytes obtained from the OS.", one(v["/memory/classes/total:bytes"]))
	w.Gauge("go_memstats_next_gc_bytes", "Heap size target of the next GC cycle.", one(v["/gc/heap/goal:bytes"]))
	w.Counter("go_memstats_alloc_bytes_total", "Total number of bytes allocated on the heap, even if freed.", one(v["/gc/heap/allocs:bytes"]))
	w.Counter("go_memstats_mallocs_total", "Total number of heap objects allocated, even if freed.", one(v["/gc/heap/allocs:objects"]))
}
