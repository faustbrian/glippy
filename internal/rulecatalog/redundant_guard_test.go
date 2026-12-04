package rulecatalog_test

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

var redundantGuardRuleIDs = []string{
	"redundant-range-guard",
	"redundant-delete-guard",
	"redundant-map-access-guard",
}

type redundantGuardWant struct {
	line int
	fix string
	withheld bool
	suggestion bool
}

// checkRedundantGuardDiagnostics compares each diagnostic's start line, its
// safe fix replacement, or its withheld comment fix with the expectations.
func checkRedundantGuardDiagnostics(
	t *testing.T,
	ruleID string,
	fixName string,
	message string,
	input string,
	result analysis.PackageResult,
	want []redundantGuardWant,
) {
	t.Helper()
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != len(want) {
		t.Fatalf("%s result = %#v", ruleID, result)
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		expected := want[index]
		line := strings.Count(input[:diagnostic.Range.Start], "\n") + 1
		if diagnostic.RuleID != ruleID ||
			diagnostic.MessageKey != ruleID ||
			diagnostic.Message != message ||
			diagnostic.Help == "" ||
			line != expected.line ||
			!strings.HasPrefix(input[diagnostic.Range.Start:], "if ") ||
			!strings.HasSuffix(input[:diagnostic.Range.End], "}") {
			t.Fatalf(
				"%s diagnostic[%d] at line %d = %#v",
				ruleID,
				index,
				line,
				diagnostic,
			)
		}
		switch {
		case expected.withheld:
			if len(diagnostic.Fixes) != 0 ||
				len(diagnostic.WithheldFixes) != 1 ||
				diagnostic.WithheldFixes[0].Name != fixName ||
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
					"%s unfixed diagnostic[%d] = %#v",
					ruleID,
					index,
					diagnostic,
				)
			}
		default:
			name, safety := fixName, rules.FixSafe
			if expected.suggestion {
				name, safety = "append-without-guard", rules.FixSuggestion
			}
			if len(diagnostic.WithheldFixes) != 0 ||
				len(diagnostic.Fixes) != 1 ||
				diagnostic.Fixes[0].Name != name ||
				diagnostic.Fixes[0].Safety != safety ||
				len(diagnostic.Fixes[0].Edits) != 1 ||
				diagnostic.Fixes[0].Edits[0].Range != diagnostic.Range ||
				diagnostic.Fixes[0].Edits[0].NewText != expected.fix {
				t.Fatalf(
					"%s fixed diagnostic[%d] = %#v, want replacement %q",
					ruleID,
					index,
					diagnostic,
					expected.fix,
				)
			}
		}
	}
}

// applyRedundantGuardFixes applies every offered fix, checks that the fixed
// package still type-checks, and returns the fixed source and the rule's
// diagnostics on it.
func applyRedundantGuardFixes(
	t *testing.T,
	ruleID string,
	input string,
	result analysis.PackageResult,
) (string, analysis.PackageResult) {
	t.Helper()
	var edits []rules.Edit
	for _, diagnostic := range result.Files[0].Diagnostics {
		for _, fix := range diagnostic.Fixes {
			edits = append(edits, fix.Edits...)
		}
	}
	slices.SortFunc(
		edits,
		func(left, right rules.Edit) int {
			return right.Range.Start - left.Range.Start
		},
	)
	fixed := input
	for _, edit := range edits {
		fixed = fixed[:edit.Range.Start] + edit.NewText + fixed[edit.Range.End:]
	}
	return fixed, runOnePedanticRule(t, ruleID, fixed)
}

func TestRedundantGuardRulesRejectInvalidInvocations(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	for _, ruleID := range redundantGuardRuleIDs {
		rule, found := registry.Lookup(ruleID)
		if !found {
			t.Fatalf("%s is not registered", ruleID)
		}
		typed, ok := rule.(rules.TypesRule)
		if !ok {
			t.Fatalf("%s is not a types rule", ruleID)
		}
		if _, err := typed.RunTypes(nil, &ast.BadStmt{}); err == nil {
			t.Fatalf("%s accepted a non-if node", ruleID)
		}
		if _, err := typed.RunTypes(nil, &ast.IfStmt{}); err == nil {
			t.Fatalf("%s accepted a missing types context", ruleID)
		}
	}
}

func TestRedundantGuardRulesReportUnmappedPositions(t *testing.T) {
	t.Parallel()

	fileSet := token.NewFileSet()
	syntax, err := parser.ParseFile(
		fileSet,
		"sample.go",
		`package sample

func run(values []int, counts map[string]int, key string) {
	if values != nil {
		for range values {
		}
	}
	if _, ok := counts[key]; ok {
		delete(counts, key)
	}
	if _, ok := counts[key]; ok {
		counts[key]++
	} else {
		counts[key] = 1
	}
}
`,
		0,
	)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{
		Types: map[ast.Expr]types.TypeAndValue{},
		Defs: map[*ast.Ident]types.Object{},
		Uses: map[*ast.Ident]types.Object{},
	}
	package_, err := (&types.Config{}).Check("sample", fileSet, []*ast.File{syntax}, info)
	if err != nil {
		t.Fatal(err)
	}
	ctx := rules.NewTypesContext(
		nil,
		syntax,
		fileSet,
		"sample",
		package_,
		info,
		false,
		rules.OptionSet{},
		nil,
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	statements := syntax.Decls[0].(*ast.FuncDecl).Body.List
	for index, ruleID := range redundantGuardRuleIDs {
		rule, _ := registry.Lookup(ruleID)
		findings, err := rule.(rules.TypesRule).RunTypes(ctx, statements[index])
		if err == nil || findings != nil {
			t.Fatalf("%s without source = %#v, %v", ruleID, findings, err)
		}
	}
}

func TestRedundantGuardRulesHonorSuppressionsGeneratedFilesAndTypeErrors(t *testing.T) {
	t.Parallel()

	body := `
	if values != nil {
		for range values {
		}
	}
	if _, ok := counts[key]; ok {
		delete(counts, key)
	}
	if _, ok := counts[key]; ok {
		counts[key]++
	} else {
		counts[key] = 1
	}
`
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/redundantguard\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "suppressed.go"),
		`package sample

func suppressed(values []int, counts map[string]int, key string) {
	//glippy:ignore redundant-range-guard -- kept for a later channel migration
	if values != nil {
		for range values {
		}
	}
	//glippy:ignore redundant-delete-guard -- mirrors the documented protocol
	if _, ok := counts[key]; ok {
		delete(counts, key)
	}
	//glippy:ignore redundant-map-access-guard -- mirrors the documented protocol
	if _, ok := counts[key]; ok {
		counts[key]++
	} else {
		counts[key] = 1
	}
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "generated.go"),
		"// Code generated by fixture. DO NOT EDIT.\npackage sample\n\n" +
			"func generated(values []int, counts map[string]int, key string) {" +
			body +
			"}\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "invalid", "invalid.go"),
		"package invalid\n\nfunc invalid(values []int, counts map[string]int, key string) {\n" +
			"\tvar broken string = 1\n\t_ = broken" +
			body +
			"}\n",
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	overrides := map[string]rules.Severity{}
	for _, ruleID := range redundantGuardRuleIDs {
		overrides[ruleID] = rules.SeverityError
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: overrides,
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
		t.Fatalf("redundant guard policy result = %#v", result)
	}
	for _, file := range result.Files {
		switch filepath.Base(file.Path) {
		case "suppressed.go":
			if len(file.Diagnostics) != 0 || len(file.Suppressed) != 3 {
				t.Fatalf("suppressed redundant guard result = %#v", file)
			}
			for index, suppressed := range file.Suppressed {
				if suppressed.Diagnostic.RuleID != redundantGuardRuleIDs[index] ||
					suppressed.Diagnostic.Severity != rules.SeverityError {
					t.Fatalf(
						"suppressed redundant guard[%d] = %#v",
						index,
						suppressed,
					)
				}
			}
		case "generated.go", "invalid.go":
			if len(file.Diagnostics) != 0 || len(file.Suppressed) != 0 {
				t.Fatalf("excluded redundant guard result = %#v", file)
			}
		default:
			t.Fatalf("unexpected policy file %q", file.Path)
		}
	}
}

func TestRedundantGuardRulesMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	staticcheck := map[string]string{
		"redundant-range-guard": "S1031",
		"redundant-delete-guard": "S1033",
		"redundant-map-access-guard": "S1036",
	}
	for _, ruleID := range redundantGuardRuleIDs {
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
			!slices.Equal(metadata.Presets, []rules.Preset{rules.PresetStyle}) ||
			metadata.Requirement != rules.RequireTypes ||
			!slices.Equal(metadata.NodeInterests, []rules.NodeKind{rules.NodeIfStmt}) ||
			len(metadata.Fixes) == 0 ||
			metadata.MinimumGoVersion != "1.25" ||
			!slices.Equal(
				metadata.Categories,
				[]rules.Category{rules.CategoryStyle, rules.CategoryComplexity},
			) ||
			metadata.RunOnGenerated ||
			metadata.RunDespiteTypeErrors ||
			metadata.Fixes[0].Safety != rules.FixSafe ||
			!strings.Contains(
				metadata.Documentation,
				"Staticcheck's " + staticcheck[ruleID] + ".",
			) {
			t.Fatalf("%s metadata = %#v, found = %v", ruleID, metadata, found)
		}
	}
}
