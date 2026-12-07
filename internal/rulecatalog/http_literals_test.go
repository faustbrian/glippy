package rulecatalog_test

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestHTTPStatusLiteralReportsResponseStatusSites(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"net/http"
	"net/http/httptest"
)

type wrapped struct{ http.ResponseWriter }

func handle(
	w http.ResponseWriter,
	custom wrapped,
	recorder *httptest.ResponseRecorder,
	response *http.Response,
) {
	w.WriteHeader(201)
	custom.WriteHeader(202)
	recorder.WriteHeader((204))
	_ = http.Response{StatusCode: 301}
	_ = &http.Response{Status: "moved", StatusCode: 308}
	_ = httptest.ResponseRecorder{Code: 418}
	if response.StatusCode == 409 {
		return
	}
	if 410 != response.StatusCode {
		return
	}
	if recorder.Code == 202 {
		return
	}
	switch response.StatusCode {
	case 201, 204:
	case http.StatusAccepted:
	}
	switch recorder.Code {
	case 503:
	}
	w.WriteHeader(103)
	_ = http.Response{StatusCode: 421}
	if response.StatusCode == 425 {
		return
	}
	http.Error(w, "", 425)
}
`
	result := runOnePedanticRule(t, "http-status-literal", input)
	want := []struct {
		text string
		fix string
	}{
		{"201", "http.StatusCreated"},
		{"202", "http.StatusAccepted"},
		{"204", "http.StatusNoContent"},
		{"301", "http.StatusMovedPermanently"},
		{"308", "http.StatusPermanentRedirect"},
		{"418", "http.StatusTeapot"},
		{"409", "http.StatusConflict"},
		{"410", "http.StatusGone"},
		{"202", "http.StatusAccepted"},
		{"201", "http.StatusCreated"},
		{"204", "http.StatusNoContent"},
		{"503", "http.StatusServiceUnavailable"},
		{"103", "http.StatusEarlyHints"},
		{"421", "http.StatusMisdirectedRequest"},
		{"425", "http.StatusTooEarly"},
	}
	texts := make([]string, 0, len(want))
	for _, expectation := range want {
		texts = append(texts, expectation.text)
	}
	assertRuleRanges(t, input, result, "http-status-literal", "http-status-literal", texts)
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Help != "use " + want[index].fix ||
			len(diagnostic.Fixes) != 1 ||
			diagnostic.Fixes[0].Name != "use-http-status-constant" ||
			diagnostic.Fixes[0].Safety != rules.FixSafe ||
			len(diagnostic.Fixes[0].Edits) != 1 ||
			diagnostic.Fixes[0].Edits[0].Range != diagnostic.Range ||
			diagnostic.Fixes[0].Edits[0].NewText != want[index].fix {
			t.Fatalf("http-status-literal diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestHTTPStatusLiteralIgnoresResponseStatusNearMisses(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"net/http"
	"net/http/httptest"
)

type table struct{}

func (table) WriteHeader(columns int) {}

type response struct{ StatusCode int }

type writer struct{}

type silent struct{}

func (silent) Header()         {}
func (silent) WriteHeader(int) {}

type hooks struct{ WriteHeader func(int) }

type keyed struct{}

func (keyed) Header(key string) http.Header { return nil }
func (keyed) WriteHeader(int)               {}

func (writer) Header() map[string][]string { return nil }
func (writer) Write([]byte) (int, error)   { return 0, nil }
func (writer) WriteHeader(int)             {}

func handle(
	w http.ResponseWriter,
	other table,
	local response,
	plain writer,
	quiet silent,
	hook hooks,
	lookup keyed,
	actual *http.Response,
	recorder *httptest.ResponseRecorder,
	code int,
) {
	w.WriteHeader(200)
	w.WriteHeader(404)
	w.WriteHeader(code)
	w.WriteHeader(299)
	other.WriteHeader(201)
	plain.WriteHeader(201)
	quiet.WriteHeader(201)
	hook.WriteHeader(201)
	lookup.WriteHeader(201)
	_ = []int{201}
	_ = map[string]int{"code": 201}
	_ = response{StatusCode: 201}
	_ = http.Response{Status: "201"}
	_ = http.Request{ContentLength: 201}
	if local.StatusCode == 201 || actual.StatusCode >= 300 || actual.ProtoMajor == 2 {
		return
	}
	if actual.StatusCode == code || recorder.Code != 500 {
		return
	}
	switch local.StatusCode {
	case 201:
	}
	switch {
	case actual.StatusCode == 400:
	}
}
`
	result := runOnePedanticRule(t, "http-status-literal", input)
	if diagnostics := result.Files[0].Diagnostics; len(diagnostics) != 0 {
		t.Fatalf("http-status-literal near misses = %#v", diagnostics)
	}
}

func TestHTTPStatusLiteralQualifiesTheConstantForNewSites(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	web "net/http"
	"net/http/httptest"
)

func handle(w web.ResponseWriter, recorder *httptest.ResponseRecorder) {
	w.WriteHeader(201)
	if recorder.Code == 202 {
		return
	}
}
`
	applied := applyAllSafeFixes(t, runOnePedanticRule(t, "http-status-literal", input))
	want := `package sample

import (
	web "net/http"
	"net/http/httptest"
)

func handle(w web.ResponseWriter, recorder *httptest.ResponseRecorder) {
	w.WriteHeader(web.StatusCreated)
	if recorder.Code == web.StatusAccepted {
		return
	}
}
`
	if applied != want {
		t.Fatalf("http-status-literal aliased fix = %q", applied)
	}
	imported := `package sample

import "net/http/httptest"

func check(recorder *httptest.ResponseRecorder) bool {
	return recorder.Code == 202
}
`
	applied = applyAllSafeFixes(t, runOnePedanticRule(t, "http-status-literal", imported))
	want = `package sample

import "net/http/httptest"

import "net/http"

func check(recorder *httptest.ResponseRecorder) bool {
	return recorder.Code == http.StatusAccepted
}
`
	if applied != want {
		t.Fatalf("http-status-literal import fix = %q", applied)
	}
	shadowed := `package sample

import (
	. "net/http"
	"net/http/httptest"
)

func check(w ResponseWriter, recorder *httptest.ResponseRecorder) bool {
	w.WriteHeader(201)
	http := recorder.Code
	return http == 202
}
`
	parameter := `package sample

import (
	"net/http"
	"net/http/httptest"
)

var _ http.Header

func check(http int, recorder *httptest.ResponseRecorder) bool {
	return recorder.Code == 202 && http > 0
}
`
	shadowedDiagnostics := runOnePedanticRule(t, "http-status-literal", parameter).
		Files[0].
		Diagnostics
	if len(shadowedDiagnostics) != 1 ||
		shadowedDiagnostics[0].Message !=
			"should use constant http.StatusAccepted instead of numeric literal 202" ||
		len(shadowedDiagnostics[0].Fixes) != 0 {
		t.Fatalf("http-status-literal shadowed parameter result = %#v", shadowedDiagnostics)
	}
	result := runOnePedanticRule(t, "http-status-literal", shadowed)
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != 1 ||
		diagnostics[0].Message !=
			"should use constant http.StatusCreated instead of numeric literal 201" ||
		len(diagnostics[0].Fixes) != 0 {
		t.Fatalf("http-status-literal dot-import result = %#v", diagnostics)
	}
}

func TestHTTPStatusLiteralReportsEveryCodeWithAnEmptyAllowList(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/status\n\ngo 1.25.0\n")
	writeFixture(
		t,
		filepath.Join(root, "sample.go"),
		"package sample\n\nimport \"net/http\"\n\nfunc run(w http.ResponseWriter) {\n\tw.WriteHeader(200)\n\thttp.Error(w, \"\", 404)\n}\n",
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := runFixturePackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"http-status-literal": rules.SeverityWarn,
			},
			RuleOptions: map[string]rules.OptionSet{
				"http-status-literal": rules.NewOptionSet(
					map[string]rules.OptionValue{
						"allowed-codes": rules.StringsOption([]string{}),
					},
				),
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != 2 ||
		diagnostics[0].Message !=
			"should use constant http.StatusOK instead of numeric literal 200" ||
		diagnostics[1].Message !=
			"should use constant http.StatusNotFound instead of numeric literal 404" {
		t.Fatalf("empty allowed-codes result = %#v", diagnostics)
	}
}

func TestHTTPMethodLiteralReportsMethodStrings(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"net/http"
	"net/http/httptest"
)

const verb = "PATCH"

func run(ctx context.Context, r *http.Request) {
	_, _ = http.NewRequest("GET", "/", nil)
	_, _ = http.NewRequestWithContext(ctx, ("POST"), "/", nil)
	_ = httptest.NewRequest("DELETE", "/", nil)
	_ = http.Request{Method: "PUT"}
	_ = &http.Request{Method: ` +
		"`HEAD`" +
		`}
	if r.Method == "OPTIONS" || "TRACE" != r.Method {
		return
	}
	switch r.Method {
	case "CONNECT", "PATCH":
	case http.MethodGet:
	}
}
`
	result := runOnePedanticRule(t, "http-method-literal", input)
	want := []struct {
		text string
		fix string
	}{
		{`"GET"`, "http.MethodGet"},
		{`"POST"`, "http.MethodPost"},
		{`"DELETE"`, "http.MethodDelete"},
		{`"PUT"`, "http.MethodPut"},
		{"`HEAD`", "http.MethodHead"},
		{`"OPTIONS"`, "http.MethodOptions"},
		{`"TRACE"`, "http.MethodTrace"},
		{`"CONNECT"`, "http.MethodConnect"},
		{`"PATCH"`, "http.MethodPatch"},
	}
	texts := make([]string, 0, len(want))
	for _, expectation := range want {
		texts = append(texts, expectation.text)
	}
	assertRuleRanges(t, input, result, "http-method-literal", "http-method-literal", texts)
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message !=
			"should use constant " +
				want[index].fix +
				" instead of string literal " +
				want[index].text ||
			diagnostic.Help != "use " + want[index].fix ||
			len(diagnostic.Fixes) != 1 ||
			diagnostic.Fixes[0].Name != "use-http-method-constant" ||
			diagnostic.Fixes[0].Safety != rules.FixSafe ||
			len(diagnostic.Fixes[0].Edits) != 1 ||
			diagnostic.Fixes[0].Edits[0].Range != diagnostic.Range ||
			diagnostic.Fixes[0].Edits[0].NewText != want[index].fix {
			t.Fatalf("http-method-literal diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestHTTPMethodLiteralIgnoresNearMisses(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"net/http"
)

type request struct{ Method string }

const verb = "GET"

func run(ctx context.Context, r *http.Request, local request, method string) {
	_, _ = http.NewRequest("get", "/", nil)
	_, _ = http.NewRequest("PURGE", "/", nil)
	_, _ = http.NewRequest(verb, "/", nil)
	_, _ = http.NewRequest(method, "/", nil)
	_, _ = http.NewRequest("GET"+"", "/", nil)
	_, _ = http.NewRequestWithContext(ctx, http.MethodGet, "GET", nil)
	_, _ = http.Get("GET")
	_ = http.Request{Proto: "GET"}
	_ = request{Method: "GET"}
	if local.Method == "GET" || r.Proto == "GET" || r.Method < "GET" {
		return
	}
	switch local.Method {
	case "POST":
	}
	switch r.Method {
	case verb:
	}
}
`
	result := runOnePedanticRule(t, "http-method-literal", input)
	if diagnostics := result.Files[0].Diagnostics; len(diagnostics) != 0 {
		t.Fatalf("http-method-literal near misses = %#v", diagnostics)
	}
}

func TestHTTPMethodLiteralFixAddsTheImportAndWithholdsWhenShadowed(t *testing.T) {
	t.Parallel()

	input := `package sample

import "net/http/httptest"

func run() {
	_ = httptest.NewRequest("GET", "/", nil)
}
`
	applied := applyAllSafeFixes(t, runOnePedanticRule(t, "http-method-literal", input))
	want := `package sample

import "net/http/httptest"

import "net/http"

func run() {
	_ = httptest.NewRequest(http.MethodGet, "/", nil)
}
`
	if applied != want {
		t.Fatalf("http-method-literal fixed source = %q", applied)
	}
	shadowed := `package sample

import "net/http/httptest"

func run(http string) {
	_ = httptest.NewRequest("GET", http, nil)
}
`
	diagnostics := runOnePedanticRule(t, "http-method-literal", shadowed).Files[0].Diagnostics
	if len(diagnostics) != 1 || len(diagnostics[0].Fixes) != 0 {
		t.Fatalf("http-method-literal shadowed result = %#v", diagnostics)
	}
}

func TestHTTPMethodLiteralMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	metadata, found := registry.Metadata("http-method-literal")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetStyle}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireTypes ||
		!reflect.DeepEqual(
			metadata.NodeInterests,
			[]rules.NodeKind{
				rules.NodeCallExpr,
				rules.NodeCompositeLit,
				rules.NodeBinaryExpr,
				rules.NodeSwitchStmt,
			},
		) ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		len(metadata.Fixes) != 1 ||
		metadata.Fixes[0].Name != "use-http-method-constant" ||
		metadata.Fixes[0].Safety != rules.FixSafe ||
		metadata.Why == "" ||
		!strings.Contains(metadata.Documentation, "usestdlibvars v1.29.0") {
		t.Fatalf("http-method-literal metadata = %#v, found = %v", metadata, found)
	}
}
