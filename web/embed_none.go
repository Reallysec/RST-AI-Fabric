// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

//go:build !embedweb

package web

import "io/fs"

// FS returns nil in development builds; run the Vite dev server instead.
func FS() fs.FS { return nil }
