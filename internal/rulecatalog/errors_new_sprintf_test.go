package rulecatalog_test

import (
	"go/ast"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestErrorsNewSprintfReportsFormattedMessages(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"errors"
	"fmt"
	format "fmt"
)

const pattern = "user %d"

func run(id int, err error, dynamic string, values []any) []error {
	return []error{
		errors.New(fmt.Sprintf("%d", id)),
		errors.New(format.Sprintf("user %d", id)),
		errors.New(fmt.Sprintf(pattern, id)),
		errors.New(fmt.Sprintf("plain")),
		errors.New(fmt.Sprintf("%d%%", values...)),
		errors.New((fmt.Sprintf("paren %d", id))),
		errors.New(fmt.Sprintf("%w", err)),
		errors.New(fmt.Sprintf("%+w", err)),
		errors.New(fmt.Sprintf(dynamic, id)),
		errors.New(fmt.Sprintf("%[1]d", id)),
		errors.New(fmt.Sprintf("dangling %", id)),
	}
}
`
	result := runOnePedanticRule(t, "errors-new-sprintf", input)
	want := []struct {
		call string
		fixed bool
	}{
		{call: `errors.New(fmt.Sprintf("%d", id))`, fixed: true},
		{call: `errors.New(format.Sprintf("user %d", id))`, fixed: true},
		{call: `errors.New(fmt.Sprintf(pattern, id))`, fixed: true},
		{call: `errors.New(fmt.Sprintf("plain"))`, fixed: true},
		{call: `errors.New(fmt.Sprintf("%d%%", values...))`, fixed: true},
		{call: `errors.New((fmt.Sprintf("paren %d", id)))`, fixed: true},
		{call: `errors.New(fmt.Sprintf("%w", err))`},
		{call: `errors.New(fmt.Sprintf("%+w", err))`},
		{call: `errors.New(fmt.Sprintf(dynamic, id))`},
		{call: `errors.New(fmt.Sprintf("%[1]d", id))`},
		{call: `errors.New(fmt.Sprintf("dangling %", id))`},
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("errors-new-sprintf result = %#v", result)
	}
	for index, diagnostic := range diagnostics {
		start := strings.Index(input, want[index].call)
		if diagnostic.RuleID != "errors-new-sprintf" ||
			diagnostic.MessageKey != "errors-new-sprintf" ||
			diagnostic.Message !=
				"errors.New(fmt.Sprintf(...)) can be fmt.Errorf(...)" ||
			diagnostic.Help != "pass the format and its arguments to fmt.Errorf" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(want[index].call) ||
			len(diagnostic.WithheldFixes) != 0 ||
			(len(diagnostic.Fixes) == 1) != want[index].fixed {
			t.Fatalf("errors-new-sprintf diagnostic[%d] = %#v", index, diagnostic)
		}
		if want[index].fixed &&
			(diagnostic.Fixes[0].Name != "use-fmt-errorf" ||
				diagnostic.Fixes[0].Safety != rules.FixSafe ||
				len(diagnostic.Fixes[0].RequiredImports) != 0) {
			t.Fatalf("errors-new-sprintf fix[%d] = %#v", index, diagnostic.Fixes[0])
		}
	}
}

func TestErrorsNewSprintfFixReturnsTheSameErrorAndCompiles(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"errors"
	"fmt"
)

func run(id int, values []any) []error {
	return []error{
		errors.New(fmt.Sprintf("user %d", id)),
		errors.New(
			fmt.Sprintf(
				"multi %d", // the identifier
				id,
			),
		),
		errors.New((fmt.Sprintf("%d %d", values...))),
	}
}
`
	result := runOnePedanticRule(t, "errors-new-sprintf", input)
	applied := applyAllSafeFixes(t, result)
	want := `package sample

import (
	"fmt"
)

func run(id int, values []any) []error {
	return []error{
		fmt.Errorf("user %d", id),
		fmt.Errorf(
			"multi %d", // the identifier
			id,
		),
		fmt.Errorf("%d %d", values...),
	}
}
`
	if applied != want {
		t.Fatalf("errors-new-sprintf fixed source = %q", applied)
	}
	second := runOnePedanticRule(t, "errors-new-sprintf", applied)
	if len(second.Files) != 1 || len(second.Files[0].Diagnostics) != 0 {
		t.Fatalf("fixed errors-new-sprintf result = %#v", second)
	}
}

func TestErrorsNewSprintfKeepsTheErrorsImportWhenStillUsed(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"errors"
	"fmt"
)

var errSentinel = errors.New("sentinel")

func run(id int) error {
	return errors.New(fmt.Sprintf("user %d", id))
}
`
	applied := applyAllSafeFixes(t, runOnePedanticRule(t, "errors-new-sprintf", input))
	if !strings.Contains(applied, "\t\"errors\"\n") ||
		!strings.Contains(applied, `return fmt.Errorf("user %d", id)`) {
		t.Fatalf("errors-new-sprintf fixed source = %q", applied)
	}
}

func TestErrorsNewSprintfWithholdsFixesThatWouldDropComments(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"errors"
	"fmt"
)

func run(id int) []error {
	return []error{
		errors.New( /* before */ fmt.Sprintf("user %d", id)),
		errors.New(fmt.Sprintf("user %d", id) /* after */),
		errors. /* name */ New(fmt.Sprintf("user %d", id)),
	}
}
`
	result := runOnePedanticRule(t, "errors-new-sprintf", input)
	if len(result.Files[0].Diagnostics) != 3 {
		t.Fatalf("errors-new-sprintf comment result = %#v", result)
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if len(diagnostic.Fixes) != 0 ||
			len(diagnostic.WithheldFixes) != 1 ||
			diagnostic.WithheldFixes[0].Name != "use-fmt-errorf" ||
			diagnostic.WithheldFixes[0].Reason != rules.FixWithheldComments ||
			diagnostic.WithheldFixes[0].Message !=
				"removing the errors.New call would remove comments" {
			t.Fatalf(
				"errors-new-sprintf comment diagnostic[%d] = %#v",
				index,
				diagnostic,
			)
		}
	}
}

func TestErrorsNewSprintfIgnoresOtherCalls(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"errors"
	"fmt"
)

type maker struct{}

func (maker) New(text string) error { return errors.New(text) }

func Sprintf(format string, values ...any) string { return format }

func run(id int, text string, m maker) []error {
	return []error{
		fmt.Errorf("%d", id),
		errors.New(""),
		errors.New(text),
		errors.New(fmt.Sprint(id)),
		errors.New(text + fmt.Sprintf("%d", id)),
		m.New(fmt.Sprintf("%d", id)),
		errors.New(Sprintf("%d", id)),
	}
}
`
	result := runOnePedanticRule(t, "errors-new-sprintf", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("errors-new-sprintf negative result = %#v", result)
	}
}

func TestErrorsNewSprintfFixesDotImportedSprintf(t *testing.T) {
	t.Parallel()

	// Errorf names fmt.Errorf through the dot import, so the fix renames
	// Sprintf in place, and the errors import it leaves unused goes.
	input := `package sample

import (
	"errors"
	. "fmt"
)

func run(id int) error {
	return errors.New(Sprintf("%d", id))
}

func label(id int) string { return Sprint(id) }
`
	applied := applyAllSafeFixes(t, runOnePedanticRule(t, "errors-new-sprintf", input))
	want := `package sample

import (
	. "fmt"
)

func run(id int) error {
	return Errorf("%d", id)
}

func label(id int) string {
	return Sprint(id)
}
`
	if applied != want {
		t.Fatalf("errors-new-sprintf fixed source = %q", applied)
	}
	if second := runOnePedanticRule(t, "errors-new-sprintf", applied);
		len(second.Files) != 1 || len(second.Files[0].Diagnostics) != 0 {
		t.Fatalf("fixed errors-new-sprintf result = %#v", second)
	}
}

func TestErrorsNewSprintfReportsShadowedDotImportWithoutFix(t *testing.T) {
	t.Parallel()

	// A local Errorf hides fmt.Errorf at the call, so no rename is safe.
	input := `package sample

import (
	"errors"
	. "fmt"
)

func run(id int) error {
	Errorf := func(format string, arguments ...any) error { return nil }
	_ = Errorf
	return errors.New(Sprintf("%d", id))
}
`
	result := runOnePedanticRule(t, "errors-new-sprintf", input)
	if len(result.Files[0].Diagnostics) != 1 ||
		len(result.Files[0].Diagnostics[0].Fixes) != 0 ||
		len(result.Files[0].Diagnostics[0].WithheldFixes) != 0 {
		t.Fatalf("errors-new-sprintf shadowed dot import result = %#v", result)
	}
}

func TestErrorsNewSprintfMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	metadata, found := registry.Metadata("errors-new-sprintf")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetStyle}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireTypes ||
		!reflect.DeepEqual(metadata.NodeInterests, []rules.NodeKind{rules.NodeCallExpr}) ||
		!reflect.DeepEqual(metadata.Categories, []rules.Category{rules.CategoryStyle}) ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		len(metadata.Fixes) != 1 ||
		metadata.Fixes[0].Name != "use-fmt-errorf" ||
		metadata.Fixes[0].Safety != rules.FixSafe ||
		!strings.Contains(metadata.Documentation, "Staticcheck's S1028") {
		t.Fatalf("errors-new-sprintf metadata = %#v, found = %v", metadata, found)
	}
}

func TestErrorsNewSprintfRejectsInvalidInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewErrorsNewSprintfRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, nil) = %#v, %v", findings, err)
	}
	if findings, err := rule.RunTypes(nil, &ast.CallExpr{}); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, call) = %#v, %v", findings, err)
	}
}

func BenchmarkErrorsNewSprintfPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"errors-new-sprintf",
		"package sample\nimport (\n\t\"errors\"\n\t\"fmt\"\n)\nfunc run(n int) error { return errors.New(fmt.Sprintf(\"%d\", n)) }\n",
	)
}

func TestErrorsNewSprintfPrunesTheDotImportItLeavesUnused(t *testing.T) {
	t.Parallel()

	// errors and fmt are both dot-imported; the fix removes the last use of
	// errors, whose dot import then goes, and a local Errorf declared after
	// the call does not hide fmt.Errorf at it.
	input := `package sample

import (
	. "errors"
	. "fmt"
)

func run(id int) error {
	err := New(Sprintf("%d", id))
	Errorf := 1
	_ = Errorf
	return err
}
`
	applied := applyAllSafeFixes(t, runOnePedanticRule(t, "errors-new-sprintf", input))
	want := `package sample

import (
	. "fmt"
)

func run(id int) error {
	err := Errorf("%d", id)
	Errorf := 1
	_ = Errorf
	return err
}
`
	if applied != want {
		t.Fatalf("errors-new-sprintf fixed source = %q", applied)
	}
	if second := runOnePedanticRule(t, "errors-new-sprintf", applied);
		len(second.Files) != 1 || len(second.Files[0].Diagnostics) != 0 {
		t.Fatalf("fixed errors-new-sprintf result = %#v", second)
	}
}
