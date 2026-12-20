// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package main

import (
	"os"
	"testing"

	"github.com/reallysec/rst-ai-fabric/internal/release"
)

func TestUpdateCheckerEnv(t *testing.T) {
	t.Setenv("RST_FABRIC_UPDATE_URL", "")
	if c := updateChecker(); c.Enabled() || c.URL != "" {
		t.Fatalf("empty URL must disable checks: %q", c.URL)
	}
	t.Setenv("RST_FABRIC_UPDATE_URL", " https://mirror.example.com/releases/latest.json ")
	if c := updateChecker(); c.URL != "https://mirror.example.com/releases/latest.json" {
		t.Fatalf("custom URL: %q", c.URL)
	}
	os.Unsetenv("RST_FABRIC_UPDATE_URL") // restored by t.Setenv's cleanup
	if c := updateChecker(); c.URL != release.DefaultUpdateURL || c.AllowDev {
		t.Fatalf("default: %q dev=%v", c.URL, c.AllowDev)
	}
	t.Setenv("RST_FABRIC_UPDATE_CHECK_DEV", "1")
	if c := updateChecker(); !c.AllowDev {
		t.Fatal("dev override")
	}
}
