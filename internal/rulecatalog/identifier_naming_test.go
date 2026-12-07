package rulecatalog_test

import (
	"context"
	"go/ast"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

// identifierNamingInput adapts Staticcheck's ST1003 fixture CheckNames and
// adds methods, results, struct fields, interfaces, constants, types and
// a MixedCaps package name.
const identifierNamingInput = `// Package pkg_foo ...
package pkg_foo

import _ "unsafe"

var range_ int
var _abcdef int
var abcdef_ int
var abc_def int
var abc_def_ int

func fn_1()  {}
func fn2()   {}
func fn_Id() {}
func fnId()  {}

var FOO_BAR int
var Foo_BAR int
var foo_bar int
var kFoobar int

var _1000 int

var LastInsertId int
var userId_2_3 int
var many__under___scores int
var n_1__2 int

func fn(x []int) {
	var (
		a_b = 1
		c_d int
	)
	a_b += 2
	for e_f := range x {
		_ = e_f
	}
	for g_h = range x {
	}
	h_i, ok := 1, true
	for idx, v_w := range x {
		_, _ = idx, v_w
	}
	_, _ = h_i, ok
	_ = a_b
	_ = c_d
}

var g_h int

//export fn_3
func fn_3() {}

//export not actually the export keyword
func fn_4() {}

//export
func fn_5() {}

// export fn_6
func fn_6() {}

//export fn_8
func fn_7() {}

//go:linkname fn_8 time.Now
func fn_8() {}

func fn_9()

type server_t struct {
	base_url string
	_ int
}

func (s server_t) serve_http(req_id int) (resp_body string) {
	return ""
}

type getter interface {
	Get_It(item_id int) (out_value string)
	Embedded_Interface
}

type Embedded_Interface interface{}

const MAX_SIZE = 10
const jsonApi = "x"
`

func TestIdentifierNamingReportsStaticcheckPositives(t *testing.T) {
	t.Parallel()

	diagnostics := runIdentifierNaming(t, "sample.go", identifierNamingInput, nil).Diagnostics
	got := make([]string, 0, len(diagnostics))
	for _, diagnostic := range diagnostics {
		if diagnostic.RuleID != "identifier-naming" || len(diagnostic.Fixes) != 0 {
			t.Fatalf("identifier-naming diagnostic = %#v", diagnostic)
		}
		got = append(
			got,
			identifierNamingInput[diagnostic.Range.Start:diagnostic.Range.End] +
				" " +
				diagnostic.MessageKey +
				": " +
				diagnostic.Message,
		)
	}
	// Staticcheck v0.8.2 reports exactly these with -checks ST1003.
	want := []string{
		"pkg_foo identifier-naming-package-underscore: should not use underscores in package names",
		"abc_def identifier-naming-underscore: should not use underscores in Go names; var abc_def should be abcDef",
		"abc_def_ identifier-naming-underscore: should not use underscores in Go names; var abc_def_ should be abcDef_",
		"fn_1 identifier-naming-underscore: should not use underscores in Go names; func fn_1 should be fn1",
		"fn_Id identifier-naming-underscore: should not use underscores in Go names; func fn_Id should be fnID",
		"fnId identifier-naming-case: func fnId should be fnID",
		"FOO_BAR identifier-naming-all-caps: should not use ALL_CAPS in Go names; use CamelCase instead",
		"Foo_BAR identifier-naming-underscore: should not use underscores in Go names; var Foo_BAR should be FooBAR",
		"foo_bar identifier-naming-underscore: should not use underscores in Go names; var foo_bar should be fooBar",
		"userId_2_3 identifier-naming-underscore: should not use underscores in Go names; var userId_2_3 should be userID2_3",
		"many__under___scores identifier-naming-underscore: should not use underscores in Go names; var many__under___scores should be manyUnderScores",
		"n_1__2 identifier-naming-underscore: should not use underscores in Go names; var n_1__2 should be n1_2",
		"a_b identifier-naming-underscore: should not use underscores in Go names; var a_b should be aB",
		"c_d identifier-naming-underscore: should not use underscores in Go names; var c_d should be cD",
		"e_f identifier-naming-underscore: should not use underscores in Go names; range var e_f should be eF",
		"h_i identifier-naming-underscore: should not use underscores in Go names; var h_i should be hI",
		"v_w identifier-naming-underscore: should not use underscores in Go names; range var v_w should be vW",
		"g_h identifier-naming-underscore: should not use underscores in Go names; var g_h should be gH",
		"fn_4 identifier-naming-underscore: should not use underscores in Go names; func fn_4 should be fn4",
		"fn_5 identifier-naming-underscore: should not use underscores in Go names; func fn_5 should be fn5",
		"fn_6 identifier-naming-underscore: should not use underscores in Go names; func fn_6 should be fn6",
		"fn_7 identifier-naming-underscore: should not use underscores in Go names; func fn_7 should be fn7",
		"server_t identifier-naming-underscore: should not use underscores in Go names; type server_t should be serverT",
		"base_url identifier-naming-underscore: should not use underscores in Go names; struct field base_url should be baseURL",
		"serve_http identifier-naming-underscore: should not use underscores in Go names; method serve_http should be serveHTTP",
		"req_id identifier-naming-underscore: should not use underscores in Go names; method parameter req_id should be reqID",
		"resp_body identifier-naming-underscore: should not use underscores in Go names; method result resp_body should be respBody",
		"item_id identifier-naming-underscore: should not use underscores in Go names; interface method parameter item_id should be itemID",
		"out_value identifier-naming-underscore: should not use underscores in Go names; interface method result out_value should be outValue",
		"Embedded_Interface identifier-naming-underscore: should not use underscores in Go names; type Embedded_Interface should be EmbeddedInterface",
		"MAX_SIZE identifier-naming-all-caps: should not use ALL_CAPS in Go names; use CamelCase instead",
		"jsonApi identifier-naming-case: const jsonApi should be jsonAPI",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf(
			"identifier-naming diagnostics =\n%s\nwant\n%s",
			strings.Join(got, "\n"),
			strings.Join(want, "\n"),
		)
	}
}

func TestIdentifierNamingHonoursInitialismsAndTests(t *testing.T) {
	t.Parallel()

	input := "package Sample\n\nvar grpcClient, apiKey, myGrpc int\n\nfunc TestFoo_Bar() {}\nfunc Example_thing() {}\nfunc helper_fn() {}\n"
	diagnostics := runIdentifierNaming(
		t,
		"sample_test.go",
		input,
		map[string]rules.OptionValue{"initialisms": rules.StringsOption([]string{"GRPC"})},
	).Diagnostics
	got := make([]string, 0, len(diagnostics))
	for _, diagnostic := range diagnostics {
		got = append(got, diagnostic.Message)
	}
	want := []string{
		"should not use MixedCaps in package name; Sample should be sample",
		"var myGrpc should be myGRPC",
		"should not use underscores in Go names; func helper_fn should be helperFn",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("identifier-naming with GRPC initialism = %q", got)
	}
}

func TestIdentifierNamingSkipsGeneratedFiles(t *testing.T) {
	t.Parallel()

	result := runIdentifierNaming(
		t,
		"sample.go",
		"// Code generated by an actual human. DO NOT EDIT.\n\n// Package pkg_foo ...\npackage pkg_foo\n",
		nil,
	)
	if len(result.Diagnostics) != 0 {
		t.Fatalf("generated identifier-naming result = %#v", result.Diagnostics)
	}
}

func TestIdentifierNamingRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewIdentifierNamingRule().(rules.SyntaxRule)
	if _, err := rule.RunSyntax(nil, &ast.File{}); err == nil {
		t.Fatal("identifier-naming accepted a missing context")
	}
	metadata := rules.NewIdentifierNamingRule().Metadata()
	if metadata.ID != "identifier-naming" ||
		!strings.Contains(metadata.Documentation, "ST1003") ||
		len(metadata.Presets) != 1 ||
		metadata.Presets[0] != rules.PresetRestriction ||
		len(metadata.Options) != 1 ||
		metadata.Options[0].Name != "initialisms" {
		t.Fatalf("identifier-naming metadata = %#v", metadata)
	}
}

func runIdentifierNaming(
	t *testing.T,
	path string,
	input string,
	options map[string]rules.OptionValue,
) analysis.Result {
	t.Helper()
	file, err := source.Load(path, []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	runOptions := analysis.RunOptions{
		Presets: []rules.Preset{},
		Overrides: map[string]rules.Severity{"identifier-naming": rules.SeverityWarn},
		SourceGoVersion: "go1.25",
	}
	if options != nil {
		runOptions.RuleOptions = map[string]rules.OptionSet{
			"identifier-naming": rules.NewOptionSet(options),
		}
	}
	result, err := runFixtureFile(context.Background(), file, registry, runOptions)
	if err != nil {
		t.Fatal(err)
	}
	return result
}
