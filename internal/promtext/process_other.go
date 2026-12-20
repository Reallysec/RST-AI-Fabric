// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

//go:build !linux

package promtext

import "time"

var processStart = time.Now()

// WriteProcess writes the process start time; the other process_* families
// come from /proc and are only available on Linux.
func WriteProcess(w *Writer) {
	w.Gauge("process_start_time_seconds", "Start time of the process since unix epoch in seconds.",
		[]Sample{{Value: float64(processStart.UnixNano()) / 1e9}})
}
