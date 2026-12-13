package rulecatalog_test

import (
	"context"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	fixengine "github.com/faustbrian/glippy/internal/fix"
	glippyformat "github.com/faustbrian/glippy/internal/format"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

const modernizeInput = `package sample

import (
	"errors"
	"io/fs"
	"sort"
	"sync"
)

func run(n int, values []int, err error) int {
	var group sync.WaitGroup
	for i := 0; i < n; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			_ = i
		}()
	}
	group.Wait()
	sort.Slice(values, func(i, j int) bool { return values[i] < values[j] })
	var pathError *fs.PathError
	if errors.As(err, &pathError) {
		return 1
	}
	var value interface{} = n
	_ = value
	return 0
}
`

func runModernize(t *testing.T, goVersion string) analysis.PackageResult {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/modernize\n\ngo " + goVersion + "\n",
	)
	writeFixture(t, filepath.Join(root, "sample.go"), modernizeInput)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := runFixturePackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{"modernize": rules.SeverityWarn},
			SourceGoVersion: "go" + strings.TrimSuffix(goVersion, ".0"),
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
	if len(result.LoadDiagnostics) != 0 || len(result.Files) != 1 {
		t.Fatalf("modernize %s result = %#v", goVersion, result)
	}
	return result
}

type modernizeExpectation struct {
	text string
	key string
	fix string
}

func assertModernize(t *testing.T, result analysis.PackageResult, want []modernizeExpectation) {
	t.Helper()
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("modernize diagnostics = %#v, want %d", diagnostics, len(want))
	}
	for index, diagnostic := range diagnostics {
		expected := want[index]
		text := modernizeInput[diagnostic.Range.Start:diagnostic.Range.End]
		if diagnostic.RuleID != "modernize" ||
			diagnostic.MessageKey != expected.key ||
			len(text) < len(expected.text) ||
			text[:len(expected.text)] != expected.text ||
			diagnostic.Help !=
				"https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_" +
					expected.key ||
			len(diagnostic.Fixes) != 1 ||
			diagnostic.Fixes[0].Name != expected.fix ||
			diagnostic.Fixes[0].Safety != rules.FixSuggestion ||
			len(diagnostic.Fixes[0].Edits) == 0 {
			t.Fatalf("modernize diagnostic[%d] = %#v, text %q", index, diagnostic, text)
		}
	}
}

func TestModernizeReportsUpstreamSuiteForms(t *testing.T) {
	t.Parallel()

	assertModernize(
		t,
		runModernize(t, "1.26.0"),
		[]modernizeExpectation{
			{"i := 0; i < n; i++", "rangeint", "modernize-rangeint"},
			{"go func", "waitgroupgo", "modernize-waitgroupgo"},
			{"sort.Slice", "slicessort", "modernize-slicessort"},
			{"errors.As", "errorsastype", "modernize-errorsastype"},
			{"interface{}", "any", "modernize-any"},
		},
	)
}

func TestModernizeFollowsTheSourceGoVersion(t *testing.T) {
	t.Parallel()

	// errors.AsType needs Go 1.26, so a Go 1.25 module keeps errors.As.
	assertModernize(
		t,
		runModernize(t, "1.25.0"),
		[]modernizeExpectation{
			{"i := 0; i < n; i++", "rangeint", "modernize-rangeint"},
			{"go func", "waitgroupgo", "modernize-waitgroupgo"},
			{"sort.Slice", "slicessort", "modernize-slicessort"},
			{"interface{}", "any", "modernize-any"},
		},
	)
}

func runModernizeFiles(t *testing.T, files map[string]string) analysis.PackageResult {
	t.Helper()
	result, err := runModernizeFilesWithOptions(t, files, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.LoadDiagnostics) != 0 {
		t.Fatalf("modernize files load = %#v", result.LoadDiagnostics)
	}
	return result
}

// runModernizeFilesWithOptions runs modernize alone with the given rule
// options; nil keeps the defaults.
func runModernizeFilesWithOptions(
	t *testing.T,
	files map[string]string,
	options map[string]rules.OptionValue,
) (analysis.PackageResult, error) {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/modernizefiles\n\ngo 1.26.0\n",
	)
	for name, content := range files {
		writeFixture(t, filepath.Join(root, name), content)
	}
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	ruleOptions := map[string]rules.OptionSet{}
	if options != nil {
		ruleOptions["modernize"] = rules.NewOptionSet(options)
	}
	return runFixturePackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{"modernize": rules.SeverityWarn},
			RuleOptions: ruleOptions,
			SourceGoVersion: "go1.26",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
}

func modernizeDiagnostics(result analysis.PackageResult, base string) []rules.Diagnostic {
	for _, file := range result.Files {
		if filepath.Base(file.Path) == base {
			return file.Diagnostics
		}
	}
	return nil
}

// modernizeOmitzeroInput tags a struct-typed field omitempty, which
// encoding/json never omits.
const modernizeOmitzeroInput = "package sample\n\ntype Inner struct{ Value int }\n\ntype Outer struct {\n\tInner Inner `json:\"inner,omitempty\"`\n}\n"

func TestModernizeOffersEveryOmitzeroFixInUpstreamOrder(t *testing.T) {
	t.Parallel()

	result := runModernizeFiles(t, map[string]string{"sample.go": modernizeOmitzeroInput})
	diagnostics := modernizeDiagnostics(result, "sample.go")
	if len(diagnostics) != 1 ||
		diagnostics[0].MessageKey != "omitzero" ||
		len(diagnostics[0].Fixes) != 2 ||
		diagnostics[0].Fixes[0].Name != "modernize-omitzero" ||
		diagnostics[0].Fixes[0].Safety != rules.FixSuggestion ||
		diagnostics[0].Fixes[1].Name != "modernize-omitzero-replace" ||
		diagnostics[0].Fixes[1].Safety != rules.FixUnsafe {
		t.Fatalf("modernize omitzero diagnostics = %#v", diagnostics)
	}
	for name, tag := range
		map[string]string{
			"modernize-omitzero": "`json:\"inner\"`",
			"modernize-omitzero-replace": "`json:\"inner,omitzero\"`",
		} {
		fixed := applyModernizeFix(t, result, name)
		if !strings.Contains(fixed, tag) {
			t.Fatalf("%s fixed source = %q", name, fixed)
		}
		typeCheckModernizeSource(t, fixed)
	}
}

func TestModernizeOmitzeroAlternativesStayAmbiguousOnlyWhenBothAreAuthorized(t *testing.T) {
	t.Parallel()

	result := runModernizeFiles(t, map[string]string{"sample.go": modernizeOmitzeroInput})
	diagnostics := modernizeDiagnostics(result, "sample.go")
	selections, rejections := fixengine.Select(
		diagnostics,
		fixengine.SelectionOptions{AllowSuggestion: true},
	)
	if len(selections) != 1 ||
		selections[0].FixName != "modernize-omitzero" ||
		len(rejections) != 0 {
		t.Fatalf("suggestion selection = %#v, %#v", selections, rejections)
	}
	selections, rejections = fixengine.Select(
		diagnostics,
		fixengine.SelectionOptions{AllowUnsafe: true},
	)
	if len(selections) != 1 ||
		selections[0].FixName != "modernize-omitzero-replace" ||
		len(rejections) != 0 {
		t.Fatalf("unsafe-only selection = %#v, %#v", selections, rejections)
	}
	selections, rejections = fixengine.Select(
		diagnostics,
		fixengine.SelectionOptions{AllowSuggestion: true, AllowUnsafe: true},
	)
	if len(selections) != 0 ||
		len(rejections) != 2 ||
		rejections[0].Reason != fixengine.RejectionAmbiguous ||
		rejections[0].FixName != "modernize-omitzero" ||
		rejections[1].FixName != "modernize-omitzero-replace" {
		t.Fatalf("unsafe selection = %#v, %#v", selections, rejections)
	}
}

// applyModernizeFix applies the named fix of every diagnostic in a
// single-file result that offers it, with every fix class allowed.
func applyModernizeFix(t *testing.T, result analysis.PackageResult, name string) string {
	t.Helper()
	file, found := result.Sources.Lookup(result.Files[0].Path)
	if len(result.Files) != 1 || !found {
		t.Fatalf("modernize fix result = %#v", result)
	}
	selections := make([]fixengine.Selection, 0)
	for _, diagnostic := range result.Files[0].Diagnostics {
		for _, offered := range diagnostic.Fixes {
			if offered.Name == name {
				selections = append(
					selections,
					fixengine.Selection{Diagnostic: diagnostic, FixName: name},
				)
			}
		}
	}
	applied, err := fixengine.Coordinate(
		file,
		selections,
		fixengine.Options{
			AllowSuggestion: true,
			AllowUnsafe: true,
			Format: glippyformat.Options{Width: 100, TabWidth: 8, FitBudget: 10_000},
			PackageNames: result.Files[0].ImportNames,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(selections) == 0 ||
		len(applied.Rejected) != 0 ||
		len(applied.Applied) != len(selections) {
		t.Fatalf("modernize %s fix result = %#v", name, applied)
	}
	return string(applied.Bytes)
}

// typeCheckModernizeSource fails unless the single-file package source
// type-checks against the standard library.
func typeCheckModernizeSource(t *testing.T, program string) {
	t.Helper()
	files := token.NewFileSet()
	syntax, err := parser.ParseFile(files, "sample.go", program, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	config := types.Config{Importer: importer.Default()}
	if _, err := config.Check("sample", files, []*ast.File{syntax}, nil); err != nil {
		t.Fatalf("fixed source does not type-check: %v\n%s", err, program)
	}
}

func TestModernizeDropsFixesThatEditAnotherFile(t *testing.T) {
	t.Parallel()

	result := runModernizeFiles(
		t,
		map[string]string{
			"stats.go": "package sample\n\ntype stats struct{ hits int64 }\n",
			"use.go": "package sample\n\nimport \"sync/atomic\"\n\nfunc record(s *stats) { atomic.AddInt64(&s.hits, 1) }\n",
		},
	)
	diagnostics := modernizeDiagnostics(result, "stats.go")
	if len(diagnostics) != 1 ||
		diagnostics[0].MessageKey != "atomictypes" ||
		len(diagnostics[0].Fixes) != 0 {
		t.Fatalf("modernize cross-file diagnostics = %#v", diagnostics)
	}
}

func TestModernizeOffersAtomictypesFixesOnlyForLocalVariables(t *testing.T) {
	t.Parallel()

	result := runModernizeFiles(
		t,
		map[string]string{
			"stats.go": "package sample\n\nimport \"sync/atomic\"\n\nvar hits int64\n\nfunc record() { atomic.AddInt64(&hits, 1) }\n\nfunc count() int64 {\n\tvar local int64\n\tatomic.AddInt64(&local, 1)\n\treturn atomic.LoadInt64(&local)\n}\n",
			"stats_tagged.go": "//go:build integration\n\npackage sample\n\nfunc read() int64 { return hits }\n",
		},
	)
	diagnostics := modernizeDiagnostics(result, "stats.go")
	if len(diagnostics) != 2 {
		t.Fatalf("modernize atomictypes diagnostics = %#v", diagnostics)
	}
	for _, diagnostic := range diagnostics {
		if diagnostic.MessageKey != "atomictypes" {
			t.Fatalf("modernize atomictypes diagnostic = %#v", diagnostic)
		}
		local := strings.Contains(diagnostic.Message, "var local")
		if (local && len(diagnostic.Fixes) != 1) || (!local && len(diagnostic.Fixes) != 0) {
			t.Fatalf("modernize atomictypes fixes = %#v", diagnostic)
		}
	}
}

// An in-package test file is outside the non-test variant's pass, so an
// atomictypes fix there would leave the test's plain assignment to an
// atomic.Int64 and stop the test from compiling.
func TestModernizeKeepsPackageAtomictypesFixesOutWhenATestUsesTheVariable(t *testing.T) {
	t.Parallel()

	result := runModernizeFiles(
		t,
		map[string]string{
			"stats.go": "package sample\n\nimport \"sync/atomic\"\n\nvar hits int64\n\nfunc record() { atomic.AddInt64(&hits, 1) }\n",
			"stats_internal_test.go": "package sample\n\nimport \"testing\"\n\nfunc TestRecord(t *testing.T) {\n\thits = 0\n\trecord()\n}\n",
		},
	)
	diagnostics := modernizeDiagnostics(result, "stats.go")
	if len(diagnostics) != 1 ||
		diagnostics[0].MessageKey != "atomictypes" ||
		len(diagnostics[0].Fixes) != 0 {
		t.Fatalf("modernize package atomictypes diagnostics = %#v", diagnostics)
	}
}

func TestModernizeReadsNewexprFactsFromNonRootDependencies(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/modernizefiles\n\ngo 1.26.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "pointer", "pointer.go"),
		"package pointer\n\nfunc Ptr[T any](value T) *T { return &value }\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "app", "app.go"),
		"package app\n\nimport \"example.com/modernizefiles/pointer\"\n\nvar answer = pointer.Ptr(42)\n",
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
			Overrides: map[string]rules.Severity{"modernize": rules.SeverityWarn},
			SourceGoVersion: "go1.26",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./app"},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	diagnostics := modernizeDiagnostics(result, "app.go")
	if len(diagnostics) != 1 || diagnostics[0].MessageKey != "newexpr" {
		t.Fatalf(
			"modernize non-root newexpr diagnostics = %#v, load = %#v",
			diagnostics,
			result.LoadDiagnostics,
		)
	}
}

func TestModernizeUsesNewexprFactsFromDependencies(t *testing.T) {
	t.Parallel()

	result := runModernizeFiles(
		t,
		map[string]string{
			"pointer/pointer.go": "package pointer\n\n//go:fix inline\nfunc To(value int) *int { return new(value) }\n\nfunc From(value int) *int { return &value }\n",
			"sample.go": "package sample\n\nimport \"example.com/modernizefiles/pointer\"\n\nvar answer = pointer.From(42)\n",
		},
	)
	diagnostics := modernizeDiagnostics(result, "sample.go")
	if len(diagnostics) != 1 ||
		diagnostics[0].MessageKey != "newexpr" ||
		diagnostics[0].Message != "call of From(x) can be simplified to new(x)" ||
		len(diagnostics[0].Fixes) != 1 {
		t.Fatalf("modernize newexpr diagnostics = %#v", diagnostics)
	}
}

func TestModernizeIgnoresModernCode(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"slices"
	"sync"
)

func run(n int, values []int) {
	var group sync.WaitGroup
	for i := range n {
		group.Go(func() { _ = i })
	}
	group.Wait()
	slices.Sort(values)
	var value any = n
	_ = value
	for i := 0; i < n; i += 2 {
		_ = i
	}
}
`
	result := runOnePedanticRule(t, "modernize", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("modernize negative result = %#v", result.Files[0].Diagnostics)
	}
}

func TestModernizeHonorsSuppressionsGeneratedFilesAndTypeErrors(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/modernize\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "suppressed.go"),
		`package sample

func suppressed() {
	//glippy:ignore modernize -- kept for a generator that parses interface{}
	var value interface{} = 1
	_ = value
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "generated.go"),
		`// Code generated by fixture. DO NOT EDIT.
package sample

func generated() interface{} {
	var value interface{} = 1
	return value
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "invalid", "invalid.go"),
		`package invalid

func invalid() interface{} {
	var value interface{} = 1
	return value
}

var broken string = 1
`,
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
			Overrides: map[string]rules.Severity{"modernize": rules.SeverityError},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 3 || len(result.LoadDiagnostics) == 0 {
		t.Fatalf("modernize policy result = %#v", result)
	}
	for _, file := range result.Files {
		switch filepath.Base(file.Path) {
		case "suppressed.go":
			if len(file.Diagnostics) != 0 ||
				len(file.Suppressed) != 1 ||
				file.Suppressed[0].Diagnostic.RuleID != "modernize" ||
				file.Suppressed[0].Diagnostic.Severity != rules.SeverityError {
				t.Fatalf("suppressed modernize result = %#v", file)
			}
		case "generated.go", "invalid.go":
			if len(file.Diagnostics) != 0 || len(file.Suppressed) != 0 {
				t.Fatalf("excluded modernize result = %#v", file)
			}
		default:
			t.Fatalf("unexpected policy file %q", file.Path)
		}
	}
}

func TestModernizeMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	older, err := registry.ResolveOptions(
		rules.ResolveOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{"modernize": rules.SeverityWarn},
			SourceGoVersion: "go1.24",
		},
	)
	if err != nil || len(older) != 0 {
		t.Fatalf("go1.24 modernize selection = %#v, %v", older, err)
	}
	metadata, found := registry.Metadata("modernize")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetMigration}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireTypes ||
		!reflect.DeepEqual(metadata.NodeInterests, []rules.NodeKind{rules.NodeFile}) ||
		!reflect.DeepEqual(
			metadata.Categories,
			[]rules.Category{rules.CategoryMigration, rules.CategoryStyle},
		) ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		metadata.Fixes[0].Name != "modernize-any" ||
		metadata.Fixes[0].Safety != rules.FixSuggestion {
		t.Fatalf("modernize metadata = %#v, found = %v", metadata, found)
	}
	safety := make(map[string]rules.FixSafety, len(metadata.Fixes))
	names := make([]string, 0, len(metadata.Fixes))
	for _, fix := range metadata.Fixes {
		safety[fix.Name] = fix.Safety
		if fix.Safety == rules.FixSuggestion {
			names = append(names, strings.TrimPrefix(fix.Name, "modernize-"))
		}
	}
	if safety["modernize-omitzero"] != rules.FixSuggestion ||
		safety["modernize-omitzero-replace"] != rules.FixUnsafe {
		t.Fatalf("modernize omitzero fix safety = %#v", safety)
	}
	if len(metadata.Options) != 2 {
		t.Fatalf("modernize options = %#v", metadata.Options)
	}
	analyzers, excluded := metadata.Options[0], metadata.Options[1]
	if analyzers.Name != "analyzers" ||
		analyzers.Kind != rules.OptionStrings ||
		analyzers.Default == nil ||
		analyzers.Default.String() != rules.StringsOption(names).String() ||
		!reflect.DeepEqual(analyzers.Choices, names) ||
		excluded.Name != "exclude-analyzers" ||
		excluded.Kind != rules.OptionStrings ||
		excluded.Default == nil ||
		excluded.Default.String() != "[]" ||
		!reflect.DeepEqual(excluded.Choices, names) {
		t.Fatalf("modernize options = %#v", metadata.Options)
	}
}

// modernizeSelectionInput has one omitzero, one rangeint, and one any
// finding.
const modernizeSelectionInput = "package sample\n\ntype Inner struct{ Value int }\n\ntype Outer struct {\n\tInner Inner `json:\"inner,omitempty\"`\n}\n\nfunc count(n int) (total int) {\n\tfor i := 0; i < n; i++ {\n\t\ttotal += i\n\t}\n\treturn total\n}\n\nvar value interface{} = 1\n"

func modernizeKeys(diagnostics []rules.Diagnostic) []string {
	keys := make([]string, len(diagnostics))
	for index, diagnostic := range diagnostics {
		keys[index] = diagnostic.MessageKey
	}
	return keys
}

func TestModernizeAnalyzersOptionRunsOmitzeroAlone(t *testing.T) {
	t.Parallel()

	all := runModernizeFiles(t, map[string]string{"sample.go": modernizeSelectionInput})
	if got := modernizeKeys(modernizeDiagnostics(all, "sample.go"));
		!reflect.DeepEqual(got, []string{"omitzero", "rangeint", "any"}) {
		t.Fatalf("default modernize keys = %#v", got)
	}
	result, err := runModernizeFilesWithOptions(
		t,
		map[string]string{"sample.go": modernizeSelectionInput},
		map[string]rules.OptionValue{
			"analyzers": rules.StringsOption([]string{"omitzero"}),
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	diagnostics := modernizeDiagnostics(result, "sample.go")
	if !reflect.DeepEqual(modernizeKeys(diagnostics), []string{"omitzero"}) ||
		len(diagnostics[0].Fixes) != 2 ||
		diagnostics[0].Fixes[0].Name != "modernize-omitzero" {
		t.Fatalf("omitzero-only diagnostics = %#v", diagnostics)
	}
	fixed := applyAllSuggestedFixes(t, result)
	if strings.Contains(fixed, "omitempty") ||
		!strings.Contains(fixed, "for i := 0; i < n; i++") ||
		!strings.Contains(fixed, "interface{}") {
		t.Fatalf("omitzero-only fixed source = %q", fixed)
	}
}

func TestModernizeExcludeAnalyzersOptionDropsTheNamedAnalyzers(t *testing.T) {
	t.Parallel()

	result, err := runModernizeFilesWithOptions(
		t,
		map[string]string{"sample.go": modernizeSelectionInput},
		map[string]rules.OptionValue{
			"exclude-analyzers": rules.StringsOption([]string{"rangeint", "any"}),
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if got := modernizeKeys(modernizeDiagnostics(result, "sample.go"));
		!reflect.DeepEqual(got, []string{"omitzero"}) {
		t.Fatalf("excluded modernize keys = %#v", got)
	}
}

func TestModernizeExcludedNewexprReportsNothing(t *testing.T) {
	t.Parallel()

	files := map[string]string{
		"pointer/pointer.go": "package pointer\n\n//go:fix inline\nfunc To(value int) *int { return new(value) }\n\nfunc From(value int) *int { return &value }\n",
		"sample.go": "package sample\n\nimport \"example.com/modernizefiles/pointer\"\n\nvar answer = pointer.From(42)\n",
	}
	excluded, err := runModernizeFilesWithOptions(
		t,
		files,
		map[string]rules.OptionValue{
			"exclude-analyzers": rules.StringsOption([]string{"newexpr"}),
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if diagnostics := modernizeDiagnostics(excluded, "sample.go"); len(diagnostics) != 0 {
		t.Fatalf("excluded newexpr diagnostics = %#v", diagnostics)
	}
	selected, err := runModernizeFilesWithOptions(
		t,
		files,
		map[string]rules.OptionValue{"analyzers": rules.StringsOption([]string{"newexpr"})},
	)
	if err != nil {
		t.Fatal(err)
	}
	if got := modernizeKeys(modernizeDiagnostics(selected, "sample.go"));
		!reflect.DeepEqual(got, []string{"newexpr"}) {
		t.Fatalf("selected newexpr keys = %#v", got)
	}
}

func TestModernizeRejectsUnknownAndEmptyAnalyzerSelections(t *testing.T) {
	t.Parallel()

	files := map[string]string{"sample.go": modernizeSelectionInput}
	_, err := runModernizeFilesWithOptions(
		t,
		files,
		map[string]rules.OptionValue{"analyzers": rules.StringsOption([]string{"omitzer"})},
	)
	if err == nil ||
		!strings.Contains(
			err.Error(),
			`rule "modernize" option "analyzers" has unknown value "omitzer"; want one of any, `,
		) {
		t.Fatalf("unknown analyzer error = %v", err)
	}
	_, err = runModernizeFilesWithOptions(
		t,
		files,
		map[string]rules.OptionValue{
			"exclude-analyzers": rules.StringsOption([]string{"omitzero", "bogus"}),
		},
	)
	if err == nil ||
		!strings.Contains(
			err.Error(),
			`option "exclude-analyzers" has unknown value "bogus"`,
		) {
		t.Fatalf("unknown excluded analyzer error = %v", err)
	}
	for _, options := range
		[]map[string]rules.OptionValue{
			{"analyzers": rules.StringsOption([]string{})},
			{
				"analyzers": rules.StringsOption([]string{"omitzero"}),
				"exclude-analyzers": rules.StringsOption([]string{"omitzero"}),
			},
		} {
		_, err = runModernizeFilesWithOptions(t, files, options)
		if err == nil ||
			!strings.Contains(
				err.Error(),
				`rule "modernize" options: modernize analyzers and exclude-analyzers leave no analyzer to run`,
			) {
			t.Fatalf("empty selection %#v error = %v", options, err)
		}
	}
	_, err = runModernizeFilesWithOptions(
		t,
		files,
		map[string]rules.OptionValue{
			"analyzers": rules.StringsOption([]string{"omitzero", "omitzero"}),
		},
	)
	if err == nil ||
		!strings.Contains(
			err.Error(),
			`option "analyzers" has duplicate value "omitzero"`,
		) {
		t.Fatalf("duplicate analyzer error = %v", err)
	}
}
