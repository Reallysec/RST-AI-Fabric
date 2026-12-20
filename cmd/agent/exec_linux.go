// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

//go:build linux

package main

import (
	"os"
	"strconv"
	"syscall"
)

// execFile replaces the process with the verified binary open as f. Going
// through /proc/self/fd executes exactly the bytes that were verified, even
// if the path is swapped after the check.
func execFile(f *os.File, env []string) error {
	path := "/proc/self/fd/" + strconv.Itoa(int(f.Fd()))
	if _, err := os.Stat(path); err != nil {
		path = f.Name() // no /proc: fall back to the (just verified) path
	}
	return syscall.Exec(path, os.Args, env)
}
