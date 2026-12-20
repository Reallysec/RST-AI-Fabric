// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package main

import (
	"syscall"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// disks reports each existing path's filesystem once (paths on the same
// device are listed under the first one).
func disks(paths []string) []store.Disk {
	seen := map[uint64]bool{}
	out := []store.Disk{}
	for _, p := range paths {
		if p == "" {
			continue
		}
		var st syscall.Stat_t
		var fs syscall.Statfs_t
		if syscall.Stat(p, &st) != nil || syscall.Statfs(p, &fs) != nil {
			continue
		}
		if seen[uint64(st.Dev)] {
			continue
		}
		seen[uint64(st.Dev)] = true
		out = append(out, store.Disk{Path: p, TotalBytes: fs.Blocks * uint64(fs.Bsize), FreeBytes: fs.Bavail * uint64(fs.Bsize)})
	}
	return out
}
