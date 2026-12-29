// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package upgrade

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"

	"github.com/reallysec/rst-ai-fabric/internal/release"
)

// PackageInfo describes an offline package (rst-ai-fabric-<v>-linux-<arch>.tar.gz).
type PackageInfo struct {
	Version string `json:"version"`
	Arch    string `json:"arch"`
	// MinUpgradeFrom is the oldest version that may upgrade to this package
	// directly ("" = any; packages before 1.2.8 do not carry it).
	MinUpgradeFrom string `json:"min_upgrade_from,omitempty"`
	// Notes are the release notes in the package, newest first (none before 1.4.1).
	Notes []release.VersionNotes `json:"-"`
}

// MinUpgradeFile is the package file holding MinUpgradeFrom, written by
// deploy/package.sh from RST_RELEASE_MIN_UPGRADE_FROM and covered by the
// package signature like every other file in it.
const MinUpgradeFile = "min-upgrade-from"

// NotesDir is the package directory holding docs/releases/*.md.
const NotesDir = "release-notes"

var packageDirRE = regexp.MustCompile(`^rst-ai-fabric-(.+)-linux-([a-z0-9]+)$`)

// ErrNotPackage means the file is not an RST AI Fabric offline package.
var ErrNotPackage = errors.New("not an RST AI Fabric offline package")

// CopyVerified copies in to dst (created 0600, replaced if present) while
// hashing it, then checks the detached release signature in sig over what
// was written. The copy is what the caller must use afterwards: the source
// may be in a directory a less privileged process can change (open it with
// Dir.openSpoolFile).
func CopyVerified(v *release.Verifier, in io.Reader, dst string, sig []byte, limit int64) (int64, error) {
	os.Remove(dst)
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return 0, err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, h), io.LimitReader(in, limit+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > limit {
		err = fmt.Errorf("package larger than %d bytes", limit)
	}
	if err == nil {
		err = v.VerifyDigest(release.PurposeFile, h.Sum(nil), sig)
	}
	if err != nil {
		os.Remove(dst)
		return 0, err
	}
	return n, nil
}

// ScanPackage reads an offline package: its version and architecture (from
// the top directory name, cross-checked with .env.example), the oldest
// version allowed to upgrade to it (MinUpgradeFile, optional) and, when
// images is not nil, copies the bundled images.tar.gz into it. Call it only
// on a signature-verified file.
func ScanPackage(path string, images io.Writer) (PackageInfo, error) {
	var info PackageInfo
	f, err := os.Open(path)
	if err != nil {
		return info, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(bufio.NewReaderSize(f, 1<<20))
	if err != nil {
		return info, fmt.Errorf("%w: %v", ErrNotPackage, err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	var top, envVersion string
	haveImages := false
	notes := release.NotesSet{}
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return info, fmt.Errorf("%w: %v", ErrNotPackage, err)
		}
		name := strings.TrimPrefix(h.Name, "./")
		dir, rest, _ := strings.Cut(name, "/")
		if top == "" {
			top = dir
		} else if dir != top {
			return info, fmt.Errorf("%w: more than one top directory", ErrNotPackage)
		}
		if file, ok := strings.CutPrefix(rest, NotesDir+"/"); ok && h.Typeflag == tar.TypeReg && len(notes) < 1000 {
			b, err := io.ReadAll(io.LimitReader(tr, release.MaxNotesFile+1))
			if err != nil {
				return info, err
			}
			notes.Add(file, b)
			continue
		}
		switch rest {
		case ".env.example":
			b, err := io.ReadAll(io.LimitReader(tr, 64<<10))
			if err != nil {
				return info, err
			}
			envVersion = EnvValue(b, "RST_FABRIC_VERSION")
		case MinUpgradeFile:
			b, err := io.ReadAll(io.LimitReader(tr, 256))
			if err != nil {
				return info, err
			}
			v := strings.TrimSpace(string(b))
			if !release.IsRelease(v) {
				return info, fmt.Errorf("%w: %s %q is not a version", ErrNotPackage, MinUpgradeFile, v)
			}
			info.MinUpgradeFrom = v
		case "images.tar.gz":
			haveImages = true
			if images != nil {
				if _, err := io.Copy(images, tr); err != nil {
					return info, err
				}
			}
		}
	}
	m := packageDirRE.FindStringSubmatch(top)
	if m == nil || !ValidVersion(m[1]) {
		return info, fmt.Errorf("%w: unexpected top directory %q", ErrNotPackage, top)
	}
	info.Version, info.Arch, info.Notes = m[1], m[2], notes.List()
	if envVersion != info.Version {
		return info, fmt.Errorf("%w: .env.example version %q does not match %q", ErrNotPackage, envVersion, info.Version)
	}
	if !haveImages {
		return info, fmt.Errorf("%w: images.tar.gz missing", ErrNotPackage)
	}
	return info, nil
}

// EnvValue returns KEY's value from a .env file (last assignment wins;
// surrounding quotes are removed). Missing keys return "".
func EnvValue(env []byte, key string) string {
	v, _ := EnvLookup(env, key)
	return v
}

// EnvLookup is EnvValue that also reports whether KEY is assigned at all.
func EnvLookup(env []byte, key string) (string, bool) {
	var val string
	found := false
	for _, line := range bytes.Split(env, []byte("\n")) {
		s := strings.TrimSpace(strings.TrimSuffix(string(line), "\r"))
		if s == "" || s[0] == '#' {
			continue
		}
		s = strings.TrimPrefix(s, "export ")
		k, v, ok := strings.Cut(s, "=")
		if !ok || strings.TrimSpace(k) != key {
			continue
		}
		v = strings.TrimSpace(v)
		if len(v) >= 2 && (v[0] == '"' && v[len(v)-1] == '"' || v[0] == '\'' && v[len(v)-1] == '\'') {
			v = v[1 : len(v)-1]
		}
		val, found = v, true
	}
	return val, found
}

// SetEnv returns env with KEY set to value: every existing assignment is
// rewritten in place, or a line is appended. Other lines are kept verbatim.
func SetEnv(env []byte, key, value string) []byte {
	lines := strings.Split(string(env), "\n")
	done := false
	for i, line := range lines {
		s := strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		s = strings.TrimPrefix(s, "export ")
		if k, _, ok := strings.Cut(s, "="); ok && strings.TrimSpace(k) == key && !strings.HasPrefix(s, "#") {
			cr := ""
			if strings.HasSuffix(line, "\r") {
				cr = "\r"
			}
			lines[i] = key + "=" + value + cr
			done = true
		}
	}
	out := strings.Join(lines, "\n")
	if !done {
		if out != "" && !strings.HasSuffix(out, "\n") {
			out += "\n"
		}
		out += key + "=" + value + "\n"
	}
	return []byte(out)
}
