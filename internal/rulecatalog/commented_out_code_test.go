package rulecatalog_test

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

func TestCommentedOutCodeReportsCodeBlocks(t *testing.T) {
	t.Parallel()

	input := `package sample

func cleanup() {}

func run(ch chan int, values []int) int {
	// cleanup()
	total := 0
	// for _, value := range values {
	// 	total += value
	// }
	/* total = len(values) */
	// <-ch
	// return total
	return total
}

// var legacy = 1
`
	result := runCommentedOutCode(t, "sample.go", input)
	want := []string{
		"// cleanup()",
		"// for _, value := range values {\n\t// \ttotal += value\n\t// }\n\t/* total = len(values) */\n\t// <-ch\n\t// return total",
		"// var legacy = 1",
	}
	if len(result.Diagnostics) != len(want) {
		t.Fatalf("commented-out-code diagnostics = %#v", result.Diagnostics)
	}
	searchFrom := 0
	for index, diagnostic := range result.Diagnostics {
		start := searchFrom + strings.Index(input[searchFrom:], want[index])
		if diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(want[index]) {
			t.Fatalf("commented-out-code range[%d] = %#v", index, diagnostic.Range)
		}
		searchFrom = diagnostic.Range.End
	}
	for index, diagnostic := range result.Diagnostics {
		if diagnostic.Message != "comment block is commented-out Go code" ||
			diagnostic.Help !=
				"delete the code, which version control keeps, or explain the intent in prose" ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf("commented-out-code diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestCommentedOutCodeIgnoresProseDirectivesAndDocumentation(t *testing.T) {
	t.Parallel()

	input := `// Package sample does work.
//
//	sample.Run()
package sample

/*
#include <stdlib.h>
*/
import "C"

//go:generate go run ./gen

// Run starts the work. Call it once:
//
//	if err := sample.Run(); err != nil {
//		log.Fatal(err)
//	}
func Run() error {
	// TODO: retry(3)
	// NOTE
	// The loop below runs once per item.
	// return
	// -1 means unlimited
	// 37 * (10^256 - 1) = 37 * 10^256 - 37.
	value := 1 // value = 2
	//glippy:ignore commented-out-code -- reason
	_ = value
	//nolint:errcheck
	return nil
}

func ExampleRun() {
	Run()
	// Output: done
}

// limit is the maximum.
var limit = 3
`
	result := runCommentedOutCode(t, "sample.go", input)
	if len(result.Diagnostics) != 0 {
		t.Fatalf("commented-out-code negative result = %#v", result.Diagnostics)
	}
}

func TestCommentedOutCodeExclusionsHideRealCode(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"fmt"

	// x = 1
	// release()
	"C"
)

// Usage:
//
//	Run()
//	Stop()
func Run() {}

func Stop() {}

func ExampleRun() {
	fmt.Println("x")
	// output:
	// f(1)
	// x = 2
}

func run() {
	Run()
	// return early
	// type conversion needed
	// timeout (seconds)
	// var shadowing intended
}
`
	result := runCommentedOutCode(t, "sample.go", input)
	if len(result.Diagnostics) != 0 {
		t.Fatalf("commented-out-code exclusion diagnostics = %#v", result.Diagnostics)
	}
}

func TestCommentedOutCodeReportsCodeAroundDirectivesAndDeclarations(t *testing.T) {
	t.Parallel()

	input := `package sample

func run() {
	//export Hidden
	// foo()
	//line other.go:1
	// bar()
	// x := f()
	var result []int
	_ = result
}

// type legacy struct{}
//
// func (legacy) Close() {}

// const limit = 3
//
// func check() bool { return limit > 1 }
`
	result := runCommentedOutCode(t, "sample.go", input)
	want := []string{
		"// foo()",
		"// bar()\n\t// x := f()",
		"// type legacy struct{}\n//\n// func (legacy) Close() {}",
		"// const limit = 3\n//\n// func check() bool { return limit > 1 }",
	}
	if len(result.Diagnostics) != len(want) {
		t.Fatalf("commented-out-code declaration diagnostics = %#v", result.Diagnostics)
	}
	for index, diagnostic := range result.Diagnostics {
		if input[diagnostic.Range.Start:diagnostic.Range.End] != want[index] {
			t.Fatalf(
				"commented-out-code range[%d] = %q",
				index,
				input[diagnostic.Range.Start:diagnostic.Range.End],
			)
		}
	}
}

func TestCommentedOutCodeSplitsAtDirectivesAndKeepsPhysicalRanges(t *testing.T) {
	t.Parallel()

	input := "package sample\r\n\r\nfunc run() {\r\n\t// first()\r\n\t//go:noinline\r\n\t/* second()\r\n\tthird(\"é\") */\r\n}\r\n"
	result := runCommentedOutCode(t, "sample.go", input)
	want := []string{"// first()", "/* second()\r\n\tthird(\"é\") */"}
	if len(result.Diagnostics) != len(want) {
		t.Fatalf("commented-out-code CRLF diagnostics = %#v", result.Diagnostics)
	}
	for index, diagnostic := range result.Diagnostics {
		if input[diagnostic.Range.Start:diagnostic.Range.End] != want[index] {
			t.Fatalf(
				"commented-out-code CRLF range[%d] = %q",
				index,
				input[diagnostic.Range.Start:diagnostic.Range.End],
			)
		}
	}
}

func TestCommentedOutCodeHonorsSuppressionsAndGeneratedFiles(t *testing.T) {
	t.Parallel()

	suppressed := runCommentedOutCode(
		t,
		"suppressed.go",
		"package sample\n\nfunc run() {\n\t//glippy:ignore commented-out-code -- kept as a documented migration note\n\t// run()\n}\n",
	)
	if len(suppressed.Diagnostics) != 0 ||
		len(suppressed.Suppressed) != 1 ||
		suppressed.Suppressed[0].Diagnostic.RuleID != "commented-out-code" {
		t.Fatalf("suppressed commented-out-code result = %#v", suppressed)
	}
	generated := runCommentedOutCode(
		t,
		"generated.go",
		"// Code generated by fixture. DO NOT EDIT.\npackage sample\n\nfunc generated() {\n\t// run()\n}\n",
	)
	if len(generated.Diagnostics) != 0 || len(generated.Suppressed) != 0 {
		t.Fatalf("generated commented-out-code result = %#v", generated)
	}
}

func TestCommentedOutCodeMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	metadata, found := registry.Metadata("commented-out-code")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetPedantic}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireSyntax ||
		!reflect.DeepEqual(metadata.NodeInterests, []rules.NodeKind{rules.NodeFile}) ||
		!reflect.DeepEqual(
			metadata.Categories,
			[]rules.Category{rules.CategoryStyle, rules.CategoryMaintainability},
		) ||
		metadata.RunOnGenerated ||
		len(metadata.Fixes) != 0 {
		t.Fatalf("commented-out-code metadata = %#v, found = %v", metadata, found)
	}
}

func TestCommentedOutCodeRejectsMissingContext(t *testing.T) {
	t.Parallel()

	rule := rules.NewCommentedOutCodeRule().(rules.SyntaxRule)
	if findings, err := rule.RunSyntax(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunSyntax(nil, nil) = %#v, %v", findings, err)
	}
}

func BenchmarkCommentedOutCodeFileAnalysis(b *testing.B) {
	var input strings.Builder
	input.WriteString("package sample\n\nfunc run() {\n")
	for index := range 200 {
		if index % 2 == 0 {
			input.WriteString("\t// cleanup(ctx)\n\tdone()\n")
		} else {
			input.WriteString("\t// The loop below runs once per item.\n\tdone()\n")
		}
	}
	input.WriteString("}\n\nfunc done() {}\n")
	file, err := source.Load("sample.go", []byte(input.String()))
	if err != nil {
		b.Fatal(err)
	}
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		b.Fatal(err)
	}
	options := analysis.RunOptions{
		Presets: []rules.Preset{},
		Overrides: map[string]rules.Severity{"commented-out-code": rules.SeverityWarn},
		SourceGoVersion: "go1.25",
	}
	for b.Loop() {
		if _, err := runFixtureFile(context.Background(), file, registry, options);
			err != nil {
			b.Fatal(err)
		}
	}
}

func runCommentedOutCode(t testing.TB, path string, input string) analysis.Result {
	t.Helper()
	file, err := source.Load(path, []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := runFixtureFile(
		context.Background(),
		file,
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"commented-out-code": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return result
}
