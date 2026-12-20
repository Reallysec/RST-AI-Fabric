// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

//go:build !linux

package upgrade

// freeBytes is unknown off Linux (the updater only runs on Linux hosts).
func freeBytes(string) (uint64, bool) { return 0, false }
