package rulecatalog_test

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

func TestInvalidBuildConstraintReportsMisplacedConstraint(t *testing.T) {
	t.Parallel()

	input := "package sample\n\n//go:build linux\n\nfunc run() {}\n"
	result := runAdoptionSyntaxRule(t, "invalid-build-constraint", input)
	assertSingleSyntaxDiagnostic(
		t,
		result,
		input,
		"invalid-build-constraint",
		"//go:build linux",
	)
}

func TestInvalidDirectiveReportsInvalidGoDebugPackage(t *testing.T) {
	t.Parallel()

	input := "//go:debug panicnil=1\npackage sample\n\nfunc run() {}\n"
	result := runAdoptionSyntaxRule(t, "invalid-directive", input)
	assertSingleSyntaxDiagnostic(t, result, input, "invalid-directive", "//go:debug")
	if diagnostic := result.Diagnostics[0];
		diagnostic.MessageKey != "directive" ||
			diagnostic.Help !=
				"https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/directive" {
		t.Fatalf("invalid-directive diagnostic = %#v", diagnostic)
	}

	both := "//go:debug panicnil=1\npackage sample\n\n// go:noinline\nfunc run() {}\n"
	result = runAdoptionSyntaxRule(t, "invalid-directive", both)
	keys := make([]string, 0, len(result.Diagnostics))
	for _, diagnostic := range result.Diagnostics {
		keys = append(keys, diagnostic.MessageKey)
	}
	if !reflect.DeepEqual(keys, []string{"directive", "ineffectual-directive"}) {
		t.Fatalf("invalid-directive message keys = %#v", keys)
	}
}

func TestInvalidDirectiveReportsSpacedDirectives(t *testing.T) {
	t.Parallel()

	// Staticcheck's SA9009 test data, with its expectation markers removed.
	input := "package pkg\n\n" +
		"import _ \"unsafe\" // go:linkname\n\n" +
		"// go:linkname bad1 foo.Bad1\nfunc bad1() {\n}\n\n" +
		"//\tgo:foobar sdlkfjlaksdj\nfunc bad2() {\n}\n\n" +
		"/* go:foobar 1234*/\nfunc bad3() {\n}\n\n" +
		"/*\tgo:foobar 4321*/\nfunc bad4() {\n}\n\n" +
		" //go:linkname good1 good.One\nfunc good1() {\n}\n\n" +
		"\t//go:foobar blahblah\nfunc good2() {\n}\n\n" +
		" /*go:foobar asdf*/\nfunc good3() {\n}\n\n" +
		"\t/*go:foobar asdf*/\nfunc good4() {\n}\n\n" +
		"// go: probably just talking about Go\nfunc good5() {\n}\n\n" +
		"// go:Upper is not a directive name\nfunc good6() {\n}\n\n" +
		"func good7() {\n\t// go:noinline inside a body is indented\n}\n\n" +
		"//go:noinline\nfunc good8() {\n}\n\n" +
		"// The rule names directives such as\n// go:generate.\nfunc good9() {\n}\n\n" +
		"// go:nosplit\nfunc bad5() {\n}\n"
	result := runAdoptionSyntaxRule(t, "invalid-directive", input)
	// The unknown name in good2 is reported as unknown-directive, as
	// gocheckcompilerdirectives does.
	want := []string{
		"// go:linkname bad1 foo.Bad1",
		"//\tgo:foobar sdlkfjlaksdj",
		"//go:foobar blahblah",
		"// go:nosplit",
	}
	if len(result.Diagnostics) != len(want) {
		t.Fatalf("invalid-directive result = %#v", result)
	}
	for index, diagnostic := range result.Diagnostics {
		text := input[diagnostic.Range.Start:diagnostic.Range.End]
		key, message := "ineffectual-directive", "ineffectual compiler directive due to whitespace after //: " +
			strconv.Quote(want[index])
		if index == 2 {
			key, message = "unknown-directive", "unknown compiler directive \"//go:foobar\" is ignored by the toolchain"
		}
		if text != want[index] ||
			diagnostic.RuleID != "invalid-directive" ||
			diagnostic.MessageKey != key ||
			diagnostic.Message != message ||
			diagnostic.Help !=
				"https://pkg.go.dev/cmd/compile#hdr-Compiler_Directives" ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf(
				"invalid-directive diagnostic %d = %#v (%q)",
				index,
				diagnostic,
				text,
			)
		}
	}
}

func TestInvalidDirectiveReportsUnknownDirectives(t *testing.T) {
	t.Parallel()

	// gocheckcompilerdirectives' test data, plus a name with no arguments,
	// an indented one, and a capitalized one.
	input := "package pkg\n\n" +
		"import \"embed\"\n\n" +
		"//go:embedd files\nvar files embed.FS\n\n" +
		"//go:noinlin\nfunc bad1() {\n}\n\n" +
		"var (\n\t//go:embod static\n\tstatic embed.FS\n)\n\n" +
		"//go:Noinline\nfunc bad2() {\n}\n\n" +
		"//go:notinheap\ntype node struct{}\n"
	result := runAdoptionSyntaxRule(t, "invalid-directive", input)
	// The compiler no longer recognizes notinheap.
	want := []string{
		"//go:embedd files",
		"//go:noinlin",
		"//go:embod static",
		"//go:Noinline",
		"//go:notinheap",
	}
	if got := diagnosticNames(input, result); !reflect.DeepEqual(got, want) {
		t.Fatalf("invalid-directive ranges = %q, want %q", got, want)
	}
	for index, diagnostic := range result.Diagnostics {
		name, _, _ := strings.Cut(want[index], " ")
		if diagnostic.RuleID != "invalid-directive" ||
			diagnostic.MessageKey != "unknown-directive" ||
			diagnostic.Message !=
				"unknown compiler directive " +
					strconv.Quote(name) +
					" is ignored by the toolchain" ||
			diagnostic.Help !=
				"https://pkg.go.dev/cmd/compile#hdr-Compiler_Directives" ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf("invalid-directive diagnostic %d = %#v", index, diagnostic)
		}
	}
}

func TestInvalidDirectiveAcceptsKnownDirectivesAndProse(t *testing.T) {
	t.Parallel()

	input := "//go:build linux\n\n" +
		"//go:debug panicnil=1\n\n" +
		"// Package main has every directive the toolchain knows.\n" +
		"package main\n\n" +
		"import (\n\t\"embed\"\n\t_ \"unsafe\"\n)\n\n" +
		"//go:generate stringer -type=Kind\n" +
		"//go:generate\techo tab\n\n" +
		"//go:embed static\nvar static embed.FS\n\n" +
		"var (\n\t//go:embed indented\n\tindented embed.FS\n)\n\n" +
		"//go:linkname now time.now\n" +
		"//go:linknamestd now2 time.now\n" +
		"//go:noinline\n//go:noescape\n//go:nosplit\n//go:norace\n" +
		"//go:nocheckptr\n//go:uintptrescapes\n//go:uintptrkeepalive\n" +
		"//go:systemstack\n//go:nowritebarrier\n//go:nowritebarrierrec\n" +
		"//go:yeswritebarrierrec\n//go:cgo_unsafe_args\n//go:registerparams\n" +
		"//go:nointerface\n" +
		"//go:wasmimport env f\n//go:wasmexport g\n//go:fix inline\n" +
		"//go:cgo_import_dynamic a b \"c\"\n//go:cgo_import_static x\n" +
		"//go:cgo_export_static y\n//go:cgo_export_dynamic z\n" +
		"//go:cgo_ldflag \"-lm\"\n//go:cgo_dynamic_linker \"/lib/ld.so\"\n" +
		"//go:binary-only-package\n" +
		"func now() int64\n\n" +
		"// TODO go: is the language, not a directive\n" +
		"//go:\n" +
		"//golang:embedd is not a directive prefix\n" +
		"/*go:embedd in a block comment*/\n" +
		"func main() {}\n"
	result := runAdoptionSyntaxRule(t, "invalid-directive", input)
	if len(result.Diagnostics) != 0 {
		t.Fatalf("invalid-directive result = %#v", result)
	}
}

func TestInvalidDirectiveSkipsUnknownNamesInTinyGoFiles(t *testing.T) {
	t.Parallel()

	// TinyGo has its own directives, such as export, extern, wasm-module,
	// and inline, in files that only TinyGo builds.
	tinygo := "//go:build tinygo && wasm\n\npackage pkg\n\n" +
		"//go:export add\n//go:wasm-module env\n//go:inline\nfunc add() {}\n"
	if result := runAdoptionSyntaxRule(t, "invalid-directive", tinygo);
		len(result.Diagnostics) != 0 {
		t.Fatalf("tinygo invalid-directive result = %#v", result)
	}
	for name, input := range
		map[string]string{
			"not tinygo": "//go:build !tinygo\n\npackage pkg\n\n//go:export add\nfunc add() {}\n",
			"either": "//go:build tinygo || linux\n\npackage pkg\n\n//go:export add\nfunc add() {}\n",
			"no constraint": "package pkg\n\n//go:export add\nfunc add() {}\n",
			"negated other tag": "//go:build !windows\n\npackage pkg\n\n//go:export add\nfunc add() {}\n",
			"legacy line only": "// +build tinygo\n\npackage pkg\n\n//go:export add\nfunc add() {}\n",
		} {
		result := runAdoptionSyntaxRule(t, "invalid-directive", input)
		if got := diagnosticNames(input, result);
			!reflect.DeepEqual(got, []string{"//go:export add"}) {
			t.Fatalf("%s invalid-directive ranges = %q", name, got)
		}
	}
}

func TestInvalidDirectiveReportsIndentedSpacedDirectives(t *testing.T) {
	t.Parallel()

	input := "package pkg\n\n" +
		"import \"embed\"\n\n" +
		"var (\n\t// go:embed static\n\tstatic embed.FS\n)\n\n" +
		"type (\n  //  go:nointerface\n  node struct{}\n)\n\n" +
		// An indented go:generate is ignored by go generate with or without
		// the space, so the space is not what keeps it from running.
		"var (\n\t// go:generate stringer -type=Kind\n\tkinds int\n)\n\n" +
		// An indented spaced comment needs a known directive name, a line of
		// its own, and a place outside function bodies, where no directive
		// applies.
		"var (\n\t// go:embedded is prose about a field\n\tother embed.FS\n)\n\n" +
		"var (\n\tthird embed.FS // go:embed trailing\n)\n\n" +
		"func run() {\n\t// go:noinline inside a body is indented\n" +
		"\tfn := func() {\n\t\t// go:embed nested\n\t}\n\t_ = fn\n}\n" +
		"var hook = func() {\n\t// go:noinline in a package-level literal\n}\n"
	result := runAdoptionSyntaxRule(t, "invalid-directive", input)
	want := []string{"// go:embed static", "//  go:nointerface"}
	if got := diagnosticNames(input, result); !reflect.DeepEqual(got, want) {
		t.Fatalf("invalid-directive ranges = %q, want %q", got, want)
	}
	for index, diagnostic := range result.Diagnostics {
		if diagnostic.MessageKey != "ineffectual-directive" ||
			diagnostic.Message !=
				"ineffectual compiler directive due to whitespace after //: " +
					strconv.Quote(want[index]) {
			t.Fatalf("invalid-directive diagnostic %d = %#v", index, diagnostic)
		}
	}
}

func TestInvalidTestSignatureReportsGenericTestFunction(t *testing.T) {
	t.Parallel()

	input := "package sample\n\nimport \"testing\"\n\nfunc TestGeneric[T any](t *testing.T) {}\n"
	result := runAdoptionVetRule(
		t,
		"invalid-test-signature",
		"go1.25",
		map[string]string{"sample_test.go": input},
	)
	assertSingleRuleDiagnostic(t, result, "invalid-test-signature", "[T any")
}

func TestUnbufferedSignalChannelReportsAndSuggestsBuffer(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"os"
	"os/signal"
)

func run() {
	interrupts := make(chan os.Signal)
	signal.Notify(interrupts, os.Interrupt)
}
`
	result := runAdoptionVetRule(
		t,
		"unbuffered-signal-channel",
		"go1.25",
		map[string]string{"sample.go": input},
	)
	diagnostic := assertSingleRuleDiagnostic(
		t,
		result,
		"unbuffered-signal-channel",
		"signal.Notify(interrupts, os.Interrupt)",
	)
	if len(diagnostic.Fixes) != 1 ||
		diagnostic.Fixes[0].Name != "buffer-signal-channel" ||
		diagnostic.Fixes[0].Safety != rules.FixSuggestion ||
		len(diagnostic.Fixes[0].Edits) != 1 ||
		diagnostic.Fixes[0].Edits[0].NewText != "make(chan os.Signal, 1)" {
		t.Fatalf("unbuffered signal fix = %#v", diagnostic.Fixes)
	}
}

func TestStandardLibraryVersionReportsSymbolNewerThanModule(t *testing.T) {
	t.Parallel()

	input := `package sample

import "bytes"

func run(buffer *bytes.Buffer) {
	_, _ = buffer.Peek(1)
}
`
	result := runAdoptionVetRule(
		t,
		"standard-library-version",
		"go1.25",
		map[string]string{"sample.go": input},
	)
	diagnostic := assertSingleRuleDiagnostic(t, result, "standard-library-version", "Peek")
	if !strings.Contains(diagnostic.Message, "requires go1.26 or later") {
		t.Fatalf("standard library version message = %q", diagnostic.Message)
	}
}

func TestAdoptionVetRulesExcludeNearbyValidCode(t *testing.T) {
	t.Parallel()

	syntaxCases := []struct {
		ruleID string
		input string
	}{
		{
			ruleID: "invalid-build-constraint",
			input: "//go:build linux\n\npackage sample\n\nfunc run() {}\n",
		},
		{
			ruleID: "invalid-directive",
			input: "//go:debug panicnil=1\npackage main\n\nfunc main() {}\n",
		},
	}
	for _, test := range syntaxCases {
		result := runAdoptionSyntaxRule(t, test.ruleID, test.input)
		if len(result.Diagnostics) != 0 {
			t.Fatalf("valid %s result = %#v", test.ruleID, result)
		}
	}

	packageCases := []struct {
		ruleID string
		name string
		input string
	}{
		{
			ruleID: "invalid-test-signature",
			name: "sample_test.go",
			input: "package sample\n\nimport \"testing\"\n\nfunc TestValue(t *testing.T) {}\n",
		},
		{
			ruleID: "unbuffered-signal-channel",
			name: "sample.go",
			input: "package sample\n\nimport (\"os\"; \"os/signal\")\n" +
				"func run() { signals := make(chan os.Signal, 1); signal.Notify(signals, os.Interrupt) }\n",
		},
		{
			ruleID: "standard-library-version",
			name: "sample.go",
			input: "package sample\n\nimport \"bytes\"\n\nfunc run(value []byte) { _ = bytes.Clone(value) }\n",
		},
	}
	for _, test := range packageCases {
		result := runAdoptionVetRule(
			t,
			test.ruleID,
			"go1.25",
			map[string]string{test.name: test.input},
		)
		if countPackageDiagnostics(result) != 0 {
			t.Fatalf("valid %s result = %#v", test.ruleID, result)
		}
	}
}

func TestAdoptionVetPackMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		id string
		presets []rules.Preset
		requirement rules.Requirement
		runDespiteError bool
		fix string
	}{
		{
			"invalid-build-constraint",
			[]rules.Preset{rules.PresetCorrectness},
			rules.RequireSyntax,
			false,
			"",
		},
		{
			"invalid-directive",
			[]rules.Preset{rules.PresetCorrectness},
			rules.RequireSyntax,
			false,
			"",
		},
		{
			"invalid-test-signature",
			[]rules.Preset{rules.PresetCorrectness},
			rules.RequireTypes,
			false,
			"",
		},
		{
			"unbuffered-signal-channel",
			[]rules.Preset{rules.PresetCorrectness},
			rules.RequireTypes,
			false,
			"buffer-signal-channel",
		},
		{
			"standard-library-version",
			[]rules.Preset{rules.PresetCorrectness, rules.PresetMigration},
			rules.RequireTypes,
			true,
			"",
		},
	}
	for _, test := range tests {
		metadata, found := registry.Metadata(test.id)
		if !found ||
			metadata.DefaultSeverity != rules.SeverityWarn ||
			!reflect.DeepEqual(metadata.Presets, test.presets) ||
			metadata.MinimumGoVersion != "1.25" ||
			metadata.Requirement != test.requirement ||
			!reflect.DeepEqual(
				metadata.NodeInterests,
				[]rules.NodeKind{rules.NodeFile},
			) ||
			metadata.RunOnGenerated ||
			metadata.RunDespiteTypeErrors != test.runDespiteError {
			t.Fatalf("%s metadata = %#v, found = %v", test.id, metadata, found)
		}
		if test.fix == "" {
			if len(metadata.Fixes) != 0 {
				t.Fatalf("%s fixes = %#v", test.id, metadata.Fixes)
			}
			continue
		}
		if len(metadata.Fixes) != 1 ||
			metadata.Fixes[0].Name != test.fix ||
			metadata.Fixes[0].Safety != rules.FixSuggestion {
			t.Fatalf("%s fixes = %#v", test.id, metadata.Fixes)
		}
	}
}

func runAdoptionVetRule(
	t *testing.T,
	ruleID string,
	goVersion string,
	files map[string]string,
) analysis.PackageResult {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/vetadoption\n\ngo " +
			strings.TrimPrefix(goVersion, "go") +
			".0\n",
	)
	for name, content := range files {
		writeFixture(t, filepath.Join(root, name), content)
	}
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{ruleID: rules.SeverityWarn},
			SourceGoVersion: goVersion,
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			Tests: true,
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func runAdoptionSyntaxRule(t *testing.T, ruleID, input string) analysis.Result {
	t.Helper()
	file, err := source.Load("sample.go", []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.Run(
		context.Background(),
		file,
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{ruleID: rules.SeverityWarn},
			SourceGoVersion: "go1.25",
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func assertSingleSyntaxDiagnostic(
	t *testing.T,
	result analysis.Result,
	input string,
	ruleID string,
	wantText string,
) {
	t.Helper()
	if len(result.Diagnostics) != 1 {
		t.Fatalf("%s result = %#v", ruleID, result)
	}
	diagnostic := result.Diagnostics[0]
	if diagnostic.RuleID != ruleID {
		t.Fatalf("diagnostic rule = %q, want %q", diagnostic.RuleID, ruleID)
	}
	if wantStart := strings.Index(input, wantText); diagnostic.Range.Start != wantStart {
		t.Fatalf(
			"%s diagnostic start = %d, want %d for %q",
			ruleID,
			diagnostic.Range.Start,
			wantStart,
			wantText,
		)
	}
}

func assertSingleRuleDiagnostic(
	t *testing.T,
	result analysis.PackageResult,
	ruleID string,
	wantText string,
) rules.Diagnostic {
	t.Helper()
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 1 {
		t.Fatalf("%s result = %#v", ruleID, result)
	}
	diagnostic := result.Files[0].Diagnostics[0]
	if diagnostic.RuleID != ruleID {
		t.Fatalf("diagnostic rule = %q, want %q", diagnostic.RuleID, ruleID)
	}
	input, err := filepath.Abs(result.Files[0].Path)
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(input)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(content[diagnostic.Range.Start:diagnostic.Range.End]);
		!strings.Contains(got, wantText) {
		t.Fatalf("%s diagnostic range text = %q, want containing %q", ruleID, got, wantText)
	}
	return diagnostic
}
