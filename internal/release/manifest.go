// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package release

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// ErrInvalidManifest wraps every manifest parse or validation error.
var ErrInvalidManifest = errors.New("invalid release manifest")

// Manifest schema and product name.
const (
	ManifestSchema = 1
	Product        = "rst-ai-fabric"
	// MaxManifestSize bounds latest.json; real manifests are a few KB.
	MaxManifestSize = 1 << 20
	// MaxSignatureSize bounds a .sig file.
	MaxSignatureSize = 1 << 10
)

// Artifact kinds.
const (
	KindServer = "server" // full offline package (.tar.gz: images + compose + installer + agent)
	KindAgent  = "agent"  // GPU node agent binary
	KindImage  = "image"  // one container image as a gzipped `docker save` tarball
)

// Manifest is latest.json: the newest release and where to get it. It is
// only trustworthy after VerifyManifest succeeded.
type Manifest struct {
	Schema      int       `json:"schema"`
	Product     string    `json:"product"`
	Version     string    `json:"version"`
	PublishedAt time.Time `json:"published_at"`
	NotesZh     string    `json:"notes_zh"`
	NotesEn     string    `json:"notes_en"`
	// ReleaseNotes are the notes of this and earlier versions, newest first.
	// Gateways up to 1.4.0 ignore them and show NotesZh / NotesEn.
	ReleaseNotes   []VersionNotes `json:"release_notes,omitempty"`
	MinUpgradeFrom string         `json:"min_upgrade_from,omitempty"`
	Packages       []Artifact     `json:"packages"`
}

// Artifact is one downloadable file of a release. URL may be relative to
// the manifest location (resolve with ResolveURL).
type Artifact struct {
	Kind   string `json:"kind"`
	OS     string `json:"os"`
	Arch   string `json:"arch"`
	URL    string `json:"url"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
	// Images only: repository name and tag the tarball loads as, and the
	// image identity (RootFSDigest of its layer diff IDs, portable across
	// Docker image stores, see image.go) so an upgrader can skip images that
	// are already loaded and check what it loaded.
	Name   string `json:"name,omitempty"`
	Tag    string `json:"tag,omitempty"`
	RootFS string `json:"rootfs,omitempty"`
}

var (
	sha256Hex = regexp.MustCompile(`^[0-9a-f]{64}$`)
	rootfsRE  = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	tokenRE   = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	imageName = regexp.MustCompile(`^[a-z0-9][a-z0-9._/-]{0,127}$`)
	imageTag  = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)
)

// ImageRef is "name:tag".
func (a Artifact) ImageRef() string { return a.Name + ":" + a.Tag }

func (a Artifact) validate() error {
	switch a.Kind {
	case KindServer, KindAgent, KindImage:
	default:
		return fmt.Errorf("unknown kind %q", a.Kind)
	}
	if !tokenRE.MatchString(a.OS) || !tokenRE.MatchString(a.Arch) {
		return fmt.Errorf("bad os/arch %q/%q", a.OS, a.Arch)
	}
	if a.Size <= 0 {
		return errors.New("size must be positive")
	}
	if !sha256Hex.MatchString(a.SHA256) {
		return errors.New("sha256 must be 64 lowercase hex digits")
	}
	if _, err := ResolveURL(nil, a.URL); err != nil {
		return err
	}
	if a.Kind == KindImage {
		if !imageName.MatchString(a.Name) || !imageTag.MatchString(a.Tag) {
			return fmt.Errorf("bad image name/tag %q:%q", a.Name, a.Tag)
		}
		if !rootfsRE.MatchString(a.RootFS) {
			return errors.New("rootfs must be sha256:<64 hex>")
		}
	}
	return nil
}

// key identifies an artifact slot; a manifest may not list a slot twice.
func (a Artifact) key() string {
	k := a.Kind + "/" + a.OS + "/" + a.Arch
	if a.Kind == KindImage {
		k += "/" + a.Name
	}
	return k
}

// ParseManifest decodes and validates latest.json. It does not check the
// signature; use Verifier.VerifyManifest for untrusted input.
func ParseManifest(b []byte) (*Manifest, error) {
	m, err := parseManifest(b)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidManifest, err)
	}
	return m, nil
}

func parseManifest(b []byte) (*Manifest, error) {
	if len(b) > MaxManifestSize {
		return nil, fmt.Errorf("manifest larger than %d bytes", MaxManifestSize)
	}
	var m Manifest
	dec := json.NewDecoder(bytes.NewReader(b))
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("manifest is not valid JSON: %w", err)
	}
	if m.Schema != ManifestSchema {
		return nil, fmt.Errorf("unsupported manifest schema %d", m.Schema)
	}
	if m.Product != Product {
		return nil, fmt.Errorf("manifest is for product %q", m.Product)
	}
	if !IsRelease(m.Version) {
		return nil, fmt.Errorf("manifest version %q is not semver", m.Version)
	}
	if m.MinUpgradeFrom != "" && !IsRelease(m.MinUpgradeFrom) {
		return nil, fmt.Errorf("min_upgrade_from %q is not semver", m.MinUpgradeFrom)
	}
	if len(m.Packages) > 64 {
		return nil, errors.New("too many packages")
	}
	seen := map[string]bool{}
	for i, p := range m.Packages {
		if err := p.validate(); err != nil {
			return nil, fmt.Errorf("package %d: %w", i, err)
		}
		if seen[p.key()] {
			return nil, fmt.Errorf("package %d: duplicate %s", i, p.key())
		}
		seen[p.key()] = true
	}
	return &m, nil
}

// Find returns the artifact of kind for os/arch (for images, use Images).
func (m *Manifest) Find(kind, os, arch string) *Artifact {
	for i := range m.Packages {
		p := &m.Packages[i]
		if p.Kind == kind && p.OS == os && p.Arch == arch {
			return p
		}
	}
	return nil
}

// Images returns the image artifacts for os/arch.
func (m *Manifest) Images(os, arch string) []Artifact {
	var out []Artifact
	for _, p := range m.Packages {
		if p.Kind == KindImage && p.OS == os && p.Arch == arch {
			out = append(out, p)
		}
	}
	return out
}

// ImagesToFetch returns the image artifacts for os/arch that are not loaded
// locally yet. local maps "name:tag" to the local image identity
// (RootFSFromInspect); an image is skipped when the same name:tag is already
// loaded with the same identity.
func ImagesToFetch(m *Manifest, os, arch string, local map[string]string) []Artifact {
	var out []Artifact
	for _, a := range m.Images(os, arch) {
		if id, ok := local[a.ImageRef()]; ok && strings.EqualFold(strings.TrimSpace(id), a.RootFS) {
			continue
		}
		out = append(out, a)
	}
	return out
}

// Notes returns the release notes in the requested language, falling back
// to the other one.
func (m *Manifest) Notes(english bool) string {
	if (english && m.NotesEn != "") || m.NotesZh == "" {
		return m.NotesEn
	}
	return m.NotesZh
}

// NotesSince returns the notes of every version after current, newest first.
func (m *Manifest) NotesSince(current string) []VersionNotes {
	all := append([]VersionNotes{{Version: m.Version, NotesZh: m.NotesZh, NotesEn: m.NotesEn}}, m.ReleaseNotes...)
	return NotesBetween(all, current, m.Version)
}

// DirectUpgrade reports whether current may upgrade straight to m.Version.
func (m *Manifest) DirectUpgrade(current string) bool {
	return m.MinUpgradeFrom == "" || !IsRelease(current) || Compare(current, m.MinUpgradeFrom) >= 0
}

// ResolveURL resolves ref against the manifest URL (base may be nil for a
// syntax check). Only http and https results are accepted, so a signed but
// odd manifest can never produce e.g. a javascript: link in the console.
func ResolveURL(base *url.URL, ref string) (string, error) {
	if ref == "" || len(ref) > 2048 || strings.ContainsAny(ref, " \t\r\n\\") {
		return "", fmt.Errorf("bad url %q", ref)
	}
	u, err := url.Parse(ref)
	if err != nil {
		return "", fmt.Errorf("bad url %q: %w", ref, err)
	}
	if u.Scheme != "" && u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("url %q must be http(s) or relative", ref)
	}
	if u.User != nil {
		return "", fmt.Errorf("url %q must not carry credentials", ref)
	}
	if base == nil {
		return u.String(), nil
	}
	r := base.ResolveReference(u)
	if r.Scheme != "http" && r.Scheme != "https" {
		return "", fmt.Errorf("url %q does not resolve to http(s)", ref)
	}
	return r.String(), nil
}
