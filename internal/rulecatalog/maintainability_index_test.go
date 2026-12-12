package rulecatalog_test

import (
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

// maintainabilityInput's expected indexes, Halstead volumes and cyclomatic
// complexities are the values yagipy/maintidx v1.0.0 prints for the same
// source.
const maintainabilityInput = `package sample

import (
	"fmt"
	"strings"
)

type server struct{ name string }

func Small() int { return 1 }

func (s *server) Describe(values []int, extra ...string) string {
	var total int
	for index, value := range values {
		if value > 0 && index%2 == 0 {
			total += value * 2
		} else if value < 0 || len(extra) > 0 {
			total--
		} else {
			total++
		}
	}
	parts := map[string]int{"a": values[0], "b": total}
	switch {
	case total > 10:
		parts["c"] = -total
	default:
		parts["d"] = (total + 1) / 2
	}
	ch := make(chan<- int, 1)
	select {
	case ch <- total:
	default:
	}
	go func() { _ = s.name }()
	defer fmt.Println(parts)
	for range values[1:] {
		break
	}
	text := any(s.name).(string)
	_ = strings.Join(append(extra, text), ",")
	return fmt.Sprint(*s, &total, extra)
}

func Generic[T any](items []T) (result []T) {
	for _, item := range items {
		result = append(result, item)
	}
	return
}

func Loop(values ...int) int {
	const (
		step = 2
		limit = 10
	)
	total := 0
	for i := 0; i < limit; i += step {
		total = max(total, Loop(values...))
	}
	return total
}

func Kinds(value any) int {
	type namer interface{ Name() string }
	ch := make(chan int)
	close(ch)
	switch typed := value.(type) {
	case namer:
		return len(typed.Name())
	case int:
		return typed
	}
	return len(Pair[int, string](1, "x"))
}

func Pair[K comparable, V any](k K, v V) map[K]V { return map[K]V{k: v} }
`

func TestMaintainabilityIndexMatchesMaintidx(t *testing.T) {
	t.Parallel()

	got := maintainabilityMessages(t, "sample.go", 100, false)
	prefix := "function has too low a maintainability index "
	want := map[string]string{
		"Small": prefix + "(90/100; Halstead volume 19.65, cyclomatic complexity 1)",
		"Describe": prefix + "(45/100; Halstead volume 952.93, cyclomatic complexity 9)",
		"Generic": prefix + "(68/100; Halstead volume 96.00, cyclomatic complexity 2)",
		"Loop": prefix + "(61/100; Halstead volume 169.46, cyclomatic complexity 2)",
		"Kinds": prefix + "(59/100; Halstead volume 200.67, cyclomatic complexity 3)",
		"Pair": prefix + "(86/100; Halstead volume 75.28, cyclomatic complexity 1)",
	}
	assertComplexityMessages(t, got, want)
	if below := maintainabilityMessages(t, "sample.go", 46, false);
		len(below) != 1 || below["Describe"] == "" {
		t.Fatalf("minimum 46 messages = %#v", below)
	}
	if quiet := maintainabilityMessages(t, "sample.go", 45, false); len(quiet) != 0 {
		t.Fatalf("minimum 45 messages = %#v", quiet)
	}
	if tests := maintainabilityMessages(t, "sample_test.go", 100, false); len(tests) != 0 {
		t.Fatalf("test file messages = %#v", tests)
	}
	if tests := maintainabilityMessages(t, "sample_test.go", 100, true); len(tests) != 6 {
		t.Fatalf("included test file messages = %#v", tests)
	}
}

func TestMaintainabilityIndexRequiresAFile(t *testing.T) {
	t.Parallel()

	rule := rules.NewMaintainabilityIndexRule().(rules.SyntaxRule)
	if _, err := rule.RunSyntax(nil, nil); err == nil {
		t.Fatal("RunSyntax(nil, nil) error = nil")
	}
}

func maintainabilityMessages(
	t *testing.T,
	path string,
	minimum int64,
	includeTests bool,
) map[string]string {
	t.Helper()
	result := runCatalogComplexityFile(
		t,
		path,
		maintainabilityInput,
		"go1.25",
		map[string]rules.OptionSet{
			"maintainability-index": rules.NewOptionSet(
				map[string]rules.OptionValue{
					"minimum": rules.IntegerOption(minimum),
					"include-tests": rules.BooleanOption(includeTests),
				},
			),
		},
	)
	messages := make(map[string]string)
	for _, diagnostic := range result.Diagnostics {
		if diagnostic.RuleID != "maintainability-index" {
			continue
		}
		name := maintainabilityInput[diagnostic.Range.Start:diagnostic.Range.End]
		messages[name] = diagnostic.Message
		if !strings.HasPrefix(diagnostic.Help, "split") {
			t.Fatalf("help = %q", diagnostic.Help)
		}
	}
	return messages
}

func TestMaintainabilityIndexSkipsAFunctionEndingBeforeItStarts(t *testing.T) {
	t.Parallel()

	input := "package sample\n\nfunc Kept() int { return 1 }\n\nfunc Jump() int {\n//line other.go:1\n\treturn 2\n}\n"
	result := runCatalogComplexityFile(
		t,
		"sample.go",
		input,
		"go1.25",
		map[string]rules.OptionSet{
			"maintainability-index": rules.NewOptionSet(
				map[string]rules.OptionValue{"minimum": rules.IntegerOption(100)},
			),
		},
	)
	var names []string
	for _, diagnostic := range result.Diagnostics {
		if diagnostic.RuleID == "maintainability-index" {
			names = append(names, input[diagnostic.Range.Start:diagnostic.Range.End])
		}
	}
	if len(names) != 1 || names[0] != "Kept" {
		t.Fatalf("reported functions = %v", names)
	}
}
