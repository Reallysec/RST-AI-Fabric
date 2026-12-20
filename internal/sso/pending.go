// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package sso

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/keyvault"
)

// PendingTTL is how long a user has to sign in at the identity provider.
const PendingTTL = 10 * time.Minute

// Pending is a login started in a browser and not finished yet.
type Pending struct {
	State    string    `json:"-"` // sent to the identity provider
	Verifier string    `json:"v"` // PKCE
	Nonce    string    `json:"n,omitempty"`
	Redirect string    `json:"r"`
	Expires  time.Time `json:"e"`
}

// PendingLogins keeps unfinished logins in the browser that started them, as
// an encrypted cookie. The server holds nothing, so starting logins (which
// needs no account) cannot use up a limit and keep everybody else out.
type PendingLogins struct{ box *keyvault.Box }

func NewPendingLogins() *PendingLogins {
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	box, err := keyvault.New(key)
	if err != nil {
		panic(err) // the key has the right length
	}
	return &PendingLogins{box: box}
}

// Start begins a login that returns to redirect and gives the cookie value to
// bind it to the browser.
func (l *PendingLogins) Start(redirect string) (p Pending, cookie string) {
	p = Pending{State: random(), Verifier: random() + random(), Nonce: random(), Redirect: redirect, Expires: time.Now().Add(PendingTTL)}
	raw, _ := json.Marshal(p)
	return p, p.State + "." + l.box.Seal(string(raw), p.State)
}

// ErrNoLogin: the callback does not belong to a login this browser started.
var ErrNoLogin = errors.New("no such login in this browser")

// Finish returns the login that cookie and the state of the callback belong to.
func (l *PendingLogins) Finish(cookie, state string) (Pending, error) {
	want, sealed, _ := strings.Cut(cookie, ".")
	if state == "" || subtle.ConstantTimeCompare([]byte(want), []byte(state)) != 1 {
		return Pending{}, ErrNoLogin
	}
	p := Pending{State: state}
	raw, err := l.box.Open(sealed, state)
	if err != nil || json.Unmarshal([]byte(raw), &p) != nil || time.Now().After(p.Expires) {
		return Pending{}, ErrNoLogin
	}
	return p, nil
}
