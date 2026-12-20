// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package promtext

import (
	"fmt"
	"strconv"
	"strings"
)

// userHZ is USER_HZ, the unit of /proc CPU times; 100 on every mainstream
// Linux build (procfs and client_golang assume the same).
const userHZ = 100

// ProcStat holds the /proc/self/stat fields the process collector uses.
type ProcStat struct {
	CPUSeconds    float64
	StartTicks    uint64 // since boot, in USER_HZ
	VirtualBytes  float64
	ResidentPages float64
}

// ParseProcStat parses /proc/<pid>/stat. The command name may contain
// spaces and parentheses, so fields are counted after the last ')'.
func ParseProcStat(s string) (ProcStat, error) {
	var st ProcStat
	i := strings.LastIndexByte(s, ')')
	if i < 0 {
		return st, fmt.Errorf("malformed stat")
	}
	f := strings.Fields(s[i+1:])
	// f[0] is field 3 (state); field N is f[N-3].
	if len(f) < 22 {
		return st, fmt.Errorf("short stat")
	}
	num := func(n int) (uint64, error) { return strconv.ParseUint(f[n-3], 10, 64) }
	utime, err1 := num(14)
	stime, err2 := num(15)
	start, err3 := num(22)
	vsize, err4 := num(23)
	rss, err5 := num(24)
	for _, err := range []error{err1, err2, err3, err4, err5} {
		if err != nil {
			return st, err
		}
	}
	st.CPUSeconds = float64(utime+stime) / userHZ
	st.StartTicks = start
	st.VirtualBytes = float64(vsize)
	st.ResidentPages = float64(rss)
	return st, nil
}

// ParseBootTime returns btime (seconds since the epoch) from /proc/stat.
func ParseBootTime(s string) (uint64, error) {
	for _, line := range strings.Split(s, "\n") {
		if v, ok := strings.CutPrefix(line, "btime "); ok {
			return strconv.ParseUint(strings.TrimSpace(v), 10, 64)
		}
	}
	return 0, fmt.Errorf("btime not found")
}

// ParseMaxFDs returns the soft "Max open files" limit from /proc/self/limits
// (0 when unlimited or absent).
func ParseMaxFDs(s string) float64 {
	for _, line := range strings.Split(s, "\n") {
		if rest, ok := strings.CutPrefix(line, "Max open files"); ok {
			f := strings.Fields(rest)
			if len(f) > 0 {
				if n, err := strconv.ParseFloat(f[0], 64); err == nil {
					return n
				}
			}
		}
	}
	return 0
}
