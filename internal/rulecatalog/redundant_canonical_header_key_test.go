package rulecatalog_test

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	fixengine "github.com/faustbrian/glippy/internal/fix"
	glippyformat "github.com/faustbrian/glippy/internal/format"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

// The first four calls and the negative cases follow Staticcheck's S1035
// testdata.
const redundantCanonicalHeaderKeyInput = `package sample

import (
	"net/http"
	web "net/http"
)

type HeaderAlias = http.Header

type wrapper struct{ http.Header }

func fn1(name string, request *http.Request, alias HeaderAlias, embedded wrapper) {
	var headers http.Header

	headers.Add(http.CanonicalHeaderKey("test"), "test")
	headers.Del(http.CanonicalHeaderKey("test"))
	headers.Get(http.CanonicalHeaderKey("test"))
	headers.Set(http.CanonicalHeaderKey("test"), "test")

	request.Header.Set(web.CanonicalHeaderKey(name), "value")
	_ = alias.Get(http.CanonicalHeaderKey(name + "-id"))
	embedded.Del(http.CanonicalHeaderKey(strings(name)))
	(&headers).Add((http.CanonicalHeaderKey)("x"), "y")
	headers.Set(http.CanonicalHeaderKey(
		name,
	), "multiline")
	_ = headers.Get((http.CanonicalHeaderKey(name)))
	headers.Set(http.CanonicalHeaderKey("x-first"), advance(&name))
}

func advance(key *string) string {
	*key = "x-second"
	return *key
}

func strings(value string) string { return value }
`

func TestRedundantCanonicalHeaderKeyReportsStaticcheckPositivesWithSafeFixes(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(
		t,
		"redundant-canonical-header-key",
		redundantCanonicalHeaderKeyInput,
	)
	want := []struct {
		call string
		key string
		method string
	}{
		{`http.CanonicalHeaderKey("test")`, `"test"`, "Add"},
		{`http.CanonicalHeaderKey("test")`, `"test"`, "Del"},
		{`http.CanonicalHeaderKey("test")`, `"test"`, "Get"},
		{`http.CanonicalHeaderKey("test")`, `"test"`, "Set"},
		{"web.CanonicalHeaderKey(name)", "name", "Set"},
		{`http.CanonicalHeaderKey(name + "-id")`, `name + "-id"`, "Get"},
		{"http.CanonicalHeaderKey(strings(name))", "strings(name)", "Del"},
		{`(http.CanonicalHeaderKey)("x")`, `"x"`, "Add"},
		{"http.CanonicalHeaderKey(\n\t\tname,\n\t)", "name", "Set"},
		{"http.CanonicalHeaderKey(name)", "name", "Get"},
		{`http.CanonicalHeaderKey("x-first")`, `"x-first"`, "Set"},
	}
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != len(want) {
		t.Fatalf("redundant-canonical-header-key result = %#v", result)
	}
	input := redundantCanonicalHeaderKeyInput
	searchFrom := 0
	for index, diagnostic := range result.Files[0].Diagnostics {
		expected := want[index]
		start := strings.Index(input[searchFrom:], expected.call)
		if start < 0 {
			t.Fatalf("missing call %q", expected.call)
		}
		start += searchFrom
		end := start + len(expected.call)
		searchFrom = end
		if diagnostic.RuleID != "redundant-canonical-header-key" ||
			diagnostic.MessageKey != "redundant-canonical-header-key" ||
			diagnostic.Message !=
				"calling http.CanonicalHeaderKey on the key argument of http.Header." +
					expected.method +
					" is redundant" ||
			diagnostic.Help !=
				"pass the key directly; http.Header." +
					expected.method +
					" canonicalizes it" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != end ||
			len(diagnostic.Fixes) != 1 ||
			diagnostic.Fixes[0].Name != "remove-canonical-header-key" ||
			diagnostic.Fixes[0].Safety != rules.FixSafe ||
			len(diagnostic.Fixes[0].Edits) != 1 ||
			diagnostic.Fixes[0].Edits[0].Range != diagnostic.Range ||
			diagnostic.Fixes[0].Edits[0].NewText != expected.key {
			t.Fatalf(
				"redundant-canonical-header-key diagnostic[%d] = %#v",
				index,
				diagnostic,
			)
		}
	}
}

func TestRedundantCanonicalHeaderKeyFixesCompileAndPruneUnusedImport(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(
		t,
		"redundant-canonical-header-key",
		redundantCanonicalHeaderKeyInput,
	)
	fixed := applyAllFixes(t, result, "remove-canonical-header-key")
	if strings.Contains(fixed, "CanonicalHeaderKey") {
		t.Fatalf("fixed source keeps a CanonicalHeaderKey call:\n%s", fixed)
	}
	// The renamed import was used only by a removed call, so the fix
	// coordinator prunes it and the package still type-checks.
	if strings.Contains(fixed, `web "net/http"`) ||
		!strings.Contains(fixed, "headers.Get((name))") ||
		!strings.Contains(fixed, `headers.Add("test", "test")`) ||
		!strings.Contains(fixed, `request.Header.Set(name, "value")`) ||
		!strings.Contains(fixed, `alias.Get(name + "-id")`) {
		t.Fatalf("fixed source:\n%s", fixed)
	}
	second := runOnePedanticRule(t, "redundant-canonical-header-key", fixed)
	if len(second.Files) != 1 || len(second.Files[0].Diagnostics) != 0 {
		t.Fatalf("fixed redundant-canonical-header-key result = %#v", second)
	}
}

func TestRedundantCanonicalHeaderKeyOffersNoFixThatCouldReorderKeyRead(t *testing.T) {
	t.Parallel()

	input := `package sample

import "net/http"

func advance(key *string) string {
	*key = "x-second"
	return *key
}

func headerFor(key *string) http.Header {
	*key = "x-second"
	return http.Header{}
}

func run(headers http.Header, values chan string) {
	key := "x-first"
	headers.Set(http.CanonicalHeaderKey(key), advance(&key))
	headerFor(&key).Set(http.CanonicalHeaderKey(key), "value")
	headers.Add(http.CanonicalHeaderKey(key), <-values)
	headers.Set(http.CanonicalHeaderKey(key), "value")
}
`
	result := runOnePedanticRule(t, "redundant-canonical-header-key", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 4 {
		t.Fatalf("redundant-canonical-header-key order result = %#v", result)
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		wantFix := index == 3
		if (len(diagnostic.Fixes) == 1) != wantFix || len(diagnostic.WithheldFixes) != 0 {
			t.Fatalf("order diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestRedundantCanonicalHeaderKeyIgnoresStaticcheckNegatives(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"net/http"
	"strings"
)

type values map[string]string

func (values) Get(key string) string { return key }

type ownHeader http.Header

type getter interface{ Get(key string) string }

func (ownHeader) Set(key, value string) {}

func fn1(own ownHeader, other values, iface getter) {
	var headers http.Header

	headers.Add("test", "test")
	headers.Del("test")
	headers.Get("test")
	headers.Set("test", "test")

	headers.Add("test", http.CanonicalHeaderKey("test"))
	headers.Set("test", http.CanonicalHeaderKey("test"))

	headers.Add(http.CanonicalHeaderKey("test")+"1", "test")
	headers.Del(http.CanonicalHeaderKey("test") + "1")
	headers.Get(http.CanonicalHeaderKey("test") + "1")
	headers.Set(http.CanonicalHeaderKey("test")+"1", "test")

	headers.Add(strings.ToUpper(http.CanonicalHeaderKey("test")), "test")
	headers.Del(strings.ToUpper(http.CanonicalHeaderKey("test")))
	headers.Get(strings.ToUpper(http.CanonicalHeaderKey("test")))
	headers.Set(strings.ToUpper(http.CanonicalHeaderKey("test")), "test")

	_ = headers.Values(http.CanonicalHeaderKey("test"))
	_ = http.Header.Get(headers, http.CanonicalHeaderKey("test"))
	get := headers.Get
	_ = get(http.CanonicalHeaderKey("test"))
	canonical := http.CanonicalHeaderKey
	_ = headers.Get(canonical("test"))
	_ = headers.Get(strings.TrimSpace("test"))
	own.Set(http.CanonicalHeaderKey("test"), "test")
	_ = other.Get(http.CanonicalHeaderKey("test"))
	_ = iface.Get(http.CanonicalHeaderKey("test"))
	_ = http.CanonicalHeaderKey("test")
	headers["Test"] = []string{"test"}
}
`
	result := runOnePedanticRule(t, "redundant-canonical-header-key", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("redundant-canonical-header-key negative result = %#v", result)
	}
}

func TestRedundantCanonicalHeaderKeyOffersNoFixThroughDotImportOrOverComments(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"net/http"
	. "net/http"
)

func dot(headers http.Header) {
	headers.Set(CanonicalHeaderKey("x"), "y")
}

func inside(headers http.Header) {
	headers.Set(http.CanonicalHeaderKey( /* keep */ "x"), "y")
}

func before(headers http.Header) {
	headers.Set(http.CanonicalHeaderKey /* keep */ ("x"), "y")
}
`
	result := runOnePedanticRule(t, "redundant-canonical-header-key", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 3 {
		t.Fatalf("redundant-canonical-header-key no-fix result = %#v", result)
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics[0].Fixes) != 0 || len(diagnostics[0].WithheldFixes) != 0 {
		t.Fatalf("dot-import diagnostic = %#v", diagnostics[0])
	}
	for index, diagnostic := range diagnostics[1:] {
		if len(diagnostic.Fixes) != 0 ||
			len(diagnostic.WithheldFixes) != 1 ||
			diagnostic.WithheldFixes[0].Name != "remove-canonical-header-key" ||
			diagnostic.WithheldFixes[0].Reason != rules.FixWithheldComments {
			t.Fatalf("comment diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestRedundantCanonicalHeaderKeyLeavesDirectMapAccessRuleUnchanged(t *testing.T) {
	t.Parallel()

	input := `package sample

import "net/http"

func run(headers http.Header) {
	_ = headers["content-type"]
	headers.Set(http.CanonicalHeaderKey("content-type"), "text/plain")
}
`
	direct := runOnePedanticRule(t, "http-canonical-header-key", input)
	assertRuleRanges(
		t,
		input,
		direct,
		"http-canonical-header-key",
		"noncanonical-header-key",
		[]string{`"content-type"`},
	)
	method := runOnePedanticRule(t, "redundant-canonical-header-key", input)
	assertRuleRanges(
		t,
		input,
		method,
		"redundant-canonical-header-key",
		"redundant-canonical-header-key",
		[]string{`http.CanonicalHeaderKey("content-type")`},
	)
}

func TestRedundantCanonicalHeaderKeyHonorsSuppressionsGeneratedFilesAndTypeErrors(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/redundantcanonicalheaderkey\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "suppressed.go"),
		`package sample

import "net/http"

func suppressed(headers http.Header) string {
	//glippy:ignore redundant-canonical-header-key -- documents the canonical form
	return headers.Get(http.CanonicalHeaderKey("x"))
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "generated.go"),
		`// Code generated by fixture. DO NOT EDIT.
package sample

import "net/http"

func generated(headers http.Header) string { return headers.Get(http.CanonicalHeaderKey("x")) }
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "invalid", "invalid.go"),
		`package invalid

import "net/http"

func invalid(headers http.Header) string {
	var broken string = 1
	_ = broken
	return headers.Get(http.CanonicalHeaderKey("x"))
}
`,
	)
	assertStyleRulePolicy(t, root, "redundant-canonical-header-key")
}

func TestRedundantCanonicalHeaderKeyMetadata(t *testing.T) {
	t.Parallel()

	assertStyleRuleMetadata(t, "redundant-canonical-header-key", "remove-canonical-header-key")
}

func TestRedundantCanonicalHeaderKeyRejectsMissingTypeInformation(t *testing.T) {
	t.Parallel()

	rule := rules.NewRedundantCanonicalHeaderKeyRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, nil) = %#v, %v", findings, err)
	}
}

func BenchmarkRedundantCanonicalHeaderKeyPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"redundant-canonical-header-key",
		"package sample\nimport \"net/http\"\nfunc run(h http.Header) string { return h.Get(http.CanonicalHeaderKey(\"x\")) }\n",
	)
}

// applyAllFixes applies the named fix of every diagnostic in the single file
// of the result and returns the fixed source.
func applyAllFixes(t *testing.T, result analysis.PackageResult, fixName string) string {
	t.Helper()
	file, found := result.Sources.Lookup(result.Files[0].Path)
	if !found {
		t.Fatal("fixture source is missing")
	}
	selections := make([]fixengine.Selection, 0, len(result.Files[0].Diagnostics))
	for _, diagnostic := range result.Files[0].Diagnostics {
		selections = append(
			selections,
			fixengine.Selection{Diagnostic: diagnostic, FixName: fixName},
		)
	}
	applied, err := fixengine.Coordinate(
		file,
		selections,
		fixengine.Options{
			Format: glippyformat.Options{Width: 100, TabWidth: 8, FitBudget: 10_000},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(applied.Applied) != len(selections) || len(applied.Rejected) != 0 {
		t.Fatalf("%s fix result = %#v", fixName, applied)
	}
	return string(applied.Bytes)
}

func TestStdlibSimplificationRulesReportUnmappableRanges(t *testing.T) {
	t.Parallel()

	cases := []struct {
		rule rules.Rule
		input string
	}{
		{
			rule: rules.NewSortWrapperCallRule(),
			input: "package sample\n\nimport \"sort\"\n\nfunc run(values []int) { sort.Sort(sort.IntSlice(values)) }\n",
		},
		{
			rule: rules.NewRedundantCanonicalHeaderKeyRule(),
			input: "package sample\n\nimport \"net/http\"\n\nfunc run(h http.Header) string { return h.Get(http.CanonicalHeaderKey(\"x\")) }\n",
		},
	}
	for _, current := range cases {
		fileSet := token.NewFileSet()
		syntax, err := parser.ParseFile(
			fileSet,
			"sample.go",
			current.input,
			parser.ParseComments,
		)
		if err != nil {
			t.Fatal(err)
		}
		info := &types.Info{
			Types: map[ast.Expr]types.TypeAndValue{},
			Defs: map[*ast.Ident]types.Object{},
			Uses: map[*ast.Ident]types.Object{},
			Selections: map[*ast.SelectorExpr]*types.Selection{},
		}
		config := types.Config{Importer: importer.Default()}
		package_, err := config.Check(
			"example.com/sample",
			fileSet,
			[]*ast.File{syntax},
			info,
		)
		if err != nil {
			t.Fatal(err)
		}
		// The source file has another path than the parsed positions, so no
		// node maps to it.
		foreign, err := source.Load("foreign.go", []byte(current.input))
		if err != nil {
			t.Fatal(err)
		}
		context := rules.NewTypesContext(
			foreign,
			syntax,
			fileSet,
			"example.com/sample",
			package_,
			info,
			false,
			rules.OptionSet{},
			nil,
		)
		failures := 0
		ast.Inspect(
			syntax,
			func(node ast.Node) bool {
				call, isCall := node.(*ast.CallExpr)
				if !isCall {
					return true
				}
				findings, runErr := current.rule.(rules.TypesRule).RunTypes(
					context,
					call,
				)
				if runErr != nil {
					failures++
					if findings != nil {
						t.Fatalf(
							"%s findings with error = %#v",
							current.rule.Metadata().ID,
							findings,
						)
					}
				}
				return true
			},
		)
		if failures != 1 {
			t.Fatalf("%s range failures = %d", current.rule.Metadata().ID, failures)
		}
	}
}
