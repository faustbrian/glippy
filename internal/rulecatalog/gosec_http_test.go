package rulecatalog_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func assertNoHTTPDiagnostics(t *testing.T, ruleID string, files map[string]string) {
	t.Helper()
	result := runSecurityRule(t, ruleID, files)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("%s reported %#v", ruleID, file.Diagnostics)
		}
	}
}

func TestConflictingFramingHeadersReportsBothHeaders(t *testing.T) {
	t.Parallel()

	input := `package sample

import "net/http"

const lengthHeader = "content-length"

func handler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Transfer-Encoding", "chunked")
	w.Header().Set(lengthHeader, "10")
	w.Header().Add("Content-Length", "10")
}

func reversed(w http.ResponseWriter, other http.ResponseWriter) {
	w.Header().Add("Content-Length", "10")
	other.Header().Set("Transfer-Encoding", "chunked")
	w.Header().Set("TRANSFER-ENCODING", "chunked")
	_ = func() {
		w.Header().Set("Content-Length", "1")
	}
}
`
	result := runSecurityRule(
		t,
		"conflicting-framing-headers",
		map[string]string{"sample.go": input},
	)
	assertRuleRanges(
		t,
		input,
		result,
		"conflicting-framing-headers",
		"conflicting-framing-headers",
		[]string{
			`w.Header().Set(lengthHeader, "10")`,
			`w.Header().Set("TRANSFER-ENCODING", "chunked")`,
		},
	)
}

func TestConflictingFramingHeadersIgnoresOtherHeaders(t *testing.T) {
	t.Parallel()

	assertNoHTTPDiagnostics(
		t,
		"conflicting-framing-headers",
		map[string]string{
			"sample.go": `package sample

import "net/http"

type writer struct{ http.ResponseWriter }

func handler(w http.ResponseWriter, r *http.Request, key string, header http.Header) {
	w.Header().Set("Content-Type", "text/plain")
	w.Header().Set(key, "chunked")
	w.Header().Set("Content-Length", "10")
	header.Set("Transfer-Encoding", "chunked")
	r.Header.Set("Transfer-Encoding", "chunked")
	wrapped := writer{w}
	wrapped.ResponseWriter.Header().Set("Transfer-Encoding", "chunked")
	w.Header().Del("Transfer-Encoding")
	_ = w.Header().Get("Transfer-Encoding")
	w.Header().Set("Content-Length", "10")
	http.Error(w, "", 500)
	setter := struct{ Set func(string, string) }{}
	setter.Set("Transfer-Encoding", "chunked")
	query := r.URL.Query()
	query.Set("Transfer-Encoding", "chunked")
	makeHeader().Set("Transfer-Encoding", "chunked")
}

func makeHeader() http.Header { return http.Header{} }

`,
			"sample_test.go": "package sample\n\nimport \"net/http\"\n\nfunc testHandler(w http.ResponseWriter) {\n\tw.Header().Set(\"Transfer-Encoding\", \"chunked\")\n\tw.Header().Set(\"Content-Length\", \"1\")\n}\n",
		},
	)
}

func TestRedirectHeaderPropagationReportsCopiedCredentials(t *testing.T) {
	t.Parallel()

	input := `package sample

import "net/http"

const authorization = "authorization"

func client() *http.Client {
	return &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			req.Header = via[0].Header.Clone()
			req.Header.Set(authorization, "Bearer token")
			req.Header.Add("Cookie", "session=1")
			req.Header.Set("Accept", "application/json")
			return nil
		},
	}
}

func policy(via []*http.Request, req *http.Request, other *http.Request) error {
	(req).Header.Set("Proxy-Authorization", "Basic x")
	other.Header.Set("Authorization", "x")
	req.Header, req.Host = via[0].Header, ""
	req.Header = nil
	req.Header = http.Header{}
	req.Header = make(http.Header)
	req.Header = http.Header{"Accept": {"text/plain"}}
	req.Header, req.Host = func() (http.Header, string) { return nil, "" }()
	return nil
}
`
	result := runSecurityRule(
		t,
		"redirect-header-propagation",
		map[string]string{"sample.go": input},
	)
	assertRuleRanges(
		t,
		input,
		result,
		"redirect-header-propagation",
		"redirect-header-propagation",
		[]string{
			"req.Header = via[0].Header.Clone()",
			`req.Header.Set(authorization, "Bearer token")`,
			`req.Header.Add("Cookie", "session=1")`,
			`(req).Header.Set("Proxy-Authorization", "Basic x")`,
			`req.Header, req.Host = via[0].Header, ""`,
			`req.Header = http.Header{"Accept": {"text/plain"}}`,
			`req.Header, req.Host = func() (http.Header, string) { return nil, "" }()`,
		},
	)
}

func TestRedirectHeaderPropagationIgnoresOtherFunctions(t *testing.T) {
	t.Parallel()

	assertNoHTTPDiagnostics(
		t,
		"redirect-header-propagation",
		map[string]string{
			"sample.go": `package sample

import "net/http"

func handler(w http.ResponseWriter, req *http.Request) {
	req.Header.Set("Authorization", "x")
}

func unnamed(_ *http.Request, via []*http.Request) error { return nil }

func blank(*http.Request, []*http.Request) error { return nil }

func viaOnly(via []*http.Request) error {
	via[0].Header.Set("Authorization", "x")
	return nil
}

func policy(req *http.Request, via []*http.Request) error {
	header := req.Header
	header.Set("Authorization", "x")
	req.URL.Path = "/"
	_ = func() { req.Header.Set("Authorization", "x") }
	return nil
}
`,
			"sample_test.go": "package sample\n\nimport \"net/http\"\n\nfunc testPolicy(req *http.Request, via []*http.Request) error {\n\treq.Header.Set(\"Authorization\", \"x\")\n\treturn nil\n}\n",
		},
	)
}

func TestCrossOriginBypassPatternReportsBroadAndRequestPatterns(t *testing.T) {
	t.Parallel()

	input := `package sample

import "net/http"

const everything = "/{path...}"

func setup(protection *http.CrossOriginProtection) {
	protection.AddInsecureBypassPattern("/")
	protection.AddInsecureBypassPattern(everything)
	protection.AddInsecureBypassPattern("POST /")
	protection.AddInsecureBypassPattern("example.com/")
	protection.AddInsecureBypassPattern("GET  example.com/{rest...}")
	protection.AddInsecureBypassPattern("/*")
	protection.AddInsecureBypassPattern("/healthz")
	protection.AddInsecureBypassPattern("POST /webhooks/{id}")
	protection.AddInsecureBypassPattern("/files/{path...}")
	protection.AddInsecureBypassPattern("/{id}")
}

func handler(w http.ResponseWriter, r *http.Request) {
	var protection http.CrossOriginProtection
	protection.AddInsecureBypassPattern(r.URL.Query().Get("bypass"))
	pattern := r.URL.Path
	protection.AddInsecureBypassPattern(pattern)
	_ = func(request *http.Request) {
		protection.AddInsecureBypassPattern(request.URL.Path)
	}
}

type fake struct{}

func (fake) AddInsecureBypassPattern(pattern string) {}

func other(r *http.Request, value string) {
	fake{}.AddInsecureBypassPattern("/")
	var protection http.CrossOriginProtection
	protection.AddInsecureBypassPattern(value)
}

var global *http.Request

func fromGlobal(protection *http.CrossOriginProtection) {
	protection.AddInsecureBypassPattern(global.URL.Path)
}
`
	result := runSecurityRule(
		t,
		"cross-origin-bypass-pattern",
		map[string]string{"sample.go": input},
	)
	assertRuleRanges(
		t,
		input,
		result,
		"cross-origin-bypass-pattern",
		"cross-origin-bypass-pattern",
		[]string{
			`"/"`,
			"everything",
			`"POST /"`,
			`"example.com/"`,
			`"GET  example.com/{rest...}"`,
			`"/*"`,
			`r.URL.Query().Get("bypass")`,
			"request.URL.Path",
		},
	)
	if message := result.Files[0].Diagnostics[1].Message;
		message !=
			`the bypass pattern "/{path...}" matches every path, which turns cross-origin protection off` {
		t.Fatalf("cross-origin-bypass-pattern message = %q", message)
	}
	if message := result.Files[0].Diagnostics[5].Message;
		message !=
			`ServeMux patterns have no globs, so "/*" exempts only that literal path` {
		t.Fatalf("cross-origin-bypass-pattern glob message = %q", message)
	}
}

func TestInsecureCookieReportsMissingProtections(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"net/http"
	"time"
)

func cookies(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: "a", Value: "1"})
	http.SetCookie(w, &http.Cookie{Name: "b", Secure: true, HttpOnly: true, SameSite: http.SameSiteNoneMode})
	http.SetCookie(w, &http.Cookie{Name: "c", Secure: r.TLS != nil, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	partial := &http.Cookie{Name: "d", Secure: true}
	partial.HttpOnly = true
	http.SetCookie(w, partial)
	var later = http.Cookie{Name: "e"}
	later.Secure, later.HttpOnly = true, true
	later.SameSite = http.SameSiteStrictMode
	later.SameSite = http.SameSiteDefaultMode
	http.SetCookie(w, &later)
	http.SetCookie(w, &http.Cookie{Name: "f", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	full := &http.Cookie{Name: "g"}
	full.Secure = true
	if r != nil {
		full.HttpOnly = true
	}
	(full).SameSite = http.SameSiteStrictMode
	http.SetCookie(w, full)
	_ = []*http.Cookie{{Name: "h", Expires: time.Now()}}
	_ = http.Cookie{"i", "", false, "", "", time.Time{}, "", 0, true, true, http.SameSiteLaxMode, false, "", nil}
	built := &http.Cookie{}
	built.Name = "session"
	built.Secure = true
	http.SetCookie(w, built)
	_ = http.Cookie{}
}
`
	result := runSecurityRule(t, "insecure-cookie", map[string]string{"sample.go": input})
	assertRuleRanges(
		t,
		input,
		result,
		"insecure-cookie",
		"insecure-cookie",
		[]string{
			`http.Cookie{Name: "a", Value: "1"}`,
			"http.Cookie{Name: \"b\", Secure: true, HttpOnly: true, SameSite: http.SameSiteNoneMode}",
			"http.Cookie{Name: \"c\", Secure: r.TLS != nil, HttpOnly: true, SameSite: http.SameSiteLaxMode}",
			`http.Cookie{Name: "d", Secure: true}`,
			`http.Cookie{Name: "e"}`,
			`{Name: "h", Expires: time.Now()}`,
			"http.Cookie{}",
		},
	)
	want := []string{
		"the cookie lacks Secure, HttpOnly, and a Lax or Strict SameSite",
		"the cookie lacks a Lax or Strict SameSite",
		"the cookie lacks Secure",
		"the cookie lacks a Lax or Strict SameSite",
		"the cookie lacks a Lax or Strict SameSite",
		"the cookie lacks Secure, HttpOnly, and a Lax or Strict SameSite",
		"the cookie lacks HttpOnly and a Lax or Strict SameSite",
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message != want[index] {
			t.Fatalf("insecure-cookie diagnostic %d = %q", index, diagnostic.Message)
		}
	}
}

func TestInsecureCookieNamesTwoMissingProtections(t *testing.T) {
	t.Parallel()

	input := `package sample

import "net/http"

var cookie = &http.Cookie{Name: "a", Secure: true}

func assign() {
	var unrelated *http.Cookie
	unrelated = &http.Cookie{Name: "b", HttpOnly: true, SameSite: http.SameSiteLaxMode}
	_ = unrelated
}
`
	result := runSecurityRule(t, "insecure-cookie", map[string]string{"sample.go": input})
	assertRuleRanges(
		t,
		input,
		result,
		"insecure-cookie",
		"insecure-cookie",
		[]string{
			`http.Cookie{Name: "a", Secure: true}`,
			"http.Cookie{Name: \"b\", HttpOnly: true, SameSite: http.SameSiteLaxMode}",
		},
	)
	if message := result.Files[0].Diagnostics[0].Message;
		message != "the cookie lacks HttpOnly and a Lax or Strict SameSite" {
		t.Fatalf("insecure-cookie message = %q", message)
	}
}

func TestGosecHTTPRulesIgnoreTests(t *testing.T) {
	t.Parallel()

	for _, id := range []string{"cross-origin-bypass-pattern", "insecure-cookie"} {
		assertNoHTTPDiagnostics(
			t,
			id,
			map[string]string{
				"sample.go": "package sample\n",
				"sample_test.go": "package sample\n\nimport \"net/http\"\n\nfunc testSetup(protection *http.CrossOriginProtection) {\n\tprotection.AddInsecureBypassPattern(\"/\")\n\t_ = &http.Cookie{Name: \"x\"}\n}\n",
			},
		)
	}
}

func TestGosecHTTPMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range
		[]struct {
			id string
			interests []rules.NodeKind
			preset rules.Preset
			limitations int
		}{
			{
				"conflicting-framing-headers",
				[]rules.NodeKind{rules.NodeFuncDecl, rules.NodeFuncLit},
				rules.PresetRestriction,
				3,
			},
			{
				"redirect-header-propagation",
				[]rules.NodeKind{rules.NodeFuncDecl, rules.NodeFuncLit},
				rules.PresetSuspicious,
				4,
			},
			{
				"cross-origin-bypass-pattern",
				[]rules.NodeKind{rules.NodeCallExpr},
				rules.PresetSuspicious,
				3,
			},
			{
				"insecure-cookie",
				[]rules.NodeKind{rules.NodeCompositeLit},
				rules.PresetRestriction,
				6,
			},
		} {
		metadata, found := registry.Metadata(test.id)
		if !found ||
			!reflect.DeepEqual(metadata.Presets, []rules.Preset{test.preset}) ||
			!reflect.DeepEqual(metadata.NodeInterests, test.interests) ||
			len(metadata.KnownLimitations) != test.limitations ||
			!strings.Contains(metadata.Documentation, "gosec") {
			t.Fatalf("%s metadata = %#v, found = %v", test.id, metadata, found)
		}
	}
	for _, rule := range
		[]rules.Rule{
			rules.NewConflictingFramingHeadersRule(),
			rules.NewRedirectHeaderPropagationRule(),
			rules.NewCrossOriginBypassPatternRule(),
			rules.NewInsecureCookieRule(),
		} {
		typed, ok := rule.(rules.TypesRule)
		if !ok {
			t.Fatalf("%s is not a types rule", rule.Metadata().ID)
		}
		if _, err := typed.RunTypes(nil, nil); err == nil {
			t.Fatalf("%s accepted a missing context", rule.Metadata().ID)
		}
	}
}
