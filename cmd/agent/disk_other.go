// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

//go:build !linux

package main

import "github.com/reallysec/rst-ai-fabric/internal/store"

func disks([]string) []store.Disk { return nil }
