// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

//go:build linux

package promtext

import (
	"os"
)

// WriteProcess writes the standard process_* families from /proc/self.
// Families whose source cannot be read are skipped.
func WriteProcess(w *Writer) {
	one := func(v float64) []Sample { return []Sample{{Value: v}} }
	if b, err := os.ReadFile("/proc/self/stat"); err == nil {
		if st, err := ParseProcStat(string(b)); err == nil {
			w.Counter("process_cpu_seconds_total", "Total user and system CPU time spent in seconds.", one(st.CPUSeconds))
			w.Gauge("process_resident_memory_bytes", "Resident memory size in bytes.", one(st.ResidentPages*float64(os.Getpagesize())))
			w.Gauge("process_virtual_memory_bytes", "Virtual memory size in bytes.", one(st.VirtualBytes))
			if sb, err := os.ReadFile("/proc/stat"); err == nil {
				if boot, err := ParseBootTime(string(sb)); err == nil {
					w.Gauge("process_start_time_seconds", "Start time of the process since unix epoch in seconds.", one(float64(boot)+float64(st.StartTicks)/userHZ))
				}
			}
		}
	}
	if ents, err := os.ReadDir("/proc/self/fd"); err == nil {
		w.Gauge("process_open_fds", "Number of open file descriptors.", one(float64(len(ents))))
	}
	if b, err := os.ReadFile("/proc/self/limits"); err == nil {
		if n := ParseMaxFDs(string(b)); n > 0 {
			w.Gauge("process_max_fds", "Maximum number of open file descriptors.", one(n))
		}
	}
}
