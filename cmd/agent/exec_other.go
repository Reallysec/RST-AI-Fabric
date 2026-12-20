// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

//go:build !linux

package main

import "os"

// execFile is Linux-only; auto-update is disabled on other platforms.
func execFile(*os.File, []string) error { return errExecUnsupported }
