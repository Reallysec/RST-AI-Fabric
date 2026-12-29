// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

// Package releases embeds the release notes in this directory, so that the console can show them
// offline and the release manifest carries the same text.
package releases

import (
	"embed"

	"github.com/reallysec/rst-ai-fabric/internal/release"
)

//go:embed *.md
var files embed.FS

// Notes returns the notes of every release up to this build, newest first.
func Notes() []release.VersionNotes {
	set := release.NotesSet{}
	entries, _ := files.ReadDir(".")
	for _, e := range entries {
		if b, err := files.ReadFile(e.Name()); err == nil {
			set.Add(e.Name(), b)
		}
	}
	return set.List()
}
