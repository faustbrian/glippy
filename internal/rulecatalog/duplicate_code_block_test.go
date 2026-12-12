package rulecatalog_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

const duplicateCodeBlockA = `package sample

import "fmt"

func first(items []int) int {
	total := 0
	for _, item := range items {
		if item > 0 {
			total += item
		}
	}
	fmt.Println(total)
	return total
}

func next(x int) int { return x + 1 }

func table() {
	fmt.Println("a", 0)
	fmt.Println("b", 1)
	fmt.Println("c", 2)
	fmt.Println("d", 3)
	fmt.Println("e", 4)
	fmt.Println("f", 5)
	fmt.Println("g", 6)
	fmt.Println("h", 7)
	fmt.Println("i", 8)
	fmt.Println("j", 9)
}
`

const duplicateCodeBlockB = `package sample

import "fmt"

func second(values []int) int {
	sum := 1
	for _, value := range values {
		if value < 10 {
			sum -= value
		}
	}
	fmt.Println(sum)
	return sum
}

func previous(y int) int { return y - 1 }

func different(values []int) int {
	sum := 1
	for index := range values {
		sum += index
	}
	return sum
}
`

const duplicateCodeBlockTest = `package sample

import "fmt"

func third(values []int) int {
	sum := 1
	for _, value := range values {
		if value < 10 {
			sum -= value
		}
	}
	fmt.Println(sum)
	return sum
}
`

func TestDuplicateCodeBlockReportsSameShapedBlocks(t *testing.T) {
	t.Parallel()

	files := runDuplicateCodeBlock(t, 30)
	a, b := files["a.go"], files["b.go"]
	if len(a) != 1 || len(b) != 1 || len(files["a_test.go"]) + len(files["b_test.go"]) != 0 {
		t.Fatalf("diagnostics = %#v", files)
	}
	firstStart := strings.Index(duplicateCodeBlockA, "func first")
	firstEnd := strings.Index(duplicateCodeBlockA, "x + 1 }") + len("x + 1 }")
	secondStart := strings.Index(duplicateCodeBlockB, "func second")
	secondEnd := strings.Index(duplicateCodeBlockB, "y - 1 }") + len("y - 1 }")
	if a[0].Range.Start != firstStart ||
		a[0].Range.End != firstEnd ||
		a[0].Message != "this block repeats the shape of b.go:5-16 (48 syntax nodes)" ||
		b[0].Range.Start != secondStart ||
		b[0].Range.End != secondEnd ||
		b[0].Message != "this block repeats the shape of a.go:5-16 (48 syntax nodes)" ||
		a[0].Help !=
			"extract the shared code into a function, or keep the copies only if they will change independently" {
		t.Fatalf("diagnostics = %#v", files)
	}
	if quiet := runDuplicateCodeBlock(t, 100); len(quiet["a.go"]) + len(quiet["b.go"]) != 0 {
		t.Fatalf("threshold 100 diagnostics = %#v", quiet)
	}
}

func TestDuplicateCodeBlockRequiresAPackage(t *testing.T) {
	t.Parallel()

	rule := rules.NewDuplicateCodeBlockRule().(rules.PackageRule)
	if _, err := rule.RunPackage(nil); err == nil {
		t.Fatal("RunPackage(nil) error = nil")
	}
}

func runDuplicateCodeBlock(t *testing.T, threshold int64) map[string][]rules.Diagnostic {
	t.Helper()
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/sample\n\ngo 1.25.0\n")
	writeFixture(t, filepath.Join(root, "a.go"), duplicateCodeBlockA)
	writeFixture(t, filepath.Join(root, "b.go"), duplicateCodeBlockB)
	writeFixture(t, filepath.Join(root, "a_test.go"), duplicateCodeBlockTest)
	writeFixture(
		t,
		filepath.Join(root, "b_test.go"),
		strings.Replace(duplicateCodeBlockTest, "third", "fourth", 1),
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
				"duplicate-code-block": rules.SeverityWarn,
			},
			RuleOptions: map[string]rules.OptionSet{
				"duplicate-code-block": rules.NewOptionSet(
					map[string]rules.OptionValue{
						"threshold": rules.IntegerOption(threshold),
					},
				),
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
			Tests: true,
		},
	)
	if err != nil || len(result.LoadDiagnostics) != 0 {
		t.Fatalf("fixture = %#v, %v", result, err)
	}
	files := make(map[string][]rules.Diagnostic)
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			if diagnostic.RuleID == "duplicate-code-block" {
				files[filepath.Base(file.Path)] = append(
					files[filepath.Base(file.Path)],
					diagnostic,
				)
			}
		}
	}
	return files
}

func TestDuplicateCodeBlockSkipsCompositeLiteralData(t *testing.T) {
	t.Parallel()

	row := strings.Repeat("1, ", 40)
	table := "package sample\n\nvar left = []int{" +
		row +
		"}\n\nvar right = []int{" +
		row +
		"}\n"
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/sample\n\ngo 1.25.0\n")
	writeFixture(t, filepath.Join(root, "table.go"), table)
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
				"duplicate-code-block": rules.SeverityWarn,
			},
			RuleOptions: map[string]rules.OptionSet{
				"duplicate-code-block": rules.NewOptionSet(
					map[string]rules.OptionValue{
						"threshold": rules.IntegerOption(30),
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
	if err != nil || len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("result = %#v, %v", result, err)
	}
}
