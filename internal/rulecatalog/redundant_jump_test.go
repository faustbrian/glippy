package rulecatalog_test

import (
	"context"
	"go/ast"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

const redundantJumpPositives = `package sample

func cases(x int, v any) {
	switch x {
	case 1:
		println()
		break
	case 2:
		println() // trailing
		break
	case 3:
		println(); break
	case 4:
		println() /* first */ /* second */
		break
	}
	switch v.(type) {
	case int:
		println()
		break
	}
}

func plain() {
	println()
	return
}

func only() {
	return
}

func oneLine() { return }

func unreachable() {
	return
	println()
	return
}

func literal() {
	_ = func() {
		return
	}
}

func nested(xs []int, v any) {
	for range xs {
		if len(xs) > 0 {
			switch len(xs) {
			case 1:
				println()
				break
			}
		}
		switch v.(type) {
		case int:
			println()
			break
		}
	}
}
`

func TestRedundantJumpReportsFinalBreaksAndReturnsWithSafeFixes(t *testing.T) {
	t.Parallel()

	result := runRedundantJump(t, redundantJumpPositives)
	want := []struct {
		marker string
		removed string
		keyword string
	}{
		{marker: "println()\n\t\tbreak", removed: "\n\t\tbreak", keyword: "break"},
		{marker: "// trailing\n\t\tbreak", removed: "\n\t\tbreak", keyword: "break"},
		{marker: "println(); break", removed: "; break", keyword: "break"},
		{marker: "/* second */\n\t\tbreak", removed: "\n\t\tbreak", keyword: "break"},
		{marker: "println()\n\t\tbreak", removed: "\n\t\tbreak", keyword: "break"},
		{marker: "println()\n\treturn", removed: "\n\treturn", keyword: "return"},
		{marker: "only() {\n\treturn", removed: "\n\treturn", keyword: "return"},
		{marker: "oneLine() { return", removed: " return", keyword: "return"},
		{marker: "println()\n\treturn", removed: "\n\treturn", keyword: "return"},
		{marker: "func() {\n\t\treturn", removed: "\n\t\treturn", keyword: "return"},
		{marker: "println()\n\t\t\t\tbreak", removed: "\n\t\t\t\tbreak", keyword: "break"},
		{marker: "println()\n\t\t\tbreak", removed: "\n\t\t\tbreak", keyword: "break"},
	}
	diagnostics := result.Files[0].Diagnostics
	if len(result.Files) != 1 || len(diagnostics) != len(want) {
		t.Fatalf("redundant-jump result = %#v", result)
	}
	searchFrom := 0
	for index, diagnostic := range diagnostics {
		expected := want[index]
		found := strings.Index(redundantJumpPositives[searchFrom:], expected.marker)
		if found < 0 {
			t.Fatalf("missing marker %q", expected.marker)
		}
		end := searchFrom + found + len(expected.marker)
		searchFrom = end
		message := "return at the end of a function without results is redundant"
		if expected.keyword == "break" {
			message = "break at the end of a switch case is redundant"
		}
		if diagnostic.RuleID != "redundant-jump" ||
			diagnostic.MessageKey != "redundant-" + expected.keyword ||
			diagnostic.Message != message ||
			diagnostic.Help != "remove the " + expected.keyword + " statement" ||
			diagnostic.Range.Start != end - len(expected.keyword) ||
			diagnostic.Range.End != end ||
			len(diagnostic.WithheldFixes) != 0 ||
			len(diagnostic.Fixes) != 1 ||
			diagnostic.Fixes[0].Name != "remove-" + expected.keyword ||
			diagnostic.Fixes[0].Safety != rules.FixSafe ||
			len(diagnostic.Fixes[0].Edits) != 1 ||
			diagnostic.Fixes[0].Edits[0].NewText != "" ||
			diagnostic.Fixes[0].Edits[0].Range.Start != end - len(expected.removed) ||
			diagnostic.Fixes[0].Edits[0].Range.End != end {
			t.Fatalf("redundant-jump diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestRedundantJumpFixedSourceCompiles(t *testing.T) {
	t.Parallel()

	result := runRedundantJump(t, redundantJumpPositives)
	fixed := applySafeFixes(t, result)
	for _, want := range
		[]string{
			"\tcase 1:\n\t\tprintln()\n\tcase 2:\n\t\tprintln() // trailing\n\tcase 3:\n\t\tprintln()\n\tcase 4:\n\t\tprintln() /* first */ /* second */\n\t}",
			"func plain() {\n\tprintln()\n}",
			"func only() {}",
			"func oneLine() {}",
			"func unreachable() {\n\treturn\n\tprintln()\n}",
			"\t_ = func() {}",
		} {
		if !strings.Contains(fixed, want) {
			t.Fatalf("fixed source lacks %q:\n%s", want, fixed)
		}
	}
	// runOnePedanticRule fails on any type error, so the fixed package compiles.
	second := runRedundantJump(t, fixed)
	if len(second.Files[0].Diagnostics) != 0 {
		t.Fatalf("fixed redundant-jump result = %#v", second.Files[0].Diagnostics)
	}
}

func TestRedundantJumpWithholdsFixesThatWouldRemoveOrMoveComments(t *testing.T) {
	t.Parallel()

	input := `package sample

func cases(x int) {
	switch x {
	case 1:
		println()
		// done
		break
	case 2:
		println()
		break // done
	}
}

func explained() {
	println()
	// nothing left to do
	return
}

func trailing() {
	println()
	return // done
}

func block() {
	println()
	return /* done */
}
`
	result := runRedundantJump(t, input)
	diagnostics := result.Files[0].Diagnostics
	if len(result.Files) != 1 || len(diagnostics) != 5 {
		t.Fatalf("redundant-jump comment result = %#v", result)
	}
	for index, diagnostic := range diagnostics {
		keyword := "return"
		if index < 2 {
			keyword = "break"
		}
		if len(diagnostic.Fixes) != 0 ||
			len(diagnostic.WithheldFixes) != 1 ||
			diagnostic.WithheldFixes[0].Name != "remove-" + keyword ||
			diagnostic.WithheldFixes[0].Reason != rules.FixWithheldComments ||
			diagnostic.WithheldFixes[0].Message !=
				"removing the " +
					keyword +
					" statement would remove or move a comment" {
			t.Fatalf("redundant-jump comment diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestRedundantJumpIgnoresNearMisses(t *testing.T) {
	t.Parallel()

	input := `package sample

func cases(x int, ch chan int) {
	switch x {
	case 1:
		break
	case 2:
		println()
		break
		println()
	case 3:
		println()
		if x > 0 {
			break
		}
	case 4:
		println()
	}
	select {
	case <-ch:
		println()
		break
	}
outer:
	for {
		switch x {
		case 1:
			println()
			break outer
		}
	}
}

func loops(xs []int) {
	for range xs {
		switch len(xs) {
		case 1:
			println()
			break
		}
	}
	for index := 0; index < len(xs); index++ {
		switch xs[index] {
		case 1:
			println()
			break
		}
	}
}

func results() int {
	return 1
}

func named() (value int) {
	return
}

func empty() {}

func conditional(x bool) {
	if x {
		return
	}
}

func labeled(x bool) {
	if x {
		goto done
	}
	println()
done:
	return
}

func returning() func() {
	return func() {
		println()
	}
}
`
	result := runRedundantJump(t, input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("redundant-jump negative result = %#v", result)
	}
}

func TestRedundantJumpMetadata(t *testing.T) {
	t.Parallel()

	assertS1RuleMetadata(
		t,
		"redundant-jump",
		rules.RequireSyntax,
		[]rules.NodeKind{rules.NodeFuncDecl, rules.NodeFuncLit},
		[]rules.Category{rules.CategoryStyle},
		[]string{"remove-break", "remove-return"},
	)
}

func TestRedundantJumpRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewRedundantJumpRule().(rules.SyntaxRule)
	if findings, err := rule.RunSyntax(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunSyntax(nil, nil) = %#v, %v", findings, err)
	}
	file, err := source.Load("sample.go", []byte("package sample\n"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := rules.NewContext(file, rules.OptionSet{})
	if findings, err := rule.RunSyntax(ctx, &ast.BasicLit{}); err == nil || findings != nil {
		t.Fatalf("RunSyntax(ctx, literal) = %#v, %v", findings, err)
	}
	if findings, err := rule.RunSyntax(ctx, &ast.FuncDecl{Type: &ast.FuncType{}});
		err != nil || findings != nil {
		t.Fatalf("RunSyntax(ctx, declaration without body) = %#v, %v", findings, err)
	}
	// A synthesized body has no source positions, so its range cannot be mapped.
	synthesized := &ast.FuncLit{
		Type: &ast.FuncType{},
		Body: &ast.BlockStmt{
			List: []ast.Stmt{&ast.EmptyStmt{Implicit: true}, &ast.ReturnStmt{}},
		},
	}
	if findings, err := rule.RunSyntax(ctx, synthesized); err == nil || findings != nil {
		t.Fatalf("RunSyntax(ctx, synthesized) = %#v, %v", findings, err)
	}
}

// runRedundantJump analyzes one package with redundant-jump and a types-tier
// rule that the inputs never trigger, because package analysis, which reports
// type errors in the input and in fixed output, needs a types-tier rule.
func runRedundantJump(t *testing.T, input string) analysis.PackageResult {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/redundantjump\n\ngo 1.25.0\n",
	)
	writeFixture(t, filepath.Join(root, "sample.go"), input)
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
				"redundant-jump": rules.SeverityWarn,
				"for-true-loop": rules.SeverityWarn,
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
	if len(result.LoadDiagnostics) != 0 || len(result.SourceProblems) != 0 {
		t.Fatalf(
			"redundant-jump package load = diagnostics %#v, source problems %#v",
			result.LoadDiagnostics,
			result.SourceProblems,
		)
	}
	return result
}

func BenchmarkRedundantJumpPackageAnalysis(b *testing.B) {
	file, err := source.Load(
		"sample.go",
		[]byte(
			"package sample\nfunc run(x int) {\n\tswitch x {\n\tcase 1:\n\t\tprintln()\n\t\tbreak\n\t}\n\treturn\n}\n",
		),
	)
	if err != nil {
		b.Fatal(err)
	}
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		b.Fatal(err)
	}
	options := analysis.RunOptions{
		Presets: []rules.Preset{},
		Overrides: map[string]rules.Severity{"redundant-jump": rules.SeverityWarn},
		SourceGoVersion: "go1.25",
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := analysis.Run(context.Background(), file, registry, options);
			err != nil {
			b.Fatal(err)
		}
	}
}
