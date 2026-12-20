// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"errors"
	"net/http"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// What the enterprise packages (ee/) need to add console routes of their own.

// User, Admin wrap a handler with the same checks as the routes in Register.
func (s *Server) User(h http.HandlerFunc) http.HandlerFunc  { return s.user(h) }
func (s *Server) Admin(h http.HandlerFunc) http.HandlerFunc { return s.admin(h) }

// Audit records a control-plane event and returns its id (0 when that failed).
func (s *Server) Audit(r *http.Request, action, targetType, targetID string, detail any) int64 {
	return s.audit(r, action, targetType, targetID, detail)
}

// Decode reads a JSON body of at most 1 MiB; when it returns false it has
// already answered.
func Decode(w http.ResponseWriter, r *http.Request, v any) bool { return decode(w, r, v) }

// DecodeLimit is Decode with another body limit.
func DecodeLimit(w http.ResponseWriter, r *http.Request, v any, limit int64) bool {
	return decodeLimit(w, r, v, limit)
}

func WriteJSON(w http.ResponseWriter, status int, v any) { writeJSON(w, status, v) }

// WriteError answers with an error; msg is translated to the caller's language.
func WriteError(w http.ResponseWriter, status int, code, msg string) {
	writeError(w, status, code, msg)
}

// StoreError answers with what an error of the store means to the caller.
func StoreError(w http.ResponseWriter, err error) { storeError(w, err) }

// CurrentUser is the signed-in user inside User and Admin.
func CurrentUser(r *http.Request) *store.User { return currentUser(r) }

// PageParams reads ?page= and ?page_size=.
func PageParams(r *http.Request) (page, size int) { return pageParams(r) }

// SeesProject reports whether the user may read a project; when it returns
// false it has already answered.
func (s *Server) SeesProject(w http.ResponseWriter, r *http.Request, projectID string) bool {
	sc, ok := s.scopeOr500(w, r)
	if ok && !sc.sees(projectID) {
		writeError(w, http.StatusNotFound, "not_found", "记录不存在")
		return false
	}
	return ok
}

func InternalError(w http.ResponseWriter, err error) { internalError(w, err) }

// Localize returns msg in the response's language.
func Localize(w http.ResponseWriter, msg string) string { return localize(w, msg) }

// MaskedSecret stands for a stored secret in what the console reads; sent back
// it means "unchanged", which KeepSecretFor allows for the same endpoint only.
const MaskedSecret = maskedSecret

func KeepSecretFor(stored, oldEndpoint, newEndpoint string) bool {
	return keepSecretFor(stored, oldEndpoint, newEndpoint)
}

func NewID(prefix string) string { return newID(prefix) }

// ---------- identity sources ----------

// Directory signs in accounts whose password a directory keeps, with the
// login form of local accounts.
type Directory interface {
	Enabled() bool
	// SignIn returns the account for a correct password, created on the first
	// login. It fails with ErrWrongPassword or an error from Refuse.
	SignIn(r *http.Request, username, password string) (*store.User, error)
	// Confirm checks the password of a signed-in account again.
	Confirm(u *store.User, password string) error
}

var ErrWrongPassword = errors.New("wrong password")

// Refuse is an error that is answered as it is; msg is translated.
func Refuse(status int, code, msg string) error { return &apiErr{status, code, msg} }

// ValidDefaultRole tells whether an identity source may give new accounts this role.
func ValidDefaultRole(role string) bool { return validDefaultRole(role) }

// SSORedirectURI is the OIDC callback URL, with the console's public address.
func (s *Server) SSORedirectURI(r *http.Request) string { return s.ssoRedirectURI(r) }

// LoginFail sends the browser back to the login page with a reason.
func LoginFail(w http.ResponseWriter, r *http.Request, msg string) { ssoFail(w, r, msg) }

// FinishLogin signs u in after a redirect from an identity source, or asks for
// the second factor.
func (s *Server) FinishLogin(w http.ResponseWriter, r *http.Request, u *store.User, via string) {
	s.finishRedirectLogin(w, r, u, via)
}
