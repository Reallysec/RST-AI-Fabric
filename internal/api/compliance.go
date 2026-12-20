// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"net/http"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// ---------- auditor role ----------

// assignable tells whether an account or token may be given this (valid) role,
// and answers the request when not. Accounts that already are auditors keep
// their role, with its limits, when the license ends.
func (s *Server) assignable(w http.ResponseWriter, role string) bool {
	if role != "auditor" || s.AuditorRole != nil && s.AuditorRole() {
		return true
	}
	writeError(w, http.StatusForbidden, "license_required", "这是企业版功能，需要有效的 License")
	return false
}

// auditReader guards the audit log: admins and auditors.
func (s *Server) auditReader(h http.HandlerFunc) http.HandlerFunc {
	return s.user(func(w http.ResponseWriter, r *http.Request) {
		if role := currentUser(r).Role; role != "admin" && role != "auditor" {
			writeError(w, http.StatusForbidden, "forbidden", "需要管理员或审计员权限")
			return
		}
		h(w, r)
	})
}

// redactLog removes from a call log what u may not see. Auditors get the
// gateway's own error code instead of the text, which can quote a prompt or
// an internal address.
func redactLog(u *store.User, l *store.RequestLog) {
	if u.Role == "auditor" {
		code := l.RefusalCode() // needs l.Upstream
		if l.Error = nil; code != "" {
			l.Error = &code
		}
	}
	if hidesInfrastructure(u) {
		l.Upstream = ""
	}
}

// validDefaultRole lists the roles an identity source may give every new
// account. Auditor is not one of them: it opens the audit log, so it is
// granted to named people on the Users page.
func validDefaultRole(r string) bool { return validRole(r) && r != "auditor" }
