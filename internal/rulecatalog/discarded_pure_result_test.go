package rulecatalog_test

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

const discardedPureHelperSource = `package helper

var calls int

func Add(left, right int) int { return left + right }

func Pair(left, right int) (int, int) { return left + right, left - right }

func Record(value int) int {
	calls++
	return value
}

func Printed(value int) int {
	println(value)
	return value
}
`

// discardedPureSource adapts staticcheck's SA4017 fixture
// CheckSideEffectFreeCalls and adds cross-package, closure, and near-miss
// cases. Explicit blank assignments are near misses here, as in
// staticcheck.
const discardedPureSource = `package sample

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
	"unicode"

	"example.com/discardedpure/helper"
)

type stringer interface{ String() string }

type code int

func (c code) String() string {
	if c == 0 {
		return "zero"
	}
	return "other"
}

func fn1() {
	strings.Replace("", "", "", 1)
	foo(1, 2)
	baz(1, 2)
	_, x := baz(1, 2)
	_ = x
	bar(1, 2)
}

func fn2() {
	r, _ := http.NewRequest("GET", "/", nil)
	r.WithContext(context.Background())
}

func foo(a, b int) int        { return a + b }
func baz(a, b int) (int, int) { return a + b, a + b }
func bar(a, b int) int {
	println(a + b)
	return a + b
}

func empty()            {}
func stubPointer() *int { return nil }
func stubInt() int      { return 0 }

func fn3() {
	empty()
	stubPointer()
	stubInt()
}

func fn4() error {
	if true {
		return fmt.Errorf("")
	}
	for {
	}
}

func imported(value stringer, apply func(int) int, moment time.Time) {
	helper.Add(1, 2)
	helper.Pair(1, 2)
	_ = helper.Add(3, 4)
	(strings.TrimSpace(" padded "))
	moment.Add(time.Second)
	func() { strings.ToUpper("closure") }()
	helper.Record(1)
	helper.Printed(1)
	value.String()
	apply(1)
	strings.Map(unicode.ToUpper, "value")
	strings.Contains("value", "v")
	sum := helper.Add(5, 6)
	_ = sum
	used := helper.Add(7, 8)
	println(used)
	fmt.Sprintf("%d", 1)
	errors.New("ignored")
	code(1).String()
	_ = fmt.Sprintf("%d", 2)
	_ = code(2).String()
}

func notBenchmark(b *testing.B) {
	strings.ToTitle("outside tests")
}
`

const discardedPureTestSource = `package sample

import (
	"strings"
	"testing"
)

func TestFoo(t *testing.T) {
	strings.Replace("", "", "", 1)
	t.Run("nested", func(t *testing.T) { strings.ToLower("NESTED") })
}

func BenchmarkFoo(b *testing.B) {
	strings.Replace("", "", "", 1)
	b.Run("nested", func(b *testing.B) { strings.ToLower("NESTED") })
}

type bench = testing.B

func aliasedBenchmark(s string, b *bench) {
	strings.ToUpper(s)
}

func doBenchmark(s string, b *testing.B) {
	strings.Replace("", "", "", 1)
}

func BenchmarkBar(b *testing.B) {
	doBenchmark("", b)
}
`

func TestDiscardedPureResultReportsDiscardedPureCalls(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/discardedpure\n\ngo 1.26.0\n",
	)
	writeFixture(t, filepath.Join(root, "helper", "helper.go"), discardedPureHelperSource)
	writeFixture(t, filepath.Join(root, "sample.go"), discardedPureSource)
	writeFixture(t, filepath.Join(root, "sample_test.go"), discardedPureTestSource)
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
				"discarded-pure-result": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.26",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			Tests: true,
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.LoadDiagnostics) != 0 || len(result.SourceProblems) != 0 {
		t.Fatalf(
			"package load = diagnostics %#v, source problems %#v",
			result.LoadDiagnostics,
			result.SourceProblems,
		)
	}
	type want struct {
		snippet string
		message string
	}
	expected := map[string][]want{
		"sample.go": {
			{
				`strings.Replace("", "", "", 1)`,
				"Replace has no side effects and its result is discarded",
			},
			{"foo(1, 2)", "foo has no side effects and its result is discarded"},
			{"baz(1, 2)", "baz has no side effects and its result is discarded"},
			{
				"r.WithContext(context.Background())",
				"WithContext has no side effects and its result is discarded",
			},
			{"helper.Add(1, 2)", "Add has no side effects and its result is discarded"},
			{
				"helper.Pair(1, 2)",
				"Pair has no side effects and its result is discarded",
			},
			{
				`strings.TrimSpace(" padded ")`,
				"TrimSpace has no side effects and its result is discarded",
			},
			{
				"moment.Add(time.Second)",
				"Add has no side effects and its result is discarded",
			},
			{
				`strings.ToUpper("closure")`,
				"ToUpper has no side effects and its result is discarded",
			},
			{
				`strings.ToTitle("outside tests")`,
				"ToTitle has no side effects and its result is discarded",
			},
		},
		"sample_test.go": {
			{
				`strings.Replace("", "", "", 1)`,
				"Replace has no side effects and its result is discarded",
			},
			{
				`strings.ToLower("NESTED")`,
				"ToLower has no side effects and its result is discarded",
			},
		},
	}
	files := 0
	for _, file := range result.Files {
		wanted, found := expected[filepath.Base(file.Path)]
		if !found {
			if len(file.Diagnostics) != 0 {
				t.Fatalf(
					"unexpected diagnostics in %s: %#v",
					file.Path,
					file.Diagnostics,
				)
			}
			continue
		}
		files++
		input := discardedPureSource
		if strings.HasSuffix(file.Path, "_test.go") {
			input = discardedPureTestSource
		}
		if len(file.Diagnostics) != len(wanted) {
			t.Fatalf("%s diagnostics = %#v", file.Path, file.Diagnostics)
		}
		ordered := make([]int, 0, len(wanted))
		searchFrom := 0
		for _, item := range wanted {
			relative := strings.Index(input[searchFrom:], item.snippet)
			if relative < 0 {
				t.Fatalf("missing fixture snippet %q", item.snippet)
			}
			ordered = append(ordered, searchFrom + relative)
			searchFrom += relative + len(item.snippet)
		}
		for index, diagnostic := range file.Diagnostics {
			if diagnostic.RuleID != "discarded-pure-result" ||
				diagnostic.MessageKey != "discarded-pure-result" ||
				diagnostic.Message != wanted[index].message ||
				diagnostic.Range.Start != ordered[index] ||
				diagnostic.Range.End !=
					ordered[index] + len(wanted[index].snippet) ||
				len(diagnostic.Fixes) != 0 {
				t.Fatalf("%s diagnostic[%d] = %#v", file.Path, index, diagnostic)
			}
		}
	}
	if files != len(expected) {
		t.Fatalf("diagnosed files = %d, want %d", files, len(expected))
	}
}

func TestDiscardedPureResultRequiresACompleteContext(t *testing.T) {
	t.Parallel()

	if _, err := rules.NewDiscardedPureResultRule().(rules.ControlFlowRule).RunControlFlow(nil);
		err == nil {
		t.Fatal("discarded-pure-result accepted a missing control-flow context")
	}
}

func TestDiscardedPureResultYieldsToSpecificRules(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

func validate(n int) error {
	if n < 0 {
		return errors.New("negative")
	}
	return nil
}

func run(layout, value string) {
	time.Parse(layout, value)
	validate(1)
	fmt.Sprintf("%s", value)
	strings.TrimSpace(value)
}
`
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/discardedpurespecific\n\ngo 1.26.0\n",
	)
	writeFixture(t, filepath.Join(root, "sample.go"), input)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	run := func(enabled ...string) string {
		overrides := make(map[string]rules.Severity, len(enabled))
		for _, ruleID := range enabled {
			overrides[ruleID] = rules.SeverityWarn
		}
		result, err := analysis.RunPackages(
			context.Background(),
			registry,
			analysis.RunOptions{
				Presets: []rules.Preset{},
				Overrides: overrides,
				SourceGoVersion: "go1.26",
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
		got := make([]string, 0)
		for _, diagnostic := range result.Files[0].Diagnostics {
			line := strings.Count(input[:diagnostic.Range.Start], "\n") + 1
			got = append(got, fmt.Sprintf("%d:%s", line, diagnostic.RuleID))
		}
		return strings.Join(got, ",")
	}
	// Alone, the rule proves time.Parse and the local validate pure.
	alone := "18:discarded-pure-result,19:discarded-pure-result,21:discarded-pure-result"
	if got := run("discarded-pure-result"); got != alone {
		t.Fatalf("discarded-pure-result alone = %s, want %s", got, alone)
	}
	together := "18:discarded-error,19:discarded-error,20:unused-result,21:discarded-pure-result"
	if got := run("discarded-pure-result", "discarded-error", "unused-result");
		got != together {
		t.Fatalf("diagnostics = %s, want %s", got, together)
	}
}
