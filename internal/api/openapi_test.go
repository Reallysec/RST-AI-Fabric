// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"bufio"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// registeredRoutes returns "METHOD /path" for every method-qualified
// mux.HandleFunc pattern in the given Go source (catch-alls without a method
// are skipped).
func registeredRoutes(src string) []string {
	re := regexp.MustCompile(`mux\.HandleFunc\("([A-Z]+) (/[^"]*)"`)
	var out []string
	for _, m := range re.FindAllStringSubmatch(src, -1) {
		out = append(out, m[1]+" "+m[2])
	}
	return out
}

var (
	specPathRE   = regexp.MustCompile(`^  (/[^:\s]*):\s*$`)
	specMethodRE = regexp.MustCompile(`^    (get|put|post|delete|patch|head|options|trace):\s*$`)
	topLevelRE   = regexp.MustCompile(`^[A-Za-z]`)
)

// specOperations returns the set of "METHOD /path" operations declared under
// the top-level `paths:` key of a block-style OpenAPI YAML document (paths at
// two-space indent, operations at four).
func specOperations(yaml string) map[string]bool {
	ops := map[string]bool{}
	inPaths, path := false, ""
	sc := bufio.NewScanner(strings.NewReader(yaml))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		if topLevelRE.MatchString(line) {
			inPaths, path = strings.HasPrefix(line, "paths:"), ""
			continue
		}
		if !inPaths {
			continue
		}
		if m := specPathRE.FindStringSubmatch(line); m != nil {
			path = m[1]
			continue
		}
		if m := specMethodRE.FindStringSubmatch(line); m != nil && path != "" {
			ops[strings.ToUpper(m[1])+" "+path] = true
		}
	}
	return ops
}

// enterpriseSource is the Go source of ee/, "" in the community edition.
func enterpriseSource(t *testing.T) string {
	t.Helper()
	files, _ := filepath.Glob("../../ee/*/*.go")
	var src strings.Builder
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		src.Write(b)
	}
	return src.String()
}

// TestAuditorRoutesDB sees only the routes of this package. Those of ee/ must
// name who may call them where they are registered.
func TestEnterpriseRoutesCheckTheCaller(t *testing.T) {
	guarded := regexp.MustCompile(`mux\.HandleFunc\("([A-Z]+ /[^"]*)", srv\.(Admin|User)\(`)
	ok := map[string]bool{}
	src := enterpriseSource(t)
	for _, m := range guarded.FindAllStringSubmatch(src, -1) {
		ok[m[1]] = true
	}
	signIn := map[string]bool{"GET /api/auth/feishu/start": true, "GET /api/auth/feishu/callback": true} // no session yet
	for _, r := range registeredRoutes(src) {
		if !ok[r] && !publicRoutes[r] && !signIn[r] {
			t.Errorf("%s is not wrapped in srv.Admin or srv.User", r)
		}
	}
}

func missingRoutes(routes []string, ops map[string]bool) []string {
	var missing []string
	for _, r := range routes {
		if !ops[r] {
			missing = append(missing, r)
		}
	}
	sort.Strings(missing)
	return missing
}

// pendingDocs lists routes that exist but are intentionally not documented
// yet. Remove entries as they are added to openapi.yaml.
var pendingDocs = map[string]bool{}

func TestOpenAPICoversRegisteredRoutes(t *testing.T) {
	spec, err := os.ReadFile("openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	routes := append(allRoutes(t), registeredRoutes(enterpriseSource(t))...)
	ops := specOperations(string(spec))
	for _, r := range missingRoutes(routes, ops) {
		if !pendingDocs[r] {
			t.Errorf("route %q is registered but missing from openapi.yaml paths", r)
		}
	}
	for r := range pendingDocs {
		if ops[r] {
			t.Errorf("route %q is now documented; remove it from pendingDocs", r)
		}
	}
}

// TestOpenAPIMatcher checks the scanner itself, so a broken parser cannot make
// the coverage test pass vacuously.
func TestOpenAPIMatcher(t *testing.T) {
	src := `
	mux.HandleFunc("GET /api/a", h)
	mux.HandleFunc("POST /api/a", h)
	mux.HandleFunc("DELETE /api/a/{id}", h)
	mux.HandleFunc("/api/", h)
`
	spec := `openapi: 3.1.0
paths:
  /api/a:
    get:
      summary: x
      requestBody:
        content:
          application/json:
            schema:
              properties:
                post:
                  type: string
  /api/a/{id}:
    parameters:
      - name: id
    delete:
      summary: y
components:
  schemas:
    X:
      properties:
        post: {type: string}
`
	routes := registeredRoutes(src)
	if got := strings.Join(routes, ","); got != "GET /api/a,POST /api/a,DELETE /api/a/{id}" {
		t.Fatalf("registeredRoutes = %s", got)
	}
	got := missingRoutes(routes, specOperations(spec))
	if strings.Join(got, ",") != "POST /api/a" {
		t.Fatalf("missingRoutes = %v, want [POST /api/a]", got)
	}
}
