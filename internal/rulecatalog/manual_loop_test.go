package rulecatalog_test

import (
	"context"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	fixengine "github.com/faustbrian/glippy/internal/fix"
	glippyformat "github.com/faustbrian/glippy/internal/format"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

// manualLoopCase is one expected diagnostic of a manual loop rule: the loop
// header that starts it, and the fix it offers or withholds.
type manualLoopCase struct {
	header string
	fix string
	safety rules.FixSafety
	text string
	withheld bool
}

// checkManualLoopDiagnostics runs one rule on the input and checks each
// diagnostic, in order, against the expected loops.
func checkManualLoopDiagnostics(
	t *testing.T,
	ruleID string,
	input string,
	want []manualLoopCase,
) analysis.PackageResult {
	t.Helper()
	result := runOnePedanticRule(t, ruleID, input)
	if len(result.LoadDiagnostics) != 0 || len(result.Files) != 1 {
		t.Fatalf("%s result = %#v", ruleID, result)
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		for _, diagnostic := range diagnostics {
			t.Logf(
				"diagnostic at %q",
				input[diagnostic.Range.Start:diagnostic.Range.End],
			)
		}
		t.Fatalf("%s reported %d loops, want %d", ruleID, len(diagnostics), len(want))
	}
	searchFrom := 0
	for index, diagnostic := range diagnostics {
		expected := want[index]
		start := strings.Index(input[searchFrom:], expected.header)
		if start < 0 {
			t.Fatalf("missing loop %q", expected.header)
		}
		start += searchFrom
		searchFrom = start + len(expected.header)
		if diagnostic.RuleID != ruleID ||
			diagnostic.MessageKey != ruleID ||
			diagnostic.Message == "" ||
			diagnostic.Help == "" ||
			diagnostic.Range.Start != start ||
			!strings.HasSuffix(input[start:diagnostic.Range.End], "}") {
			t.Fatalf("%s diagnostic[%d] = %#v", ruleID, index, diagnostic)
		}
		switch {
		case expected.withheld:
			if len(diagnostic.Fixes) != 0 ||
				len(diagnostic.WithheldFixes) != 1 ||
				diagnostic.WithheldFixes[0].Name != expected.fix ||
				diagnostic.WithheldFixes[0].Reason != rules.FixWithheldComments {
				t.Fatalf(
					"%s withheld diagnostic[%d] = %#v",
					ruleID,
					index,
					diagnostic,
				)
			}
		case expected.fix == "":
			if len(diagnostic.Fixes) != 0 || len(diagnostic.WithheldFixes) != 0 {
				t.Fatalf(
					"%s fixless diagnostic[%d] = %#v",
					ruleID,
					index,
					diagnostic,
				)
			}
		default:
			if len(diagnostic.Fixes) != 1 ||
				len(diagnostic.WithheldFixes) != 0 ||
				diagnostic.Fixes[0].Name != expected.fix ||
				diagnostic.Fixes[0].Safety != expected.safety ||
				len(diagnostic.Fixes[0].Edits) != 1 ||
				diagnostic.Fixes[0].Edits[0].Range != diagnostic.Range ||
				diagnostic.Fixes[0].Edits[0].NewText != expected.text {
				t.Fatalf("%s fixed diagnostic[%d] = %#v", ruleID, index, diagnostic)
			}
		}
	}
	return result
}

// applyManualLoopFixes applies every offered fix of one result, safe fixes
// only or suggestions as well, and returns the coordinated source.
func applyManualLoopFixes(
	t *testing.T,
	result analysis.PackageResult,
	suggestions bool,
) (string, int) {
	t.Helper()
	file, found := result.Sources.Lookup(result.Files[0].Path)
	if !found {
		t.Fatal("manual loop source is missing")
	}
	var selections []fixengine.Selection
	for _, diagnostic := range result.Files[0].Diagnostics {
		for _, fix := range diagnostic.Fixes {
			selections = append(
				selections,
				fixengine.Selection{Diagnostic: diagnostic, FixName: fix.Name},
			)
		}
	}
	coordinated, err := fixengine.Coordinate(
		file,
		selections,
		fixengine.Options{
			AllowSuggestion: suggestions,
			Format: glippyformat.Options{Width: 100, TabWidth: 8, FitBudget: 10_000},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return string(coordinated.Bytes), len(coordinated.Applied)
}

// requireManualLoopCompiles checks that fixed source type-checks and that the
// rule no longer reports the replaced loops.
func requireManualLoopCompiles(t *testing.T, ruleID, fixed string, remaining int) {
	t.Helper()
	result := runOnePedanticRule(t, ruleID, fixed)
	if len(result.LoadDiagnostics) != 0 ||
		len(result.Files) != 1 ||
		len(result.Files[0].Diagnostics) != remaining {
		t.Fatalf("fixed %s result = %#v\n%s", ruleID, result, fixed)
	}
}

// runManualLoopProgram runs a main package and returns its output, so a test
// can compare a program before and after its loops are replaced.
func runManualLoopProgram(t *testing.T, program string) string {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/manualloop\n\ngo 1.25.0\n",
	)
	writeFixture(t, filepath.Join(root, "main.go"), program)
	command := exec.Command("go", "run", ".")
	command.Dir = root
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("go run: %v\n%s", err, output)
	}
	return string(output)
}

// requireManualLoopKeepsBehavior applies the fixes to a main package and
// checks that the fixed program prints what the original printed.
func requireManualLoopKeepsBehavior(t *testing.T, ruleID, program string, fixes int) {
	t.Helper()
	result := runOnePedanticRule(t, ruleID, program)
	fixed, applied := applyManualLoopFixes(t, result, true)
	if applied != fixes {
		t.Fatalf("%s applied %d fixes, want %d\n%s", ruleID, applied, fixes, fixed)
	}
	before := runManualLoopProgram(t, program)
	after := runManualLoopProgram(t, fixed)
	if before != after || before == "" {
		t.Fatalf("%s changed output from %q to %q\n%s", ruleID, before, after, fixed)
	}
}

// requireManualLoopPolicy checks that a rule honors suppressions, skips
// generated files and skips packages with type errors.
func requireManualLoopPolicy(t *testing.T, ruleID, loop string) {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/manualloop\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "suppressed.go"),
		"package sample\n\nfunc suppressed(n, offset int, bs, x, y []int) {\n\t//glippy:ignore " +
			ruleID +
			" -- kept for the benchmark comparison\n" +
			loop +
			"}\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "generated.go"),
		"// Code generated by fixture. DO NOT EDIT.\npackage sample\n\nfunc generated(n, offset int, bs, x, y []int) {\n" +
			loop +
			"}\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "invalid", "invalid.go"),
		"package invalid\n\nfunc invalid(n, offset int, bs, x, y []int) {\n\tvar broken string = 1\n\t_ = broken\n" +
			loop +
			"}\n",
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{ruleID: rules.SeverityError},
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
		t.Fatalf("%s policy result = %#v", ruleID, result)
	}
	for _, file := range result.Files {
		switch filepath.Base(file.Path) {
		case "suppressed.go":
			if len(file.Diagnostics) != 0 ||
				len(file.Suppressed) != 1 ||
				file.Suppressed[0].Diagnostic.RuleID != ruleID ||
				file.Suppressed[0].Diagnostic.Severity != rules.SeverityError {
				t.Fatalf("suppressed %s result = %#v", ruleID, file)
			}
		case "generated.go", "invalid.go":
			if len(file.Diagnostics) != 0 || len(file.Suppressed) != 0 {
				t.Fatalf("excluded %s result = %#v", ruleID, file)
			}
		default:
			t.Fatalf("unexpected policy file %q", file.Path)
		}
	}
}

// requireManualLoopMetadata checks the registration shared by the manual loop
// rules.
func requireManualLoopMetadata(
	t *testing.T,
	ruleID string,
	interests []rules.NodeKind,
	fixes []rules.FixMetadata,
) {
	t.Helper()
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	older, err := registry.ResolveOptions(
		rules.ResolveOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{ruleID: rules.SeverityWarn},
			SourceGoVersion: "go1.24",
		},
	)
	if err != nil || len(older) != 0 {
		t.Fatalf("go1.24 %s selection = %#v, %v", ruleID, older, err)
	}
	metadata, found := registry.Metadata(ruleID)
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		len(metadata.Presets) != 1 ||
		metadata.Presets[0] != rules.PresetStyle ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireTypes ||
		!equalSlices(metadata.NodeInterests, interests) ||
		!equalSlices(
			metadata.Categories,
			[]rules.Category{rules.CategoryStyle, rules.CategoryComplexity},
		) ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		!strings.Contains(metadata.Documentation, "This is Staticcheck's S10") ||
		len(metadata.KnownLimitations) == 0 ||
		len(metadata.Examples) == 0 ||
		len(metadata.Fixes) != len(fixes) {
		t.Fatalf("%s metadata = %#v, found = %v", ruleID, metadata, found)
	}
	for index, fix := range fixes {
		if metadata.Fixes[index].Name != fix.Name ||
			metadata.Fixes[index].Safety != fix.Safety ||
			metadata.Fixes[index].Description == "" {
			t.Fatalf("%s fix[%d] = %#v", ruleID, index, metadata.Fixes[index])
		}
	}
}

func equalSlices[E comparable](first, second []E) bool {
	if len(first) != len(second) {
		return false
	}
	for index := range first {
		if first[index] != second[index] {
			return false
		}
	}
	return true
}

// requireManualLoopRuleErrors checks the errors a manual loop rule returns
// for a missing context, an unsupported node, and a loop whose positions
// belong to another source file.
func requireManualLoopRuleErrors(
	t *testing.T,
	rule rules.TypesRule,
	loop ast.Node,
	program string,
) {
	t.Helper()
	if findings, err := rule.RunTypes(nil, loop); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, loop) = %#v, %v", findings, err)
	}
	fileSet := token.NewFileSet()
	syntax, err := parser.ParseFile(fileSet, "sample.go", program, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{
		Types: make(map[ast.Expr]types.TypeAndValue),
		Defs: make(map[*ast.Ident]types.Object),
		Uses: make(map[*ast.Ident]types.Object),
		Selections: make(map[*ast.SelectorExpr]*types.Selection),
	}
	package_, err := (&types.Config{
		Importer: importer.Default(),
	}).Check("sample", fileSet, []*ast.File{syntax}, info)
	if err != nil {
		t.Fatal(err)
	}
	elsewhere, err := source.Load("elsewhere.go", []byte(program))
	if err != nil {
		t.Fatal(err)
	}
	ctx := rules.NewTypesContext(
		elsewhere,
		syntax,
		fileSet,
		"sample",
		package_,
		info,
		false,
		rules.OptionSet{},
		nil,
	)
	if findings, err := rule.RunTypes(ctx, &ast.BadStmt{}); err == nil || findings != nil {
		t.Fatalf("RunTypes(ctx, bad statement) = %#v, %v", findings, err)
	}
	var target ast.Node
	ast.Inspect(
		syntax,
		func(node ast.Node) bool {
			switch node.(type) {
			case *ast.RangeStmt, *ast.ForStmt:
				if target == nil {
					target = node
				}
			}
			return target == nil
		},
	)
	if findings, err := rule.RunTypes(ctx, target); err == nil || findings != nil {
		t.Fatalf("RunTypes(ctx, loop in another file) = %#v, %v", findings, err)
	}
}
