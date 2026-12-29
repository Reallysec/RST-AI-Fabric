// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package release

import (
	"strings"
	"testing"
)

func TestNotesBetween(t *testing.T) {
	set := NotesSet{}
	for _, v := range []string{"1.2.9", "1.2.10", "1.3.0", "1.4.0", "1.5.0"} {
		set.Add(v+".zh.md", []byte("说明 "+v))
	}
	set.Add("README.md", []byte("x"))
	set.Add("nonsense.zh.md", []byte("x"))
	set.Add("9.0.0.zh.md", make([]byte, MaxNotesFile+1))
	all := set.List()
	got := func(from, to string) string {
		var s []string
		for _, n := range NotesBetween(all, from, to) {
			s = append(s, n.Version)
		}
		return strings.Join(s, " ")
	}
	for _, c := range [][3]string{
		{"1.2.9", "1.4.0", "1.4.0 1.3.0 1.2.10"},
		{"1.4.0", "1.5.0", "1.5.0"},
		{"1.4.0", "1.6.0", "1.6.0 1.5.0"}, // no notes for the target: still listed
		{"", "1.4.0", "1.4.0"},
		{"dev", "1.4.0", "1.4.0"},
	} {
		if g := got(c[0], c[1]); g != c[2] {
			t.Errorf("%s to %s: %q, want %q", c[0], c[1], g, c[2])
		}
	}
}

func TestNotesView(t *testing.T) {
	n := VersionNotes{Version: "1.5.0", NotesZh: "RST AI Fabric 1.5.0\r\n\r\n简介。\r\n\r\n升级前请注意\r\n- 先备份\r\n\r\n  - 细节\r\n\r\n改进\r\n- 更快"}
	v := n.View(false)
	if v.Attention != "- 先备份\n\n  - 细节" || v.Notes != "简介。\n\n改进\n- 更快" {
		t.Fatalf("%+v", v)
	}
	if e := n.View(true); e != v {
		t.Fatalf("no English notes: %+v", e)
	}
	n.NotesEn = "## Before you upgrade:\n- back up\n\n## Fixes\n- one"
	if v = n.View(true); v.Attention != "- back up" || v.Notes != "## Fixes\n- one" {
		t.Fatalf("%+v", v)
	}
	if v = (VersionNotes{Version: "1.0.0"}).View(false); v.Notes != "" || v.Attention != "" {
		t.Fatalf("%+v", v)
	}
}
