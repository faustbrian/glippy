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

func TestOverwrittenParameterReportsDiscardedArguments(t *testing.T) {
	t.Parallel()

	// The first case is staticcheck's SA4009 fixture.
	input := `package sample

var x = func(arg int) {
	arg = 1
	println(arg)
}

type counter struct{ total int }

func (c *counter) add(delta int) int {
	delta = 2
	c.total += delta
	return c.total
}

func pair(first, second string) string {
	second = "fixed"
	return first + second
}

func nested(seed int) func() int {
	return func() int {
		seed := 3
		return seed
	}
}

func multiple(value int, err error) (int, error) {
	value, err = 4, nil
	return value, err
}
`
	result := runOnePedanticRule(t, "overwritten-parameter", input)
	assertRuleRanges(
		t,
		input,
		result,
		"overwritten-parameter",
		"overwritten-parameter",
		[]string{"arg", "delta", "second", "value", "err"},
	)
	assignments := []string{
		"arg = 1",
		"delta = 2",
		`second = "fixed"`,
		"value, err = 4, nil",
		"value, err = 4, nil",
	}
	names := []string{"arg", "delta", "second", "value", "err"}
	for index, diagnostic := range result.Files[0].Diagnostics {
		start := strings.Index(input, assignments[index])
		if diagnostic.Message !=
			"argument " + names[index] + " is overwritten before its first use" ||
			len(diagnostic.Related) != 1 ||
			diagnostic.Related[0].Message != "assignment to " + names[index] ||
			diagnostic.Related[0].Range.Start != start ||
			diagnostic.Related[0].Range.End != start + len(assignments[index]) ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf("overwritten-parameter diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestOverwrittenParameterIgnoresReadArguments(t *testing.T) {
	t.Parallel()

	input := `package sample

func readFirst(value int) int {
	println(value)
	value = 1
	return value
}

func increment(value int) int {
	value += 1
	return value
}

func conditional(value int, reset bool) int {
	if reset {
		value = 0
	}
	return value
}

func captured(value int) func() int {
	value = 5
	return func() int { return value }
}

func addressed(value int) *int {
	value = 6
	return &value
}

func unused(value int, _ string) int { return 7 }

func blank(_ int) int {
	_ = 8
	return 9
}

func shadowed(value int) int {
	{
		value := 10
		_ = value
	}
	return value
}

func unnamed(int, string) {}

var initialized = len("value")
`
	result := runOnePedanticRule(t, "overwritten-parameter", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("overwritten-parameter result = %#v", result)
	}
}

func TestOverwrittenParameterRequiresACompleteContext(t *testing.T) {
	t.Parallel()

	if _, err := rules.NewOverwrittenParameterRule().(rules.SSARule).RunSSA(nil); err == nil {
		t.Fatal("overwritten-parameter accepted a missing SSA context")
	}
}

func TestOverwrittenParameterIgnoresSSADebugReferences(t *testing.T) {
	t.Parallel()

	input := `package sample

func pair(first, second string) string {
	second = "fixed"
	return first + second
}
`
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/overwrittenparameter\n\ngo 1.25.0\n",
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
				"overwritten-parameter": rules.SeverityWarn,
				"ineffective-assignment": rules.SeverityWarn,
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
	reported := 0
	for _, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.RuleID == "overwritten-parameter" {
			reported++
		}
	}
	if reported != 1 {
		t.Fatalf("overwritten-parameter with SSA debug references = %#v", result.Files)
	}
}
