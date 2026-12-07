package rulecatalog_test

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestRedundantLoopVariableCopyReportsFirstStatementCopies(t *testing.T) {
	t.Parallel()

	input := `package sample

func run(items []string, table map[string]int, handle func(string)) {
	for _, item := range items {
		item := item
		go handle(item)
	}
	for key, value := range table {
		key, value := key, value
		_, _ = key, value
	}
	for index := 0; index < 3; index++ {
		index := index
		defer func() { _ = index }()
	}
	for _, item := range items {
		item := item // keep for older toolchains
		handle(item)
	}
	for _, item := range items {
		// capture the range variable
		item := item
		handle(item)
	}
}
`
	result := runOnePedanticRule(t, "redundant-loop-variable-copy", input)
	assertRuleRanges(
		t,
		input,
		result,
		"redundant-loop-variable-copy",
		"redundant-loop-variable-copy",
		[]string{
			"item := item",
			"key, value := key, value",
			"index := index",
			"item := item",
			"item := item",
		},
	)
	wantNames := []string{"item", "key, value", "index", "item", "item"}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message !=
			"copying loop variable " +
				wantNames[index] +
				" is redundant since Go 1.22 gives each iteration its own variable" ||
			diagnostic.Help != "remove the copy" {
			t.Fatalf(
				"redundant-loop-variable-copy diagnostic[%d] = %#v",
				index,
				diagnostic,
			)
		}
		if index >= 3 {
			if len(diagnostic.Fixes) != 0 ||
				len(diagnostic.WithheldFixes) != 1 ||
				diagnostic.WithheldFixes[0].Name != "remove-loop-variable-copy" ||
				diagnostic.WithheldFixes[0].Reason != rules.FixWithheldComments {
				t.Fatalf(
					"commented redundant-loop-variable-copy diagnostic = %#v",
					diagnostic,
				)
			}
			continue
		}
		if len(diagnostic.Fixes) != 1 ||
			diagnostic.Fixes[0].Name != "remove-loop-variable-copy" ||
			diagnostic.Fixes[0].Safety != rules.FixSafe ||
			len(diagnostic.Fixes[0].Edits) != 1 ||
			diagnostic.Fixes[0].Edits[0].NewText != "" ||
			diagnostic.Fixes[0].Edits[0].Range != diagnostic.Range {
			t.Fatalf("redundant-loop-variable-copy fix[%d] = %#v", index, diagnostic)
		}
	}
}

func TestRedundantLoopVariableCopyIgnoresNeededCopiesAndOtherShapes(t *testing.T) {
	t.Parallel()

	input := `package sample

type counter struct{ value int }

func (c *counter) Inc() { c.value++ }

func transform(value string) (string, error) { return value, nil }

func run(items []string, counters []counter, handle func(string)) {
	outer := "x"
	for _, item := range items {
		pointer := &item
		item := item
		*pointer = "changed"
		_ = item
	}
	for _, item := range items {
		other := item
		_ = other
	}
	for _, item := range items {
		outer := outer
		_, _ = item, outer
	}
	var item string
	for _, item = range items {
		item := item
		_ = item
	}
	for index := 0; index < 3; index++ {
		index := index
		index++
	}
	for index := 0; index < 3; index++ {
		index := index
		index = 5
		_ = index
	}
	for index := 0; index < 3; index++ {
		index := index
		_ = &index
	}
	for _, item := range items {
		item := item
		defer func() { _ = item }()
		item, err := transform(item)
		_ = err
	}
	for index := 0; index < 3; index++ {
		index := index
		index, err := index+1, error(nil)
		_, _ = index, err
	}
	for index, pointer := 0, (*int)(nil); index < 3; pointer, index = &index, index+1 {
		index := index
		_, _ = index, pointer
	}
	for index := 0; index < 3; index = func() int { return index + 1 }() {
		index := index
		_ = index
	}
	for values := [3]int{3, 1, 2}; values[0] > 1; {
		values := values
		values[:][0]--
	}
	for current := (counter{}); current.value < 3; current.Inc() {
		current := current
		current.Inc()
	}
	for index, limit := 0, 3; index < limit; index++ {
		index, limit := index, 4
		_, _ = index, limit
	}
	for range items {
	}
	for _, item := range items {
		item, extra := item, 1
		_, _ = item, extra
	}
}
`
	result := runOnePedanticRule(t, "redundant-loop-variable-copy", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("redundant-loop-variable-copy negative result = %#v", result)
	}
}

func TestRedundantLoopVariableCopyIgnoresFilesBeforeGo122(t *testing.T) {
	t.Parallel()

	input := `//go:build go1.21

package sample

func run(items []string, handle func(string)) {
	for _, item := range items {
		item := item
		go handle(item)
	}
}
`
	result := runOnePedanticRule(t, "redundant-loop-variable-copy", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("go1.21 redundant-loop-variable-copy result = %#v", result)
	}
}

func TestRedundantLoopVariableCopyHonorsSuppressionsGeneratedFilesAndTypeErrors(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/loopcopy\n\ngo 1.25.0\n")
	writeFixture(
		t,
		filepath.Join(root, "suppressed.go"),
		`package sample

func suppressed(items []string) {
	for _, item := range items {
		//glippy:ignore redundant-loop-variable-copy -- mirrors the published tutorial
		item := item
		_ = item
	}
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "generated.go"),
		`// Code generated by fixture. DO NOT EDIT.
package sample

func generated(items []string) {
	for _, item := range items {
		item := item
		_ = item
	}
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "invalid", "invalid.go"),
		`package invalid

func invalid(items []string) {
	var broken string = 1
	_ = broken
	for _, item := range items {
		item := item
		_ = item
	}
}
`,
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
			Overrides: map[string]rules.Severity{
				"redundant-loop-variable-copy": rules.SeverityError,
			},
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
		t.Fatalf("redundant-loop-variable-copy policy result = %#v", result)
	}
	for _, file := range result.Files {
		switch filepath.Base(file.Path) {
		case "suppressed.go":
			if len(file.Diagnostics) != 0 ||
				len(file.Suppressed) != 1 ||
				file.Suppressed[0].Diagnostic.RuleID !=
					"redundant-loop-variable-copy" ||
				file.Suppressed[0].Diagnostic.Severity != rules.SeverityError {
				t.Fatalf(
					"suppressed redundant-loop-variable-copy result = %#v",
					file,
				)
			}
		case "generated.go", "invalid.go":
			if len(file.Diagnostics) != 0 || len(file.Suppressed) != 0 {
				t.Fatalf("excluded redundant-loop-variable-copy result = %#v", file)
			}
		default:
			t.Fatalf("unexpected policy file %q", file.Path)
		}
	}
}

func TestRedundantLoopVariableCopyMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	older, err := registry.ResolveOptions(
		rules.ResolveOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"redundant-loop-variable-copy": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.24",
		},
	)
	if err != nil || len(older) != 0 {
		t.Fatalf("go1.24 redundant-loop-variable-copy selection = %#v, %v", older, err)
	}
	metadata, found := registry.Metadata("redundant-loop-variable-copy")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetStyle}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireTypes ||
		!reflect.DeepEqual(
			metadata.NodeInterests,
			[]rules.NodeKind{rules.NodeForStmt, rules.NodeRangeStmt},
		) ||
		!reflect.DeepEqual(
			metadata.Categories,
			[]rules.Category{rules.CategoryStyle, rules.CategoryComplexity},
		) ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		len(metadata.Fixes) != 1 ||
		metadata.Fixes[0].Name != "remove-loop-variable-copy" ||
		metadata.Fixes[0].Safety != rules.FixSafe {
		t.Fatalf("redundant-loop-variable-copy metadata = %#v, found = %v", metadata, found)
	}
}

func TestRedundantLoopVariableCopyRejectsMissingTypeInformation(t *testing.T) {
	t.Parallel()

	rule := rules.NewRedundantLoopVariableCopyRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, nil) = %#v, %v", findings, err)
	}
}

func BenchmarkRedundantLoopVariableCopyPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"redundant-loop-variable-copy",
		"package sample\nfunc run(items []string) { for _, item := range items { item := item; _ = item } }\n",
	)
}
