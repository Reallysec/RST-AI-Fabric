// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var cjk = regexp.MustCompile(`\p{Han}`)

// Literals that are not user-facing messages, or are translated elsewhere.
var notMessages = map[string]bool{
	"项目": true, "模型": true, "日期": true, "合计": true, "请求数": true, "错误数": true, // CSV headers (usage.go)
	"输入 Token": true, "输出 Token": true, "合计 Token": true, "费用（元）": true,
	"张三": true, "李四": true, // examples in doc comments of sso tests/helpers
	"企业": true, "网页应用": true, "升级": true, "授权": true, // Feishu/license internal labels
	" 个": true, "敏感词最多 ": true, "action 只能是 ": true, "不能调高或取消": true, "（只能调低）": true, // pieces of messages translated by patterns
}

// TestBackendMessagesTranslate fails when a Chinese message in the API, SSO,
// store or enterprise packages has no English translation. Composed messages
// are checked piece by piece; fmt verbs are filled with sample values.
func TestBackendMessagesTranslate(t *testing.T) {
	verbs := strings.NewReplacer("%d", "3", "%q", `"x"`, "%w", "err", "%s", "err", "%v", "err")
	ee, _ := filepath.Glob("../../ee/*") // none in the community edition
	for _, dir := range append([]string{".", "../sso", "../store"}, ee...) {
		files, _ := filepath.Glob(filepath.Join(dir, "*.go"))
		for _, f := range files {
			// i18n.go holds the translations; export.go picks CSV header language itself;
			// injection.go holds phrases to find in prompts; alerts are Chinese, and a
			// standby (front.go) answers in both languages.
			if b := filepath.Base(f); b == "injection.go" || b == "alert.go" || b == "front.go" || strings.HasSuffix(f, "_test.go") || filepath.Base(f) == "i18n.go" || filepath.Base(f) == "export.go" {
				continue
			}
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, f, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			ast.Inspect(file, func(n ast.Node) bool {
				lit, ok := n.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					return true
				}
				s, err := strconv.Unquote(lit.Value)
				if err != nil || !cjk.MatchString(s) || notMessages[s] || strings.Contains(s, "SELECT") || strings.Contains(s, "COALESCE") {
					return true
				}
				if got := translate(verbs.Replace(s)); cjk.MatchString(got) {
					t.Errorf("%s: no English for %q (got %q)", fset.Position(lit.Pos()), s, got)
				}
				return true
			})
		}
	}
}

func TestTranslateComposed(t *testing.T) {
	cases := map[string]string{
		"不能调高或取消日预算（只能调低）":     "Daily budget cannot be raised or removed (can only be lowered)",
		"第 2 个上游权重需在 1–100 之间": "Upstream #2 weight must be between 1 and 100",
		"账号 王五 未开通，请联系管理员":     "Account 王五 has not been provisioned. Contact your administrator",
		"用户名或密码错误":             "Incorrect username or password",
	}
	for zh, want := range cases {
		if got := translate(zh); got != want {
			t.Errorf("translate(%q) = %q, want %q", zh, got, want)
		}
	}
}

func TestWithLang(t *testing.T) {
	h := WithLang(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "用户名或密码错误")
	}))
	run := func(path string, set func(*http.Request)) string {
		req := httptest.NewRequest("POST", path, nil)
		set(req)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Body.String()
	}
	en := "Incorrect username or password"
	if got := run("/api/auth/login", func(r *http.Request) { r.Header.Set("Accept-Language", "en-US,en;q=0.9") }); !strings.Contains(got, en) {
		t.Errorf("Accept-Language en: %s", got)
	}
	if got := run("/api/auth/login", func(r *http.Request) {
		r.Header.Set("Accept-Language", "en")
		r.AddCookie(&http.Cookie{Name: "rst_locale", Value: "zh"})
	}); strings.Contains(got, en) {
		t.Errorf("cookie zh must win over the header: %s", got)
	}
	if got := run("/api/auth/login", func(r *http.Request) { r.AddCookie(&http.Cookie{Name: "rst_locale", Value: "en"}) }); !strings.Contains(got, en) {
		t.Errorf("cookie en: %s", got)
	}
	if got := run("/v1/chat/completions", func(r *http.Request) { r.Header.Set("Accept-Language", "en") }); strings.Contains(got, en) {
		t.Errorf("non-/api paths must not be wrapped: %s", got)
	}
}

func TestTranslateBatchMessages(t *testing.T) {
	for zh, want := range map[string]string{
		"action 只能是 enable、disable、delete": "action must be one of: enable, disable, delete",
		"一次需选择 1–500 项":                    "Select 1–500 items at a time",
		"数量需在 1–500 之间":                    "Count must be between 1 and 500",
	} {
		if got := translate(zh); got != want {
			t.Errorf("translate(%q) = %q, want %q", zh, got, want)
		}
	}
}
