// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

//go:build !unix

package upgrade

// oNonblock is 0 off Unix: no FIFOs to guard against (the updater runs on Linux).
const oNonblock = 0
