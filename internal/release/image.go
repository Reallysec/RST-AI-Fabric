// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package release

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
)

// Image identity. A Docker image ID is not portable: with the classic image
// store it is the config digest, with the containerd image store (the
// default for new Docker installs) it is the manifest or index digest, which
// is the same for every platform of a multi-arch image. The ordered list of
// uncompressed layer digests (rootfs diff IDs) is the same in both stores and
// differs per platform, so an image is identified by
//
//	"sha256:" + hex(SHA-256(diff_id_1 + "\n" + diff_id_2 + ... + "\n"))
//
// computed from the saved tarball when publishing (TarballRootFS) and from
// `docker image inspect --format '{{range .RootFS.Layers}}{{println .}}{{end}}'`
// on the gateway host (RootFSDigest of its output lines).

// RootFSDigest returns the identity of an image with these diff IDs.
func RootFSDigest(diffIDs []string) string {
	h := sha256.New()
	for _, d := range diffIDs {
		io.WriteString(h, strings.TrimSpace(d)+"\n")
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

// RootFSFromInspect parses the inspect template output above (one diff ID
// per line) into the image identity; empty output is an error.
func RootFSFromInspect(out string) (string, error) {
	var ids []string
	for _, l := range strings.Split(out, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			ids = append(ids, l)
		}
	}
	if len(ids) == 0 {
		return "", errors.New("image has no layers")
	}
	return RootFSDigest(ids), nil
}

// TarballRootFS reads a `docker save` tarball (optionally gzipped, legacy
// or OCI layout) holding exactly one image and returns its identity.
func TarballRootFS(file string) (string, error) {
	var manifest []struct{ Config string }
	if err := readTarEntry(file, func(name string) bool { return name == "manifest.json" }, func(r io.Reader) error {
		return json.NewDecoder(io.LimitReader(r, 1<<20)).Decode(&manifest)
	}); err != nil {
		return "", fmt.Errorf("%s: manifest.json: %w", file, err)
	}
	if len(manifest) != 1 || manifest[0].Config == "" {
		return "", fmt.Errorf("%s: want exactly one image, found %d", file, len(manifest))
	}
	cfgName := path.Clean(manifest[0].Config)
	var cfg struct {
		RootFS struct {
			DiffIDs []string `json:"diff_ids"`
		} `json:"rootfs"`
	}
	if err := readTarEntry(file, func(name string) bool { return name == cfgName }, func(r io.Reader) error {
		return json.NewDecoder(io.LimitReader(r, 16<<20)).Decode(&cfg)
	}); err != nil {
		return "", fmt.Errorf("%s: image config: %w", file, err)
	}
	if len(cfg.RootFS.DiffIDs) == 0 {
		return "", fmt.Errorf("%s: image config has no layers", file)
	}
	return RootFSDigest(cfg.RootFS.DiffIDs), nil
}

// readTarEntry calls fn on the first entry whose cleaned name matches.
func readTarEntry(file string, match func(string) bool, fn func(io.Reader) error) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	br := bufio.NewReaderSize(f, 1<<20)
	var r io.Reader = br
	if magic, _ := br.Peek(2); len(magic) == 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		gz, err := gzip.NewReader(br)
		if err != nil {
			return err
		}
		defer gz.Close()
		r = gz
	}
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return errors.New("not found")
		}
		if err != nil {
			return err
		}
		if match(path.Clean(strings.TrimPrefix(h.Name, "./"))) {
			return fn(tr)
		}
	}
}
