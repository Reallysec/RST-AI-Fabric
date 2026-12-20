// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package release

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// AgentIndexFile lists the agent binaries bundled into the server image.
const AgentIndexFile = "agents.json"

// AgentIndex is agents.json, written by `relsign agents` next to the
// binaries and their .sig files.
type AgentIndex struct {
	Version string       `json:"version"`
	Agents  []AgentEntry `json:"agents"`
}

// AgentEntry is one bundled agent binary.
type AgentEntry struct {
	OS     string `json:"os"`
	Arch   string `json:"arch"`
	File   string `json:"file"` // base name inside the bundle directory
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
	// ReleaseSig signs version, os, arch and SHA256 together (PurposeAgent;
	// release 1.2.8 and later). Agents refuse updates without it.
	ReleaseSig string `json:"release_sig,omitempty"`
}

// AgentBinary is a bundled agent binary whose signature verified.
type AgentBinary struct {
	AgentEntry
	Version string
	Path    string
	Sig     []byte // encoded .sig content
}

// AgentBundle is the set of signed agent binaries the server can hand out.
type AgentBundle struct {
	Version string
	bins    map[string]*AgentBinary
}

// For returns the binary for os/arch, or nil.
func (b *AgentBundle) For(goos, goarch string) *AgentBinary {
	if b == nil {
		return nil
	}
	return b.bins[goos+"/"+goarch]
}

// Len is the number of usable binaries.
func (b *AgentBundle) Len() int {
	if b == nil {
		return 0
	}
	return len(b.bins)
}

// LoadAgentBundle reads dir/agents.json and keeps each binary whose size,
// SHA-256 and release signature check out. A missing agents.json yields an
// empty bundle (an unsigned build); problems with single entries are
// returned as warnings and the entry is skipped.
func LoadAgentBundle(dir string, v *Verifier) (*AgentBundle, []error) {
	b := &AgentBundle{bins: map[string]*AgentBinary{}}
	raw, err := os.ReadFile(filepath.Join(dir, AgentIndexFile))
	if errors.Is(err, fs.ErrNotExist) {
		return b, nil
	}
	if err != nil {
		return b, []error{err}
	}
	var idx AgentIndex
	if err := json.Unmarshal(raw, &idx); err != nil {
		return b, []error{fmt.Errorf("%s: %w", AgentIndexFile, err)}
	}
	if !IsRelease(idx.Version) {
		return b, []error{fmt.Errorf("%s: version %q is not semver", AgentIndexFile, idx.Version)}
	}
	if !v.HasKeys() {
		return b, []error{ErrNoKeys}
	}
	b.Version = idx.Version
	var warns []error
	for _, e := range idx.Agents {
		bin, err := loadAgentEntry(dir, idx.Version, e, v)
		if err != nil {
			warns = append(warns, fmt.Errorf("agent %s/%s: %w", e.OS, e.Arch, err))
			continue
		}
		b.bins[e.OS+"/"+e.Arch] = bin
	}
	return b, warns
}

func loadAgentEntry(dir, version string, e AgentEntry, v *Verifier) (*AgentBinary, error) {
	if !tokenRE.MatchString(e.OS) || !tokenRE.MatchString(e.Arch) {
		return nil, errors.New("bad os/arch")
	}
	if e.File == "" || e.File != filepath.Base(e.File) || strings.HasPrefix(e.File, ".") {
		return nil, fmt.Errorf("bad file name %q", e.File)
	}
	path := filepath.Join(dir, e.File)
	sig, err := os.ReadFile(path + ".sig")
	if err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	d, n, err := Digest(f)
	if err != nil {
		return nil, err
	}
	if n != e.Size || hex.EncodeToString(d) != e.SHA256 {
		return nil, errors.New("size or sha256 does not match agents.json")
	}
	if err := v.VerifyDigest(PurposeFile, d, sig); err != nil {
		return nil, err
	}
	if e.ReleaseSig != "" {
		if err := v.VerifyAgent(version, e.OS, e.Arch, d, []byte(e.ReleaseSig)); err != nil {
			return nil, fmt.Errorf("release_sig: %w", err)
		}
	}
	return &AgentBinary{AgentEntry: e, Version: version, Path: path, Sig: sig}, nil
}
