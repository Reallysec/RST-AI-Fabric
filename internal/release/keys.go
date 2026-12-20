// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package release

import (
	"embed"
	"io/fs"
	"strings"
	"sync"
)

// Embedded trust anchors: the Ed25519 release public key(s) printed by
// `relsign keygen`, one PEM per file in keys/*.pem. This is a different key
// from the license key in internal/license/keys. During a key rotation keep
// the old key until no supported build needs it (see keys/README.md).
//
//go:embed keys
var keyFS embed.FS

// EmbeddedKeys returns every embedded release public key PEM.
func EmbeddedKeys() [][]byte {
	var out [][]byte
	_ = fs.WalkDir(keyFS, "keys", func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(path, ".pem") {
			if b, rerr := keyFS.ReadFile(path); rerr == nil {
				out = append(out, b)
			}
		}
		return nil
	})
	return out
}

var (
	defaultOnce     sync.Once
	defaultVerifier *Verifier
)

// DefaultVerifier trusts the embedded release keys. A malformed embedded key
// is skipped (TestEmbeddedKeysParse keeps that from shipping).
func DefaultVerifier() *Verifier {
	defaultOnce.Do(func() {
		v := &Verifier{}
		for _, p := range EmbeddedKeys() {
			if k, err := ParsePublicKey(p); err == nil {
				v.keys = append(v.keys, k)
			}
		}
		defaultVerifier = v
	})
	return defaultVerifier
}
