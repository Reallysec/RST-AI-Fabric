// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

//go:build unix

package upgrade

import (
	"syscall"
	"testing"
	"time"
)

// A FIFO in place of the signature must fail at once, not hang the updater.
func TestSpoolFIFODoesNotBlock(t *testing.T) {
	d := Dir(t.TempDir())
	if err := d.prepareSpool(-1); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(d.Path(SigFile), 0o600); err != nil {
		t.Skip("mkfifo:", err)
	}
	done := make(chan error, 1)
	go func() { _, err := d.readSpoolFile(SigFile, 1024); done <- err }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("read a FIFO as the signature")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("reading a FIFO blocked")
	}
}
