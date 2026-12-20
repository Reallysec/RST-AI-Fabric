// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Every audit action the server writes has a label in the console's zh and en
// strings; otherwise the audit page shows the raw code.
func TestAuditActionsHaveLabels(t *testing.T) {
	re := regexp.MustCompile(`(?:audit\([^"\n]*|action[^"\n]*|Action: )"([a-z_]+\.[a-z_]+)"`)
	files, _ := filepath.Glob("*.go")
	actions := map[string]string{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range re.FindAllStringSubmatch(string(b), -1) {
			actions[m[1]] = f
		}
	}
	if len(actions) < 40 {
		t.Fatalf("found only %d audit actions; the pattern no longer matches the code", len(actions))
	}
	for _, lang := range []string{"zh", "en"} {
		b, err := os.ReadFile(filepath.Join("..", "..", "web", "src", "lib", "i18n", lang+".ts"))
		if err != nil {
			t.Fatal(err)
		}
		for a, f := range actions {
			if !strings.Contains(string(b), `"`+a+`":`) {
				t.Errorf("%s: audit action %q (%s) has no label", lang, a, f)
			}
		}
	}
}
