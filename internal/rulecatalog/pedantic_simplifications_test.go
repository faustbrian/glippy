package rulecatalog_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestNeedlessBlankIdentifierReportsDiscardOnlyForms(t *testing.T) {
	t.Parallel()

	input := `package sample

func run(values []string, receive <-chan string) {
	for _ = range values {}
	for _, _ = range values {}
	for index, _ := range values { _ = index }
	_ = <-receive
	_, _ = <-receive
	for _, value := range values { _ = value }
	value, ok := <-receive
	_, _ = value, ok
}
`
	result := runOnePedanticRule(t, "needless-blank-identifier", input)
	want := []string{
		"_ = range values",
		"_, _ = range values",
		"index, _ := range values",
		"_ = <-receive",
		"_, _ = <-receive",
	}
	assertPedanticSimplificationRanges(
		t,
		input,
		result,
		"needless-blank-identifier",
		"omit-blank-identifier",
		want,
	)
	for _, diagnostic := range result.Files[0].Diagnostics {
		if len(diagnostic.Fixes) != 1 ||
			diagnostic.Fixes[0].Name != "remove-blank-identifier" ||
			diagnostic.Fixes[0].Safety != rules.FixSuggestion {
			t.Fatalf("needless-blank-identifier fixes = %#v", diagnostic.Fixes)
		}
	}
}

func TestRedundantClosureReportsDirectDelegationOnly(t *testing.T) {
	t.Parallel()

	input := `package sample

import "strings"

func sink(string) {}
func transform(func(string) string) {}

func run(prefix string) {
	transform(func(value string) string { return strings.TrimSpace(value) })
	callback := func(value string) { sink(value) }
	_ = callback
	transform(func(value string) string { return strings.TrimSpace(prefix + value) })
	_ = func(value string) string { value = prefix + value; return strings.TrimSpace(value) }
}
`
	result := runOnePedanticRule(t, "redundant-closure", input)
	want := []string{
		"func(value string) string { return strings.TrimSpace(value) }",
		"func(value string) { sink(value) }",
	}
	assertPedanticSimplificationRanges(
		t,
		input,
		result,
		"redundant-closure",
		"direct-delegation",
		want,
	)
}

func TestRedundantNilCheckReportsLenEquivalentConditions(t *testing.T) {
	t.Parallel()

	input := `package sample

const one = 1

func run(values []string, mapping map[string]int, receive chan string, array *[2]string) {
	if values != nil && len(values) > 0 {}
	if mapping == nil || len(mapping) == 0 {}
	if receive != nil && len(receive) >= one {}
	if values != nil && len(values) == 0 {}
	if array != nil && len(array) > 0 {}
	if values == nil || len(values) == one {}
	if values == nil || len(values) <= -1 {}
	if values == nil || len(values) < -1 {}
	if values != nil && len(values) >= -1 {}
	if values != nil && len(values) > -1 {}
}
`
	result := runOnePedanticRule(t, "redundant-nil-check", input)
	want := []string{
		"values != nil && len(values) > 0",
		"mapping == nil || len(mapping) == 0",
		"receive != nil && len(receive) >= one",
	}
	replacements := []string{"len(values) > 0", "len(mapping) == 0", "len(receive) >= one"}
	assertPedanticSimplificationRanges(
		t,
		input,
		result,
		"redundant-nil-check",
		"omit-nil-check",
		want,
	)
	for index, diagnostic := range result.Files[0].Diagnostics {
		if len(diagnostic.Fixes) != 1 ||
			diagnostic.Fixes[0].Name != "remove-redundant-nil-check" ||
			diagnostic.Fixes[0].Safety != rules.FixSafe ||
			len(diagnostic.Fixes[0].Edits) != 1 ||
			diagnostic.Fixes[0].Edits[0].NewText != replacements[index] {
			t.Fatalf("redundant-nil-check diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestRedundantNilCheckSafeFixPreservesRetainedComments(t *testing.T) {
	t.Parallel()

	input := `package sample

func run(values []string) {
	if values != nil /* keep nil-check context */ && len(values) > 0 {}
	if values != nil && len(/* keep length context */ values) > 0 {}
}
`
	result := runOnePedanticRule(t, "redundant-nil-check", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 2 {
		t.Fatalf("redundant-nil-check result = %#v", result)
	}
	if len(result.Files[0].Diagnostics[0].Fixes) != 0 {
		t.Fatalf("removed-comment diagnostic = %#v", result.Files[0].Diagnostics[0])
	}
	if !reflect.DeepEqual(
		result.Files[0].Diagnostics[0].WithheldFixes,
		[]rules.WithheldFix{
			{
				Name: "remove-redundant-nil-check",
				Reason: rules.FixWithheldComments,
				Message: "removing this nil check would remove comments",
			},
		},
	) {
		t.Fatalf("removed-comment diagnostic = %#v", result.Files[0].Diagnostics[0])
	}
	fixed := result.Files[0].Diagnostics[1]
	if len(fixed.Fixes) != 1 ||
		fixed.Fixes[0].Safety != rules.FixSafe ||
		len(fixed.Fixes[0].Edits) != 1 ||
		fixed.Fixes[0].Edits[0].NewText != "len(/* keep length context */ values) > 0" {
		t.Fatalf("retained-comment diagnostic = %#v", fixed)
	}
}

func TestTimeConvenienceRulesReportExactCallsAndSuggestions(t *testing.T) {
	t.Parallel()

	input := `package sample

import clock "time"

func run(start, deadline clock.Time) {
	_ = clock.Now().Sub(start)
	_ = deadline.Sub(clock.Now())
	_ = start.Sub(deadline)
}
`
	tests := []struct {
		id string
		messageKey string
		text string
		fix string
		replacement string
	}{
		{
			"time-since",
			"use-time-since",
			"clock.Now().Sub(start)",
			"use-time-since",
			"clock.Since(start)",
		},
		{
			"time-until",
			"use-time-until",
			"deadline.Sub(clock.Now())",
			"use-time-until",
			"clock.Until(deadline)",
		},
	}
	for _, test := range tests {
		test := test
		t.Run(
			test.id,
			func(t *testing.T) {
				t.Parallel()
				result := runOnePedanticRule(t, test.id, input)
				assertPedanticSimplificationRanges(
					t,
					input,
					result,
					test.id,
					test.messageKey,
					[]string{test.text},
				)
				diagnostic := result.Files[0].Diagnostics[0]
				if len(diagnostic.Fixes) != 1 ||
					diagnostic.Fixes[0].Name != test.fix ||
					diagnostic.Fixes[0].Safety != rules.FixSuggestion ||
					len(diagnostic.Fixes[0].Edits) != 1 ||
					diagnostic.Fixes[0].Edits[0].NewText != test.replacement {
					t.Fatalf("%s fixes = %#v", test.id, diagnostic.Fixes)
				}
			},
		)
	}
}

func TestTimeConvenienceRulesFixThroughADotImport(t *testing.T) {
	t.Parallel()

	input := `package sample

import . "time"

func run(start, deadline Time) {
	_ = Now().Sub(start)
	_ = deadline.Sub(Now())
}

func shadowed(start, deadline Time, Since, Until int) {
	_ = Now().Sub(start)
	_ = deadline.Sub(Now())
}

func commented(start, deadline Time) {
	_ = Now(/* keep */).Sub(start)
	_ = deadline.Sub(Now(/* keep */))
}
`
	for id, replacement := range
		map[string]string{"time-since": "Since(start)", "time-until": "Until(deadline)"} {
		t.Run(
			id,
			func(t *testing.T) {
				t.Parallel()
				diagnostics := runOnePedanticRule(t, id, input).Files[0].Diagnostics
				if len(diagnostics) != 3 ||
					len(diagnostics[0].Fixes) != 1 ||
					len(diagnostics[0].Fixes[0].Edits) != 1 ||
					diagnostics[0].Fixes[0].Edits[0].NewText != replacement ||
					len(diagnostics[1].Fixes) != 0 ||
					len(diagnostics[1].WithheldFixes) != 0 ||
					len(diagnostics[2].Fixes) != 0 ||
					len(diagnostics[2].WithheldFixes) != 1 {
					t.Fatalf("%s dot import diagnostics = %#v", id, diagnostics)
				}
			},
		)
	}
}

func TestPedanticSimplificationSuggestionsPreserveComments(t *testing.T) {
	t.Parallel()

	tests := []struct {
		id string
		input string
		fix string
		message string
	}{
		{
			"needless-blank-identifier",
			"package sample\nfunc run(values []int) { for _, /* keep */ _ = range values {} }\n",
			"remove-blank-identifier",
			"removing this blank-identifier assignment would remove comments",
		},
		{
			"time-since",
			"package sample\nimport \"time\"\nfunc run(start time.Time) { _ = time.Now().Sub(/* keep */ start) }\n",
			"use-time-since",
			"rewriting this duration calculation would remove comments",
		},
		{
			"time-until",
			"package sample\nimport \"time\"\nfunc run(deadline time.Time) { _ = deadline.Sub(/* keep */ time.Now()) }\n",
			"use-time-until",
			"rewriting this duration calculation would remove comments",
		},
	}
	for _, test := range tests {
		test := test
		t.Run(
			test.id,
			func(t *testing.T) {
				t.Parallel()
				result := runOnePedanticRule(t, test.id, test.input)
				diagnostic := result.Files[0].Diagnostics[0]
				if len(result.Files) != 1 ||
					len(result.Files[0].Diagnostics) != 1 ||
					len(diagnostic.Fixes) != 0 ||
					!reflect.DeepEqual(
						diagnostic.WithheldFixes,
						[]rules.WithheldFix{
							{
								Name: test.fix,
								Reason: rules.FixWithheldComments,
								Message: test.message,
							},
						},
					) {
					t.Fatalf("%s comment result = %#v", test.id, result)
				}
			},
		)
	}
}

func TestBufferStringConversionReportsDirectBufferMethods(t *testing.T) {
	t.Parallel()

	input := `package sample

import "bytes"

type other struct{}
func (other) Bytes() []byte { return nil }
func (other) String() string { return "" }

func run(buffer *bytes.Buffer, values map[string]int, custom other) {
	_ = string(buffer.Bytes())
	_ = []byte(buffer.String())
	_ = values[string(buffer.Bytes())]
	_ = string(custom.Bytes())
	_ = []byte(custom.String())
}
`
	result := runOnePedanticRule(t, "buffer-string-conversion", input)
	want := []string{"string(buffer.Bytes())", "[]byte(buffer.String())"}
	assertPedanticSimplificationRanges(
		t,
		input,
		result,
		"buffer-string-conversion",
		"use-buffer-method",
		want,
	)
}

func TestUnnecessaryFormatReportsLiteralFormatsWithoutArguments(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"fmt"
	"log"
	"testing"
)

func run(t *testing.T, value, format string) {
	_ = fmt.Sprintf("literal")
	const constant = "constant"
	_ = fmt.Sprintf(constant)
	fmt.Printf("literal")
	log.Printf("literal")
	t.Logf("literal")
	_ = fmt.Sprintf("value=%s", value)
	_ = fmt.Sprintf("literal", value)
	_ = fmt.Sprintf(format)
	_ = fmt.Sprintf("100%%")
}
`
	result := runOnePedanticRule(t, "unnecessary-format", input)
	want := []string{`fmt.Sprintf("literal")`, "fmt.Sprintf(constant)"}
	assertPedanticSimplificationRanges(
		t,
		input,
		result,
		"unnecessary-format",
		"omit-formatting",
		want,
	)
	for index, replacement := range []string{`"literal"`, "constant"} {
		diagnostic := result.Files[0].Diagnostics[index]
		if len(diagnostic.Fixes) != 1 ||
			diagnostic.Fixes[0].Name != "use-format-operand" ||
			diagnostic.Fixes[0].Safety != rules.FixSuggestion ||
			len(diagnostic.Fixes[0].Edits) != 1 ||
			diagnostic.Fixes[0].Edits[0].NewText != replacement {
			t.Fatalf("unnecessary-format diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestUnnecessaryFormatPreservesRetainedCommentsAndWithholdsLossyFixes(t *testing.T) {
	t.Parallel()

	input := `package sample

import "fmt"

func run() {
	_ = fmt.Sprintf(/* explanation */ "outside")
	_ = fmt.Sprintf((/* retained */ "inside"))
}
`
	result := runOnePedanticRule(t, "unnecessary-format", input)
	assertPedanticSimplificationRanges(
		t,
		input,
		result,
		"unnecessary-format",
		"omit-formatting",
		[]string{
			`fmt.Sprintf(/* explanation */ "outside")`,
			`fmt.Sprintf((/* retained */ "inside"))`,
		},
	)
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics[0].Fixes) != 0 ||
		!reflect.DeepEqual(
			diagnostics[0].WithheldFixes,
			[]rules.WithheldFix{
				{
					Name: "use-format-operand",
					Reason: rules.FixWithheldComments,
					Message: "replacing this formatting call would remove comments",
				},
			},
		) {
		t.Fatalf("outside-comment diagnostic = %#v", diagnostics[0])
	}
	if len(diagnostics[1].Fixes) != 1 ||
		len(diagnostics[1].Fixes[0].Edits) != 1 ||
		diagnostics[1].Fixes[0].Edits[0].NewText != `(/* retained */ "inside")` {
		t.Fatalf("retained-comment diagnostic = %#v", diagnostics[1])
	}
}

func TestUnnecessaryFormatOffersTheConstantOnlyWhereItCompiles(t *testing.T) {
	t.Parallel()

	input := `package sample

import "fmt"

type label string

func use(string) {}

func run(text string) int {
	switch text {
	case fmt.Sprintf("a"), "a":
		return 1
	}
	keys := map[string]int{fmt.Sprintf("k"): 1, "k2": 2}
	_ = fmt.Sprintf("idx")[5]
	_ = fmt.Sprintf("sub")[1:9]
	_ = label(fmt.Sprintf("named"))
	_ = fmt.Sprintf("left") + text
	switch text {
	case fmt.Sprintf("x" + "y"), "xy":
	}
	use(fmt.Sprintf("p" + "q"))
	assigned := fmt.Sprintf("assigned")
	_ = []string{assigned, fmt.Sprintf("element")}
	return keys[text] + len(fmt.Sprintf("ab"))
}
`
	result := runOnePedanticRule(t, "unnecessary-format", input)
	want := []struct {
		call string
		fixed bool
	}{
		{call: `fmt.Sprintf("a")`},
		{call: `fmt.Sprintf("k")`},
		{call: `fmt.Sprintf("idx")`},
		{call: `fmt.Sprintf("sub")`},
		{call: `fmt.Sprintf("named")`},
		{call: `fmt.Sprintf("left")`},
		{call: `fmt.Sprintf("x" + "y")`},
		{call: `fmt.Sprintf("p" + "q")`, fixed: true},
		{call: `fmt.Sprintf("assigned")`, fixed: true},
		{call: `fmt.Sprintf("element")`, fixed: true},
		{call: `fmt.Sprintf("ab")`},
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("unnecessary-format context result = %#v", result)
	}
	for index, diagnostic := range diagnostics {
		start := strings.Index(input, want[index].call)
		if diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(want[index].call) ||
			len(diagnostic.WithheldFixes) != 0 ||
			(len(diagnostic.Fixes) == 1) != want[index].fixed {
			t.Fatalf(
				"unnecessary-format context diagnostic[%d] = %#v",
				index,
				diagnostic,
			)
		}
	}
	applied := applyAllSuggestedFixes(t, result)
	if !strings.Contains(applied, `assigned := "assigned"`) ||
		!strings.Contains(applied, `[]string{assigned, "element"}`) ||
		!strings.Contains(applied, `use("p" + "q")`) ||
		!strings.Contains(applied, `case fmt.Sprintf("a"), "a":`) {
		t.Fatalf("unnecessary-format fixed source = %q", applied)
	}
	second := runOnePedanticRule(t, "unnecessary-format", applied)
	if len(second.Files) != 1 || len(second.Files[0].Diagnostics) != 8 {
		t.Fatalf("fixed unnecessary-format result = %#v", second)
	}
}

func TestUnnecessaryFormatFixesADotImportedSprintf(t *testing.T) {
	t.Parallel()

	input := `package sample

import . "fmt"

func run() string {
	return Sprintf("ready")
}
`
	result := runOnePedanticRule(t, "unnecessary-format", input)
	if len(result.Files[0].Diagnostics) != 1 ||
		len(result.Files[0].Diagnostics[0].Fixes) != 1 ||
		len(result.Files[0].Diagnostics[0].Fixes[0].Edits) != 1 ||
		result.Files[0].Diagnostics[0].Fixes[0].Edits[0].NewText != `"ready"` {
		t.Fatalf("unnecessary-format dot import result = %#v", result)
	}
}

func TestInefficientStringComparisonReportsMatchingCaseNormalization(t *testing.T) {
	t.Parallel()

	input := `package sample

import "strings"

func run(left, right string) {
	_ = strings.ToLower(left) == strings.ToLower(right)
	_ = strings.ToUpper(left) != strings.ToUpper(right)
	_ = strings.ToLower(left) == strings.ToUpper(right)
	_ = strings.ToLower(left) == strings.ToLower(left)
}
`
	result := runOnePedanticRule(t, "inefficient-string-comparison", input)
	want := []string{
		"strings.ToLower(left) == strings.ToLower(right)",
		"strings.ToUpper(left) != strings.ToUpper(right)",
	}
	assertPedanticSimplificationRanges(
		t,
		input,
		result,
		"inefficient-string-comparison",
		"use-equal-fold",
		want,
	)
}

func TestPedanticSimplificationMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]struct {
		interests []rules.NodeKind
		fixes []rules.FixMetadata
	}{
		"needless-blank-identifier": {
			[]rules.NodeKind{rules.NodeAssignStmt, rules.NodeRangeStmt},
			[]rules.FixMetadata{
				{
					Name: "remove-blank-identifier",
					Description: "remove the unnecessary blank-identifier assignment",
					Safety: rules.FixSuggestion,
				},
			},
		},
		"redundant-closure": {[]rules.NodeKind{rules.NodeFuncLit}, nil},
		"redundant-nil-check": {
			[]rules.NodeKind{rules.NodeBinaryExpr},
			[]rules.FixMetadata{
				{
					Name: "remove-redundant-nil-check",
					Description: "replace the condition with its equivalent length comparison",
					Safety: rules.FixSafe,
				},
			},
		},
		"time-since": {
			[]rules.NodeKind{rules.NodeCallExpr},
			[]rules.FixMetadata{
				{
					Name: "use-time-since",
					Description: "replace time.Now().Sub with time.Since",
					Safety: rules.FixSuggestion,
				},
			},
		},
		"time-until": {
			[]rules.NodeKind{rules.NodeCallExpr},
			[]rules.FixMetadata{
				{
					Name: "use-time-until",
					Description: "replace Time.Sub(time.Now()) with time.Until",
					Safety: rules.FixSuggestion,
				},
			},
		},
		"buffer-string-conversion": {[]rules.NodeKind{rules.NodeFile}, nil},
		"unnecessary-format": {
			[]rules.NodeKind{rules.NodeCallExpr},
			[]rules.FixMetadata{
				{
					Name: "use-format-operand",
					Description: "replace fmt.Sprintf with its constant format operand",
					Safety: rules.FixSuggestion,
				},
			},
		},
		"inefficient-string-comparison": {[]rules.NodeKind{rules.NodeBinaryExpr}, nil},
	}
	for id, expected := range want {
		metadata, found := registry.Metadata(id)
		if !found ||
			metadata.DefaultSeverity != rules.SeverityWarn ||
			!reflect.DeepEqual(
				metadata.Presets,
				[]rules.Preset{rules.PresetPedantic},
			) ||
			metadata.MinimumGoVersion != "1.25" ||
			metadata.Requirement != rules.RequireTypes ||
			!reflect.DeepEqual(metadata.NodeInterests, expected.interests) ||
			metadata.RunOnGenerated ||
			metadata.RunDespiteTypeErrors ||
			!reflect.DeepEqual(metadata.Fixes, expected.fixes) {
			t.Fatalf("%s metadata = %#v, found = %v", id, metadata, found)
		}
	}
}

func BenchmarkPedanticSimplificationPackageAnalysis(b *testing.B) {
	tests := []struct {
		id string
		input string
	}{
		{
			"needless-blank-identifier",
			"package sample\nfunc run(values []int) { for _, _ = range values {} }\n",
		},
		{
			"redundant-closure",
			"package sample\nfunc sink(string) {}\nfunc run() { _ = func(value string) { sink(value) } }\n",
		},
		{
			"redundant-nil-check",
			"package sample\nfunc run(values []int) { if values != nil && len(values) > 0 {} }\n",
		},
		{
			"time-since",
			"package sample\nimport \"time\"\nfunc run(start time.Time) { _ = time.Now().Sub(start) }\n",
		},
		{
			"time-until",
			"package sample\nimport \"time\"\nfunc run(deadline time.Time) { _ = deadline.Sub(time.Now()) }\n",
		},
		{
			"buffer-string-conversion",
			"package sample\nimport \"bytes\"\nfunc run(buffer *bytes.Buffer) { _ = string(buffer.Bytes()) }\n",
		},
		{
			"unnecessary-format",
			"package sample\nimport \"fmt\"\nfunc run() { _ = fmt.Sprintf(\"literal\") }\n",
		},
		{
			"inefficient-string-comparison",
			"package sample\nimport \"strings\"\nfunc run(left, right string) { _ = strings.ToLower(left) == strings.ToLower(right) }\n",
		},
	}
	for _, test := range tests {
		test := test
		b.Run(
			test.id,
			func(b *testing.B) {
				benchmarkPedanticExpressionRule(b, test.id, test.input)
			},
		)
	}
}

func assertPedanticSimplificationRanges(
	t *testing.T,
	input string,
	result analysis.PackageResult,
	ruleID string,
	messageKey string,
	want []string,
) {
	t.Helper()
	if len(result.Files) != 1 {
		t.Fatalf("%s result files = %#v", ruleID, result.Files)
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("%s diagnostics = %#v, want %d", ruleID, diagnostics, len(want))
	}
	searchFrom := 0
	for index, diagnostic := range diagnostics {
		relative := strings.Index(input[searchFrom:], want[index])
		if relative < 0 {
			t.Fatalf("missing diagnostic text %q", want[index])
		}
		start := searchFrom + relative
		if diagnostic.RuleID != ruleID ||
			diagnostic.MessageKey != messageKey ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(want[index]) {
			t.Fatalf("%s diagnostic[%d] = %#v", ruleID, index, diagnostic)
		}
		searchFrom = start + len(want[index])
	}
}
