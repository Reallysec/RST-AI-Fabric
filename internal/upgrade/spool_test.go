// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package upgrade

import (
	"os"
	"path/filepath"
	"testing"
)

// The gateway can replace spool/inbox with a symlink to a host directory:
// Prepare replaces it with a real directory, and spool reads and removals
// never reach outside the spool.
func TestSpoolSymlinkedInbox(t *testing.T) {
	d := Dir(t.TempDir())
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "package.tar.gz.sig"), []byte("sig"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(d.Path(SpoolDir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, d.Path(InboxDir)); err != nil {
		t.Skip("symlinks not available:", err)
	}

	// Reads through the planted symlink are refused.
	if _, err := d.readSpoolFile(SigFile, 1024); err == nil {
		t.Fatal("read a file outside the spool through spool/inbox")
	}
	d.removeSpoolFile(SigFile)
	if _, err := os.Stat(filepath.Join(outside, "package.tar.gz.sig")); err != nil {
		t.Fatal("removed a file outside the spool:", err)
	}

	if err := d.prepareSpool(-1); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Lstat(d.Path(InboxDir))
	if err != nil || !fi.IsDir() {
		t.Fatalf("spool/inbox after prepare: %v %v", fi, err)
	}
	// Files inside the real inbox still work.
	if err := os.WriteFile(d.Path(SigFile), []byte("sig"), 0o600); err != nil {
		t.Fatal(err)
	}
	if b, err := d.readSpoolFile(SigFile, 1024); err != nil || string(b) != "sig" {
		t.Fatalf("read = %q, %v", b, err)
	}
	if _, err := d.readSpoolFile(SigFile, 2); err == nil {
		t.Fatal("limit not enforced")
	}
}

// Only regular files are read from the spool (a directory, or on Linux a
// FIFO, would otherwise be opened).
func TestSpoolRejectsNonRegular(t *testing.T) {
	d := Dir(t.TempDir())
	if err := d.prepareSpool(-1); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(d.Path(PackageFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if f, err := d.openSpoolFile(PackageFile); err == nil {
		f.Close()
		t.Fatal("opened a directory as the package")
	}
}
