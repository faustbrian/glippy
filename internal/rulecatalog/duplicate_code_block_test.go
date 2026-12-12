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
	for k := 0; k < n; k++ {
		fmt.Println(k, n, k+n)
	}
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
	if len(a) != 1 ||
		len(b) != 1 ||
		len(files["a_test.go"]) + len(files["b_test.go"]) + len(files["table.go"]) != 0 {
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
	// A table of thirteen similar statements and two registration
	// functions made of one repeating call are repetitive patterns.
	writeFixture(
		t,
		filepath.Join(root, "a.go"),
		duplicateCodeBlockA +
			printCalls("table", 13, 2) +
			printCalls("registerSome", 8, 1) +
			printCalls("registerMore", 9, 1) +
			setupCalls("setupSome", 8) +
			setupCalls("setupMore", 9) +
			"\nvar handlersSome = map[string]func(){" +
			handlerEntries(14) +
			"}\n" +
			"\nvar handlersMore = map[string]func(){" +
			handlerEntries(16) +
			"}\n",
	)
	writeFixture(t, filepath.Join(root, "table.go"), duplicateCodeBlockTables())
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

func printCalls(name string, count, arguments int) string {
	body := "\nfunc " + name + "() {\n"
	for range count {
		body += "\tfmt.Println(" + strings.Repeat(`"x", `, arguments) + ")\n"
	}
	return body + "}\n"
}

// duplicateCodeBlockTables holds lookup tables of literals, map entries and
// rows, with negative values at prime positions so the entries do not
// form one repeating pattern.
func duplicateCodeBlockTables() string {
	var entries, rows strings.Builder
	for index := 2; index < 60; index++ {
		sign := ""
		if !slices.ContainsFunc(
			[]int{2, 3, 5, 7},
			func(divisor int) bool {
				return index != divisor && index % divisor == 0
			},
		) {
			sign = "-"
		}
		entries.WriteString(`"k` + strconv.Itoa(index) + `": ` + sign + "1, ")
		rows.WriteString(`{"a", ` + sign + "1}, ")
	}
	row := strings.Repeat("1, ", 40)
	pair := "[]struct {\n\tk string\n\tv int\n}{"
	return "package sample\n\nvar left = []int{" +
		row +
		"}\n\nvar codes = map[string]int{" +
		entries.String() +
		"}\n\nvar pairs = " +
		pair +
		rows.String() +
		"}\n\nvar right = []int{" +
		row +
		"}\n\nvar names = map[string]int{" +
		entries.String() +
		"}\n\nvar more = " +
		pair +
		rows.String() +
		"}\n"
}

// setupCalls is a function whose repeating calls follow a setup line.
func setupCalls(name string, count int) string {
	return strings.Replace(printCalls(name, count, 1), "{\n", "{\n\tfmt.Println(\"setup\", 0, 0)\n", 1)
}

func handlerEntries(count int) string {
	var entries strings.Builder
	for index := range count {
		entries.WriteString(`"h` + strconv.Itoa(index) + `": table, `)
	}
	return entries.String()
}
