// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

// Package release signs and verifies RST AI Fabric release artifacts: the
// update manifest (latest.json), offline packages and agent binaries.
//
// Signature scheme (v1). Every signature is a detached Ed25519 signature,
// base64 (standard encoding) on one line, over
//
//	"rst-ai-fabric-release-v1\x00" + purpose + "\x00" + SHA-256(content)
//
// where purpose is "file" for packages and binaries (<file>.sig) and
// "manifest" for latest.json (latest.json.sig). Signing the digest instead of
// the bytes lets large packages be signed and verified as streams; the
// purpose keeps a file signature from being replayed as a manifest
// signature. Release keys are separate from license keys: the public halves
// are embedded from keys/*.pem (rotation: several keys may be embedded, a
// signature is valid if any of them verifies it).
package release

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"os"
)

// Signature purposes.
const (
	PurposeFile     = "file"
	PurposeManifest = "manifest"
	// PurposeAgent signs an agent release statement (AgentStatementDigest):
	// a file signature alone proves a binary is genuine, not which version
	// or platform it is, so an old signed binary could be offered as an
	// "update". Agents only stage binaries whose statement verifies.
	PurposeAgent = "agent"
	// PurposeCatalog signs the published model catalog (internal/modelcatalog).
	PurposeCatalog = "model-catalog"
)

// AgentStatementDigest is the digest signed for PurposeAgent: SHA-256 of
// "<version>|<os>|<arch>|<sha256 hex of the binary>".
func AgentStatementDigest(version, goos, goarch string, binarySHA256 []byte) []byte {
	d := sha256.Sum256(fmt.Appendf(nil, "%s|%s|%s|%x", version, goos, goarch, binarySHA256))
	return d[:]
}

// SignAgent signs the release statement of an agent binary.
func SignAgent(priv ed25519.PrivateKey, version, goos, goarch string, binarySHA256 []byte) []byte {
	return SignDigest(priv, PurposeAgent, AgentStatementDigest(version, goos, goarch, binarySHA256))
}

// VerifyAgent checks the release statement signature of an agent binary.
func (v *Verifier) VerifyAgent(version, goos, goarch string, binarySHA256, encodedSig []byte) error {
	return v.VerifyDigest(PurposeAgent, AgentStatementDigest(version, goos, goarch, binarySHA256), encodedSig)
}

const sigDomain = "rst-ai-fabric-release-v1"

var (
	// ErrNoKeys means the binary has no release public key embedded, so
	// nothing can be verified (and therefore nothing is trusted).
	ErrNoKeys = errors.New("no release public key embedded in this build")
	// ErrBadSignature means no trusted key verifies the signature.
	ErrBadSignature = errors.New("release signature is invalid")
)

// signedMessage is what the Ed25519 key actually signs.
func signedMessage(purpose string, digest []byte) []byte {
	m := make([]byte, 0, len(sigDomain)+len(purpose)+2+len(digest))
	m = append(m, sigDomain...)
	m = append(m, 0)
	m = append(m, purpose...)
	m = append(m, 0)
	return append(m, digest...)
}

// Digest returns the SHA-256 of r and the number of bytes read.
func Digest(r io.Reader) ([]byte, int64, error) {
	h := sha256.New()
	n, err := io.Copy(h, r)
	if err != nil {
		return nil, n, err
	}
	return h.Sum(nil), n, nil
}

// GenerateKey creates a release key pair, returning the public key as a PKIX
// "PUBLIC KEY" PEM and the private key as a PKCS#8 "PRIVATE KEY" PEM.
func GenerateKey() (pubPEM, privPEM []byte, err error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	pubDER, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return nil, nil, err
	}
	privDER, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return nil, nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER}),
		pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privDER}), nil
}

// PublicKeyPEM encodes an Ed25519 public key as a PKIX "PUBLIC KEY" PEM.
func PublicKeyPEM(pub ed25519.PublicKey) ([]byte, error) {
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), nil
}

// ParsePrivateKey reads a PKCS#8 Ed25519 private key PEM.
func ParsePrivateKey(pemBytes []byte) (ed25519.PrivateKey, error) {
	b, _ := pem.Decode(pemBytes)
	if b == nil || b.Type != "PRIVATE KEY" {
		return nil, errors.New("not a PKCS#8 PRIVATE KEY PEM")
	}
	k, err := x509.ParsePKCS8PrivateKey(b.Bytes)
	if err != nil {
		return nil, err
	}
	priv, ok := k.(ed25519.PrivateKey)
	if !ok {
		return nil, errors.New("private key is not Ed25519")
	}
	return priv, nil
}

// LoadPrivateKey reads a private key file written by `relsign keygen`.
func LoadPrivateKey(path string) (ed25519.PrivateKey, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParsePrivateKey(b)
}

// ParsePublicKey reads a PKIX Ed25519 public key PEM.
func ParsePublicKey(pemBytes []byte) (ed25519.PublicKey, error) {
	b, _ := pem.Decode(pemBytes)
	if b == nil || b.Type != "PUBLIC KEY" {
		return nil, errors.New("not a PUBLIC KEY PEM")
	}
	k, err := x509.ParsePKIXPublicKey(b.Bytes)
	if err != nil {
		return nil, err
	}
	pub, ok := k.(ed25519.PublicKey)
	if !ok {
		return nil, errors.New("public key is not Ed25519")
	}
	return pub, nil
}

// SignDigest signs a SHA-256 digest for purpose and returns the encoded
// signature (base64 plus a trailing newline, the .sig file format).
func SignDigest(priv ed25519.PrivateKey, purpose string, digest []byte) []byte {
	sig := ed25519.Sign(priv, signedMessage(purpose, digest))
	return []byte(base64.StdEncoding.EncodeToString(sig) + "\n")
}

// Sign hashes r and signs it for purpose.
func Sign(priv ed25519.PrivateKey, purpose string, r io.Reader) ([]byte, error) {
	d, _, err := Digest(r)
	if err != nil {
		return nil, err
	}
	return SignDigest(priv, purpose, d), nil
}

// ParseSignature decodes a .sig file (base64, surrounding whitespace ignored).
func ParseSignature(b []byte) ([]byte, error) {
	s := bytes.TrimSpace(b)
	if len(s) > 200 {
		return nil, errors.New("signature too long")
	}
	sig, err := base64.StdEncoding.DecodeString(string(s))
	if err != nil {
		return nil, fmt.Errorf("signature is not base64: %w", err)
	}
	if len(sig) != ed25519.SignatureSize {
		return nil, fmt.Errorf("signature has %d bytes, want %d", len(sig), ed25519.SignatureSize)
	}
	return sig, nil
}

// Verifier holds the trusted release public keys.
type Verifier struct {
	keys []ed25519.PublicKey
}

// NewVerifier parses public key PEMs (each may hold one key).
func NewVerifier(pems ...[]byte) (*Verifier, error) {
	v := &Verifier{}
	for i, p := range pems {
		k, err := ParsePublicKey(p)
		if err != nil {
			return nil, fmt.Errorf("release key %d: %w", i, err)
		}
		v.keys = append(v.keys, k)
	}
	return v, nil
}

// HasKeys reports whether any trusted key is configured.
func (v *Verifier) HasKeys() bool { return v != nil && len(v.keys) > 0 }

// VerifyDigest checks an encoded signature over a SHA-256 digest.
func (v *Verifier) VerifyDigest(purpose string, digest, encodedSig []byte) error {
	if !v.HasKeys() {
		return ErrNoKeys
	}
	sig, err := ParseSignature(encodedSig)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrBadSignature, err)
	}
	msg := signedMessage(purpose, digest)
	for _, k := range v.keys {
		if ed25519.Verify(k, msg, sig) {
			return nil
		}
	}
	return ErrBadSignature
}

// VerifyReader hashes r and checks the signature for purpose.
func (v *Verifier) VerifyReader(purpose string, r io.Reader, encodedSig []byte) error {
	if !v.HasKeys() {
		return ErrNoKeys
	}
	d, _, err := Digest(r)
	if err != nil {
		return err
	}
	return v.VerifyDigest(purpose, d, encodedSig)
}

// VerifyFile checks a detached file signature over the file at path.
func (v *Verifier) VerifyFile(path string, encodedSig []byte) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return v.VerifyReader(PurposeFile, f, encodedSig)
}

// VerifyManifest checks latest.json against latest.json.sig and parses it.
// Nothing in the manifest should be used unless this returns nil error.
func (v *Verifier) VerifyManifest(manifest, encodedSig []byte) (*Manifest, error) {
	d := sha256.Sum256(manifest)
	if err := v.VerifyDigest(PurposeManifest, d[:], encodedSig); err != nil {
		return nil, err
	}
	return ParseManifest(manifest)
}

// Verify checks a manifest against the release keys embedded in this build.
func Verify(manifest, encodedSig []byte) (*Manifest, error) {
	return DefaultVerifier().VerifyManifest(manifest, encodedSig)
}
