package rulecatalog_test

import (
	"context"
	"path/filepath"
	"slices"
	"strconv"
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

func pattern(n int) {
	for i := 0; i < n; i++ {
		fmt.Println(i, n, i+n)
	}
	if n > 1 {
		n--
		fmt.Println(n)
	}
	for j := 0; j < n; j++ {
		fmt.Println(j, n, j+n)
	}
	if n > 2 {
		n--
		fmt.Println(n)
	}
}

func registerSome() {
	fmt.Println("r0")
	fmt.Println("r1")
	fmt.Println("r2")
	fmt.Println("r3")
	fmt.Println("r4")
	fmt.Println("r5")
	fmt.Println("r6")
	fmt.Println("r7")
}

func registerMore() {
	fmt.Println("s0")
	fmt.Println("s1")
	fmt.Println("s2")
	fmt.Println("s3")
	fmt.Println("s4")
	fmt.Println("s5")
	fmt.Println("s6")
	fmt.Println("s7")
	fmt.Println("s8")
}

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
	fmt.Println("k", 10)
	fmt.Println("l", 11)
	fmt.Println("m", 12)
}
`

const duplicateCodeBlockB = `package sample

import "fmt"

// second has a doc comment, which does not change its shape.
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
		a[0].Message != "this block repeats the shape of b.go:6-17 (48 syntax nodes)" ||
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
	// Negative values at prime positions keep the entries from forming
	// one repeating pattern.
	var entries, rows strings.Builder
	for index := 2; index < 60; index++ {
		prime := !slices.ContainsFunc(
			[]int{2, 3, 5, 7},
			func(divisor int) bool {
				return index != divisor && index % divisor == 0
			},
		)
		if prime {
			entries.WriteString(`"k` + strconv.Itoa(index) + `": -1, `)
			rows.WriteString(`{"a", -1}, `)
		} else {
			entries.WriteString(`"k` + strconv.Itoa(index) + `": 1, `)
			rows.WriteString(`{"a", 1}, `)
		}
	}
	pair := "[]struct {\n\tk string\n\tv int\n}{"
	table := "package sample\n\nvar left = []int{" +
		row +
		"}\n\n" +
		"var codes = map[string]int{" +
		entries.String() +
		"}\n\n" +
		"var pairs = " +
		pair +
		rows.String() +
		"}\n\n" +
		"var right = []int{" +
		row +
		"}\n\n" +
		"var names = map[string]int{" +
		entries.String() +
		"}\n\n" +
		"var more = " +
		pair +
		rows.String() +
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
	if err != nil ||
		len(result.LoadDiagnostics) != 0 ||
		len(result.Files) != 1 ||
		len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("result = %#v, %v", result, err)
	}
}
