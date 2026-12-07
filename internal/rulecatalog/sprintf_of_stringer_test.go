package rulecatalog_test

import (
	"go/ast"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestSprintfOfStringerReportsStaticcheckPositives(t *testing.T) {
	t.Parallel()

	input := `package sample

import "fmt"

type T1 string
type T3 int
type T6 string
type T17 = T6

func (T3) String() string { return "" }
func (T6) String() string { return "" }

type both int

func (both) String() string { return "s" }
func (both) Error() string  { return "e" }

type pointer struct{}

func (*pointer) String() string { return "" }

const verb = "%s"

func pick[A, B any](a A, _ B) A { return a }

func run(t3 T3, t6 T6, t17 T17, s fmt.Stringer, p *pointer, v pointer, b both) []string {
	return []string{
		fmt.Sprintf("%s", t3),
		fmt.Sprintf("%s", t6),
		fmt.Sprintf("%s", t17),
		fmt.Sprintf(verb, T3(4)),
		fmt.Sprintf("%s", T6("x")+"y"),
		fmt.Sprintf("%s", (T3(1))),
		fmt.Sprintf("%s", (t6 + "z")),
		fmt.Sprintf("%s", pick[T3, int](t3, 1)),
		fmt.Sprintf("%s", []T3{t3}[0:1][0]),
		fmt.Sprintf("%s", any(t3).(T3)),
		fmt.Sprintf("%s", s),
		fmt.Sprintf("%s", p),
		fmt.Sprintf("%s", &v),
		fmt.Sprintf("%s", b),
	}
}
`
	result := runOnePedanticRule(t, "sprintf-of-stringer", input)
	want := []struct {
		call string
		fix string
	}{
		{call: `fmt.Sprintf("%s", t3)`, fix: "t3.String()"},
		{call: `fmt.Sprintf("%s", t6)`, fix: "t6.String()"},
		{call: `fmt.Sprintf("%s", t17)`, fix: "t17.String()"},
		{call: `fmt.Sprintf(verb, T3(4))`, fix: "T3(4).String()"},
		{call: `fmt.Sprintf("%s", T6("x")+"y")`, fix: `(T6("x")+"y").String()`},
		{call: `fmt.Sprintf("%s", (T3(1)))`, fix: "(T3(1)).String()"},
		{call: `fmt.Sprintf("%s", (t6 + "z"))`, fix: `(t6 + "z").String()`},
		{
			call: `fmt.Sprintf("%s", pick[T3, int](t3, 1))`,
			fix: "pick[T3, int](t3, 1).String()",
		},
		{call: `fmt.Sprintf("%s", []T3{t3}[0:1][0])`, fix: "([]T3{t3}[0:1][0]).String()"},
		{call: `fmt.Sprintf("%s", any(t3).(T3))`, fix: "any(t3).(T3).String()"},
		{call: `fmt.Sprintf("%s", s)`},
		{call: `fmt.Sprintf("%s", p)`},
		{call: `fmt.Sprintf("%s", &v)`},
		{call: `fmt.Sprintf("%s", b)`},
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("sprintf-of-stringer result = %#v", result)
	}
	for index, diagnostic := range diagnostics {
		start := strings.Index(input, want[index].call)
		if diagnostic.RuleID != "sprintf-of-stringer" ||
			diagnostic.MessageKey != "string-method" ||
			diagnostic.Message !=
				"fmt.Sprintf with %s only calls this value's String method" ||
			diagnostic.Help != "call the String method directly" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(want[index].call) ||
			len(diagnostic.WithheldFixes) != 0 ||
			(len(diagnostic.Fixes) == 1) != (want[index].fix != "") {
			t.Fatalf("sprintf-of-stringer diagnostic[%d] = %#v", index, diagnostic)
		}
		if want[index].fix == "" {
			continue
		}
		fix := diagnostic.Fixes[0]
		if fix.Name != "call-string-method" ||
			fix.Safety != rules.FixSuggestion ||
			len(fix.Edits) != 1 ||
			fix.Edits[0].NewText != want[index].fix ||
			fix.Edits[0].Range != diagnostic.Range {
			t.Fatalf("sprintf-of-stringer fix[%d] = %#v", index, fix)
		}
	}
}

func TestSprintfOfStringerFixCallsStringAndCompiles(t *testing.T) {
	t.Parallel()

	input := `package sample

import "fmt"

type status int

type pair struct {
	status
}

func (status) String() string {
	return "ready"
}

func run(current status) bool {
	label := fmt.Sprintf("%s", current)
	if fmt.Sprintf("%s", status(1)) == label {
		return true
	}
	if fmt.Sprintf("%s", pair{current}.status) == label {
		return true
	}
	if fmt.Sprintf("%s", []status{current}[0]) == label {
		return true
	}
	return fmt.Sprintf("%s", pair{current}) == label
}
`
	applied := applyAllSuggestedFixes(t, runOnePedanticRule(t, "sprintf-of-stringer", input))
	want := `package sample

type status int

type pair struct {
	status
}

func (status) String() string {
	return "ready"
}

func run(current status) bool {
	label := current.String()
	if status(1).String() == label {
		return true
	}
	if (pair{current}.status).String() == label {
		return true
	}
	if ([]status{current}[0]).String() == label {
		return true
	}
	return (pair{current}).String() == label
}
`
	if applied != want {
		t.Fatalf("sprintf-of-stringer fixed source = %q", applied)
	}
	second := runOnePedanticRule(t, "sprintf-of-stringer", applied)
	if len(second.Files) != 1 || len(second.Files[0].Diagnostics) != 0 {
		t.Fatalf("fixed sprintf-of-stringer result = %#v", second)
	}
}

func TestSprintfOfStringerWithholdsFixesThatWouldDropComments(t *testing.T) {
	t.Parallel()

	input := `package sample

import "fmt"

type status int

func (status) String() string { return "ready" }

func run(current status) []string {
	return []string{
		fmt.Sprintf( /* verb */ "%s", current),
		fmt.Sprintf("%s", current /* value */),
	}
}
`
	result := runOnePedanticRule(t, "sprintf-of-stringer", input)
	if len(result.Files[0].Diagnostics) != 2 {
		t.Fatalf("sprintf-of-stringer comment result = %#v", result)
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if len(diagnostic.Fixes) != 0 ||
			len(diagnostic.WithheldFixes) != 1 ||
			diagnostic.WithheldFixes[0].Name != "call-string-method" ||
			diagnostic.WithheldFixes[0].Reason != rules.FixWithheldComments ||
			diagnostic.WithheldFixes[0].Message !=
				"replacing this formatting call would remove comments" {
			t.Fatalf(
				"sprintf-of-stringer comment diagnostic[%d] = %#v",
				index,
				diagnostic,
			)
		}
	}
}

func TestSprintfOfStringerIgnoresStaticcheckNegatives(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"fmt"
	"reflect"
)

type T1 string
type T4 int
type T5 int
type T7 []byte
type T9 string
type T11 int

type pointer struct{}

func (T4) String(arg int) string       { return "" }
func (T5) String()                     {}
func (T9) Format(f fmt.State, c rune)  {}
func (T11) Format(f fmt.State, c rune) {}
func (T11) String() string             { return "" }
func (*pointer) String() string        { return "" }

type wrongFormat int

func (wrongFormat) Format() {}
func (wrongFormat) String() string { return "" }

func Sprintf(format string, values ...any) string { return format }

func run[S fmt.Stringer](
	t1 T1,
	t4 T4,
	t5 T5,
	t7 T7,
	t9 T9,
	t11 T11,
	v pointer,
	value reflect.Value,
	generic S,
	values []any,
	dynamic string,
	w wrongFormat,
) []string {
	return []string{
		fmt.Sprintf("%s", "test"),
		fmt.Sprintf("%s", t1),
		fmt.Sprintf("%s", t4),
		fmt.Sprintf("%s", t5),
		fmt.Sprintf("%s", t7),
		fmt.Sprintf("%s", t9),
		fmt.Sprintf("%s", t11),
		fmt.Sprintf("%s", v),
		fmt.Sprintf("%s", value),
		fmt.Sprintf("%s", generic),
		fmt.Sprintf("%v", T11(1)),
		fmt.Sprintf("%s %s", t1, t1),
		fmt.Sprintf("%s", values...),
		fmt.Sprintf(dynamic, t4),
		fmt.Sprint(t11),
		Sprintf("%s", w),
	}
}
`
	result := runOnePedanticRule(t, "sprintf-of-stringer", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("sprintf-of-stringer negative result = %#v", result)
	}
}

func TestSprintfOfStringerFixesWrongFormatMethodThroughDotImport(t *testing.T) {
	t.Parallel()

	input := `package sample

import . "fmt"

type odd int

func (odd) Format(State)   {}
func (odd) String() string { return "" }

func run(value odd) string {
	return Sprintf("%s", value)
}
`
	result := runOnePedanticRule(t, "sprintf-of-stringer", input)
	if len(result.Files[0].Diagnostics) != 1 ||
		len(result.Files[0].Diagnostics[0].Fixes) != 1 ||
		len(result.Files[0].Diagnostics[0].Fixes[0].Edits) != 1 ||
		result.Files[0].Diagnostics[0].Fixes[0].Edits[0].NewText != "value.String()" {
		t.Fatalf("sprintf-of-stringer dot import result = %#v", result)
	}
}

func TestSprintfOfStringerDoesNotOverlapUnnecessarySprintf(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/stringer\n\ngo 1.25.0\n")
	writeFixture(
		t,
		filepath.Join(root, "sample.go"),
		`package sample

import "fmt"

type named string
type status string

func (status) String() string { return "" }

func run(text string, value named, current status, raw []byte) []string {
	return []string{
		fmt.Sprintf("%s", text),
		fmt.Sprintf("%s", value),
		fmt.Sprintf("%s", current),
		fmt.Sprintf("%s", raw),
	}
}
`,
	)
	result := runRulesInDirectory(t, root, "sprintf-of-stringer", "unnecessary-sprintf")
	got := make([]string, 0, 4)
	for _, diagnostic := range result.Files[0].Diagnostics {
		got = append(got, diagnostic.RuleID)
	}
	want := []string{
		"unnecessary-sprintf",
		"unnecessary-sprintf",
		"sprintf-of-stringer",
		"unnecessary-sprintf",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("combined rule IDs = %v", got)
	}
}

func TestSprintfOfStringerMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	metadata, found := registry.Metadata("sprintf-of-stringer")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetStyle}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireTypes ||
		!reflect.DeepEqual(metadata.NodeInterests, []rules.NodeKind{rules.NodeCallExpr}) ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		len(metadata.Fixes) != 1 ||
		metadata.Fixes[0].Name != "call-string-method" ||
		metadata.Fixes[0].Safety != rules.FixSuggestion ||
		!strings.Contains(metadata.Documentation, "Staticcheck's S1025") {
		t.Fatalf("sprintf-of-stringer metadata = %#v, found = %v", metadata, found)
	}
}

func TestSprintfOfStringerRejectsInvalidInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewSprintfOfStringerRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, nil) = %#v, %v", findings, err)
	}
	if findings, err := rule.RunTypes(nil, &ast.CallExpr{}); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, call) = %#v, %v", findings, err)
	}
}

func BenchmarkSprintfOfStringerPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"sprintf-of-stringer",
		"package sample\nimport \"fmt\"\ntype s int\nfunc (s) String() string { return \"\" }\nfunc run(v s) string { return fmt.Sprintf(\"%s\", v) }\n",
	)
}
