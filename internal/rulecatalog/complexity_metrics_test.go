package rulecatalog_test

import (
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

const complexityMetricsInput = `package sample

type server struct{}

func paths(a, b bool, n int, c chan int) {
	if a && b {
	}
	for i := 0; i < n; i++ {
	}
	for range c {
	}
	switch n {
	case 1:
	case 2, 3:
	default:
	}
	select {
	case <-c:
	default:
	}
	_ = func() {
		if a {
			println()
		}
	}
}

func flow(items []int, ok bool) int {
	total := 0
	for _, item := range items {
		if item > 0 && ok || !ok {
		} else if item < 0 {
		} else {
		}
	}
	switch {
	case ok:
	}
	if ok {
		goto done
	}
done:
	return total + flow(nil, false)
}

func more(v any, c chan int) {
	for i := 0; i < 2; i++ {
		switch v.(type) {
		case int:
		}
		select {
		case <-c:
			break
		}
		{
			if true {
				continue
			}
		}
	}
outer:
	for {
		break outer
	}
	func() {}()
}

func (s server) handle() {
	if true {
		s.handle()
	}
}

func Marshal(v any) ([]byte, error) {
	if v == nil {
	}
	return json.Marshal(v)
}

type wrapper struct{ f server }

func (w *wrapper) Close() error {
	if w == nil {
	}
	return w.f.Close()
}

func Walk[T any](v T) {
	if true {
		Walk[T](v)
		Walk[T](v)
	}
}

func (s server) Run() {
	if true {
		Run()
	}
}

func Pair[K comparable, V any](k K, v V) {
	if true {
		Pair[K, V](k, v)
	}
}

func external()
`

func TestCyclomaticComplexityCountsDecisionPoints(t *testing.T) {
	t.Parallel()

	got := complexityMetricMessages(t, "cyclomatic-complexity", 1)
	want := map[string]string{
		"paths": "function has too high a cyclomatic complexity (8/1)",
		"func": "function has too high a cyclomatic complexity (2/1)",
		"flow": "function has too high a cyclomatic complexity (8/1)",
		"more": "function has too high a cyclomatic complexity (6/1)",
		"handle": "function has too high a cyclomatic complexity (2/1)",
		"Marshal": "function has too high a cyclomatic complexity (2/1)",
		"Close": "function has too high a cyclomatic complexity (2/1)",
		"Walk": "function has too high a cyclomatic complexity (2/1)",
		"Run": "function has too high a cyclomatic complexity (2/1)",
		"Pair": "function has too high a cyclomatic complexity (2/1)",
	}
	assertComplexityMessages(t, got, want)
	if quiet := complexityMetricMessages(t, "cyclomatic-complexity", 8); len(quiet) != 0 {
		t.Fatalf("maximum 8 messages = %#v", quiet)
	}
}

func TestCognitiveComplexityWeighsNestingAndBreaks(t *testing.T) {
	t.Parallel()

	got := complexityMetricMessages(t, "cognitive-complexity", 1)
	want := map[string]string{
		"flow": "function has too high a cognitive complexity (11/1)",
		"more": "function has too high a cognitive complexity (9/1)",
		"handle": "function has too high a cognitive complexity (2/1)",
		"paths": "function has too high a cognitive complexity (6/1)",
		"Walk": "function has too high a cognitive complexity (2/1)",
		"Pair": "function has too high a cognitive complexity (2/1)",
	}
	assertComplexityMessages(t, got, want)
	if quiet := complexityMetricMessages(t, "cognitive-complexity", 11); len(quiet) != 0 {
		t.Fatalf("maximum 11 messages = %#v", quiet)
	}
}

func complexityMetricMessages(t *testing.T, ruleID string, maximum int64) map[string]string {
	t.Helper()
	result := runCatalogComplexity(
		t,
		complexityMetricsInput,
		"go1.25",
		map[string]rules.OptionSet{
			ruleID: rules.NewOptionSet(
				map[string]rules.OptionValue{
					"maximum": rules.IntegerOption(maximum),
				},
			),
		},
	)
	messages := make(map[string]string)
	for _, diagnostic := range result.Diagnostics {
		if diagnostic.RuleID != ruleID {
			continue
		}
		name := complexityMetricsInput[diagnostic.Range.Start:diagnostic.Range.End]
		messages[name] = diagnostic.Message
		if !strings.HasPrefix(diagnostic.Help, "split") &&
			!strings.HasPrefix(diagnostic.Help, "flatten") {
			t.Fatalf("help = %q", diagnostic.Help)
		}
	}
	return messages
}

func assertComplexityMessages(t *testing.T, got, want map[string]string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("messages = %#v, want %#v", got, want)
	}
	for name, message := range want {
		if got[name] != message {
			t.Fatalf(
				"%s message = %q, want %q (all %#v)",
				name,
				got[name],
				message,
				got,
			)
		}
	}
}

func TestComplexityMetricsSkipTestFilesByDefault(t *testing.T) {
	t.Parallel()

	result := runCatalogComplexityFile(
		t,
		"sample_test.go",
		complexityMetricsInput,
		"go1.25",
		map[string]rules.OptionSet{
			"cyclomatic-complexity": rules.NewOptionSet(
				map[string]rules.OptionValue{"maximum": rules.IntegerOption(1)},
			),
			"cognitive-complexity": rules.NewOptionSet(
				map[string]rules.OptionValue{"maximum": rules.IntegerOption(1)},
			),
		},
	)
	if len(result.Diagnostics) != 0 {
		t.Fatalf("test file diagnostics = %#v", result.Diagnostics)
	}
}
