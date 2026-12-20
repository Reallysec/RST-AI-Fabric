// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import "unicode/utf8"

// charsExceeds reports whether s contains more than max Unicode characters.
// Limits shown to users are in characters (错误文案写「字符」). len(s) counts
// bytes, so a Chinese name is rejected long before it reaches that number.
func charsExceeds(s string, max int) bool {
	return utf8.RuneCountInString(s) > max
}
