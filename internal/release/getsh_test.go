// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package release

import (
	"io/fs"
	"os"
	"strings"
	"testing"
)

// deploy/get.sh verifies downloads with its own copy of the release keys: every embedded key must be in it,
// or a rotation would leave the one-line installer refusing new releases.
func TestGetShCarriesReleaseKeys(t *testing.T) {
	script, err := os.ReadFile("../../deploy/get.sh")
	if err != nil {
		t.Fatal(err)
	}
	pems, _ := fs.Glob(keyFS, "keys/*.pem")
	if len(pems) == 0 {
		t.Fatal("no embedded release keys")
	}
	for _, name := range pems {
		b, _ := fs.ReadFile(keyFS, name)
		if !strings.Contains(string(script), strings.TrimSpace(strings.ReplaceAll(string(b), "\r\n", "\n"))) {
			t.Errorf("deploy/get.sh does not carry %s", name)
		}
	}
}
