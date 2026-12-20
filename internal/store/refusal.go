// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package store

import "regexp"

// rejectCode matches the "code: message" text of requests the gateway refused.
var rejectCode = regexp.MustCompile(`^([a-z][a-z0-9_]{2,63}): `)

// RefusalCode returns the code of a request the gateway refused, "" for any
// other outcome: once an upstream was reached the error can be its own text,
// which may quote the prompt or an internal address.
func (l RequestLog) RefusalCode() string {
	if l.Upstream == "" && l.Error != nil {
		if m := rejectCode.FindStringSubmatch(*l.Error); m != nil {
			return m[1]
		}
	}
	return ""
}
