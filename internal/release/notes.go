// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package release

import (
	"regexp"
	"slices"
	"strings"
	"time"
)

// ProductName starts the first line of every release note.
const ProductName = "RST AI Fabric"

// MaxNotesFile bounds the release notes of one version in one language.
const MaxNotesFile = 64 << 10

// VersionNotes are the release notes of one version, as in the manifest.
type VersionNotes struct {
	Version     string    `json:"version"`
	PublishedAt time.Time `json:"published_at,omitzero"`
	NotesZh     string    `json:"notes_zh,omitempty"`
	NotesEn     string    `json:"notes_en,omitempty"`
}

// NotesView are the notes in one language, with the section to read before
// upgrading taken out. Plain text.
type NotesView struct {
	Version   string `json:"version"`
	Attention string `json:"attention,omitempty"`
	Notes     string `json:"notes"`
}

// NotesSet collects notes files named <version>.<zh|en>.md.
type NotesSet map[string]*VersionNotes

var notesFileRE = regexp.MustCompile(`^([0-9A-Za-z.-]+)\.(zh|en)\.md$`)

// Add stores a notes file; other names are ignored.
func (s NotesSet) Add(name string, b []byte) {
	m := notesFileRE.FindStringSubmatch(name)
	if m == nil || !IsRelease(m[1]) || len(b) > MaxNotesFile {
		return
	}
	n := s[m[1]]
	if n == nil {
		n = &VersionNotes{Version: m[1]}
		s[m[1]] = n
	}
	// A Windows checkout has CRLF.
	text := strings.TrimSpace(strings.ReplaceAll(strings.ToValidUTF8(string(b), ""), "\r\n", "\n"))
	if m[2] == "zh" {
		n.NotesZh = text
	} else {
		n.NotesEn = text
	}
}

// List returns the notes, newest first.
func (s NotesSet) List() []VersionNotes {
	out := make([]VersionNotes, 0, len(s))
	for _, n := range s {
		out = append(out, *n)
	}
	slices.SortFunc(out, func(a, b VersionNotes) int { return Compare(b.Version, a.Version) })
	return out
}

// NotesBetween returns the notes of the versions after from, up to and
// including to, newest first. to is always in the result, without text when
// its notes are missing. With an unusable from it is the only one.
func NotesBetween(all []VersionNotes, from, to string) []VersionNotes {
	set := map[string]VersionNotes{to: {Version: to}}
	for _, n := range all {
		if !IsRelease(n.Version) {
			continue
		}
		if n.Version == to || IsRelease(from) && Newer(n.Version, from) && !Newer(n.Version, to) {
			set[n.Version] = n
		}
	}
	out := make([]VersionNotes, 0, len(set))
	for _, n := range set {
		out = append(out, n)
	}
	slices.SortFunc(out, func(a, b VersionNotes) int { return Compare(b.Version, a.Version) })
	return out
}

// View returns the notes in one language, or in the other when that is missing.
func (n VersionNotes) View(english bool) NotesView {
	text := n.NotesZh
	if english && n.NotesEn != "" || text == "" {
		text = n.NotesEn
	}
	attention, rest := splitNotes(text)
	return NotesView{Version: n.Version, Attention: attention, Notes: rest}
}

// NotesViews is View for a list.
func NotesViews(all []VersionNotes, english bool) []NotesView {
	out := make([]NotesView, 0, len(all))
	for _, n := range all {
		out = append(out, n.View(english))
	}
	return out
}

// splitNotes drops the title line and separates the section to read before
// upgrading. A section is a heading line after a blank line, up to the next one.
func splitNotes(text string) (attention, rest string) {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	if strings.HasPrefix(strings.TrimLeft(lines[0], "# "), ProductName+" ") && len(lines) > 1 && strings.TrimSpace(lines[1]) == "" {
		lines = lines[1:]
	}
	var att, other []string
	in, blank := false, true
	for _, l := range lines {
		s := strings.TrimSpace(l)
		if blank && s != "" && !strings.HasPrefix(s, "-") && l == strings.TrimLeft(l, " \t") {
			switch strings.TrimRight(strings.TrimLeft(s, "# "), ":： ") {
			case "升级前请注意", "Before you upgrade":
				in, blank = true, false
				continue
			}
			in = false
		}
		blank = s == ""
		if in {
			att = append(att, l)
		} else {
			other = append(other, l)
		}
	}
	return strings.TrimSpace(strings.Join(att, "\n")), strings.TrimSpace(strings.Join(other, "\n"))
}
