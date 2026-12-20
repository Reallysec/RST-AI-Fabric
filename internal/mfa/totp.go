// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

// Package mfa implements RFC 6238 TOTP (SHA-1, 6 digits, 30 s), compatible
// with Google Authenticator, Microsoft Authenticator, 1Password and similar.
package mfa

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	period = 30
	digits = 6
)

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewSecret returns a random 160-bit base32 secret.
func NewSecret() string {
	b := make([]byte, 20)
	_, _ = rand.Read(b)
	return b32.EncodeToString(b)
}

// URL is the otpauth:// URI that authenticator apps scan as a QR code.
func URL(issuer, account, secret string) string {
	label := url.PathEscape(issuer + ":" + account)
	q := url.Values{"secret": {secret}, "issuer": {issuer}, "algorithm": {"SHA1"}, "digits": {"6"}, "period": {"30"}}
	return "otpauth://totp/" + label + "?" + q.Encode()
}

func code(secret string, step int64) (string, error) {
	key, err := b32.DecodeString(strings.ToUpper(strings.TrimSpace(secret)))
	if err != nil {
		return "", err
	}
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(step))
	mac := hmac.New(sha1.New, key)
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	v := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	return fmt.Sprintf("%0*d", digits, v%1000000), nil
}

// Code returns the current code (used in tests).
func Code(secret string, t time.Time) (string, error) { return code(secret, t.Unix()/period) }

// Verifier checks codes with ±1 step of clock skew and rejects reuse of a
// step that already succeeded for the same user (replay protection).
type Verifier struct {
	mu   sync.Mutex
	last map[string]int64 // user id -> last accepted step
}

func NewVerifier() *Verifier { return &Verifier{last: map[string]int64{}} }

func (v *Verifier) Verify(userID, secret, input string, now time.Time) bool {
	input = strings.ReplaceAll(strings.TrimSpace(input), " ", "")
	if len(input) != digits || secret == "" {
		return false
	}
	cur := now.Unix() / period
	for _, step := range []int64{cur, cur - 1, cur + 1} {
		c, err := code(secret, step)
		if err != nil {
			return false
		}
		if subtle.ConstantTimeCompare([]byte(c), []byte(input)) == 1 {
			v.mu.Lock()
			defer v.mu.Unlock()
			if step <= v.last[userID] {
				return false
			}
			v.last[userID] = step
			return true
		}
	}
	return false
}
