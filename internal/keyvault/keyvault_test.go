// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package keyvault

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSealOpen(t *testing.T) {
	b, err := New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	s := b.Seal("sk-rst-abc", "key_1")
	if !strings.HasPrefix(s, "v1:") || strings.Contains(s, "sk-rst") {
		t.Fatalf("sealed = %q", s)
	}
	if s == b.Seal("sk-rst-abc", "key_1") {
		t.Fatal("nonce reused")
	}
	got, err := b.Open(s, "key_1")
	if err != nil || got != "sk-rst-abc" {
		t.Fatalf("open = %q, %v", got, err)
	}
	if _, err := b.Open(s, "key_2"); err != ErrUndecryptable {
		t.Fatalf("other row: %v", err)
	}
	other, _ := New(append(make([]byte, 31), 1))
	if _, err := other.Open(s, "key_1"); err != ErrUndecryptable {
		t.Fatalf("other key: %v", err)
	}
	for _, bad := range []string{"", "v1:", "v1:!!", "v2:" + s[3:], s[:len(s)-2]} {
		if _, err := b.Open(bad, "key_1"); err != ErrUndecryptable {
			t.Fatalf("%q: %v", bad, err)
		}
	}
}

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "key-encryption.key")

	b1, src, err := Load("", path)
	if err != nil || src != path {
		t.Fatalf("generate: %v %q", err, src)
	}
	if runtime.GOOS != "windows" {
		if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
			t.Fatalf("mode %v", fi.Mode().Perm())
		}
	}
	b2, _, err := Load("", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b2.Open(b1.Seal("x", "k"), "k"); err != nil {
		t.Fatal("reloaded key differs")
	}

	envKey := base64.StdEncoding.EncodeToString(make([]byte, 32))
	be, src, err := Load(envKey, path)
	if err != nil || src != "RST_FABRIC_SECRET_KEY" {
		t.Fatalf("env: %v %q", err, src)
	}
	if _, err := be.Open(b1.Seal("x", "k"), "k"); err == nil {
		t.Fatal("env key should take precedence over the file")
	}
	for _, bad := range []string{"short", base64.StdEncoding.EncodeToString(make([]byte, 16))} {
		if _, _, err := Load(bad, path); err == nil {
			t.Fatalf("bad env key %q accepted", bad)
		}
	}
	if _, _, err := Load("", filepath.Join(dir, "missing-dir", "k")); err == nil {
		t.Fatal("unwritable path accepted")
	}
	if _, _, err := Load("", ""); err == nil {
		t.Fatal("no source accepted")
	}
}
