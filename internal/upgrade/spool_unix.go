// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

//go:build unix

package upgrade

import "syscall"

// oNonblock opens spool files without blocking on a FIFO.
const oNonblock = syscall.O_NONBLOCK
