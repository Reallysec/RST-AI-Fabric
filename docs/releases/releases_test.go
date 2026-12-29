// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package releases

import (
	"strings"
	"testing"

	"github.com/reallysec/rst-ai-fabric/internal/release"
)

func TestNotes(t *testing.T) {
	notes := Notes()
	if len(notes) < 26 || notes[len(notes)-1].Version != "1.2.0" {
		t.Fatalf("%d releases", len(notes))
	}
	for i, n := range notes {
		if n.NotesZh == "" || n.NotesEn == "" {
			t.Errorf("%s: both languages are required", n.Version)
		}
		if strings.Contains(n.NotesZh+n.NotesEn, "\r") {
			t.Errorf("%s: line endings", n.Version)
		}
		if i > 0 && !release.Newer(notes[i-1].Version, n.Version) {
			t.Errorf("%s after %s", n.Version, notes[i-1].Version)
		}
		if v := n.View(false); strings.HasPrefix(v.Notes, release.ProductName) || v.Notes == "" {
			t.Errorf("%s: title not removed: %.40q", n.Version, v.Notes)
		}
	}
}
