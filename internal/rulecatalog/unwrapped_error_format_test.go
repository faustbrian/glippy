package rulecatalog_test

import (
	"go/ast"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	fixengine "github.com/faustbrian/glippy/internal/fix"
	glippyformat "github.com/faustbrian/glippy/internal/format"
	"github.com/faustbrian/glippy/internal/rules"
)

// unwrappedErrorFormatInput holds the shapes of go-errorlint's fmt.Errorf
// check and near misses written for these rules.
const unwrappedErrorFormatInput = `package sample

import (
	"errors"
	"fmt"
)

var ErrInvalid = errors.New("invalid")

type codeError struct{}

func (*codeError) Error() string { return "code" }

const prefix = "load: %v"

func errorf(format string, args ...any) error { return fmt.Errorf(format, args...) }

func generic[E error](cause E) error { return fmt.Errorf("generic: %v", cause) }

func cases(err, other error, code *codeError, name string, width int, args []any) []error {
	return []error{
		fmt.Errorf("load: %v", err),
		fmt.Errorf("load %s: %s", name, err),
		fmt.Errorf("load: %q and %+v", err, other),
		fmt.Errorf("code: %v", code),
		fmt.Errorf("%[2]v at %[1]s", name, err),
		fmt.Errorf(prefix, err),
		fmt.Errorf("load \t%v", err),
		fmt.Errorf("%w: %v", ErrInvalid, err),
		fmt.Errorf("%w: %w", ErrInvalid, err),
		fmt.Errorf("load: %w (%[1]v)", err),
		fmt.Errorf("load: %v", err.Error()),
		fmt.Errorf("load: %T", err),
		fmt.Errorf("load: %v", nil),
		fmt.Errorf("load: %v", name),
		fmt.Errorf("%!", err),
		fmt.Errorf("load: %v", args...),
		errorf("load: %v", err),
		fmt.Errorf("load: %10v", err),
		fmt.Errorf("%*d: %v", width, 3, err),
		fmt.Errorf("100%%: %v", err),
		fmt.Errorf("%v: %v", err, other),
		fmt.Errorf("load: %v\n", err),
		fmt.Errorf(name, err),
		fmt.Errorf("%[x]v", err),
		fmt.Errorf("%[]v", err),
		fmt.Errorf("%[0]v", err),
		fmt.Errorf("%[1", err),
		fmt.Errorf("%.[x]v", err),
		fmt.Errorf("%5[0]v", err),
		fmt.Errorf("%.5", err),
		fmt.Errorf(` +
	"`raw: %v`" +
	`, err),
		fmt.Errorf(` +
	"`raw\r: %v`" +
	`, err),
	}
}
`

func TestUnwrappedErrorFormatReportsCallsThatWrapNothing(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "unwrapped-error-format", unwrappedErrorFormatInput)
	want := []struct {
		text string
		verb rune
		fix bool
	}{
		{"cause", 'v', true},
		{"err", 'v', true},
		{"err", 's', true},
		{"err", 'q', false},
		{"other", 'v', false},
		{"code", 'v', true},
		{"err", 'v', false},
		{"err", 'v', false},
		{"err", 'v', false},
		{"err", 'v', false},
		{"err", 'v', true},
		{"err", 'v', true},
		{"err", 'v', true},
		{"other", 'v', true},
		{"err", 'v', true},
		{"err", 'v', true},
		{"err", 'v', false},
	}
	assertUnwrappedErrors(t, result, "unwrapped-error-format", want)
	fixed := applyUnwrappedErrorFixes(t, result)
	for _, line := range
		[]string{
			`fmt.Errorf("load: %w", err),`,
			`fmt.Errorf("load %s: %w", name, err),`,
			`fmt.Errorf("code: %w", code),`,
			`fmt.Errorf("load: %q and %+v", err, other),`,
			`return fmt.Errorf("generic: %w", cause)`,
			`fmt.Errorf("load: %10v", err),`,
			`fmt.Errorf("%*d: %w", width, 3, err),`,
			`fmt.Errorf("100%%: %w", err),`,
			`fmt.Errorf("%w: %w", err, other),`,
			`fmt.Errorf("load: %w\n", err),`,
			`fmt.Errorf("load \t%v", err),`,
			"fmt.Errorf(`raw: %w`, err),",
		} {
		if !containsLine(fixed, line) {
			t.Fatalf("fixed source lacks %q:\n%s", line, fixed)
		}
	}
}

func TestUnwrappedErrorCauseReportsCausesBesideAWrap(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "unwrapped-error-cause", unwrappedErrorFormatInput)
	assertUnwrappedErrors(
		t,
		result,
		"unwrapped-error-cause",
		[]struct {
			text string
			verb rune
			fix bool
		}{{"err", 'v', true}},
	)
	fixed := applyUnwrappedErrorFixes(t, result)
	if !containsLine(fixed, `fmt.Errorf("%w: %w", ErrInvalid, err),`) {
		t.Fatalf("fixed source =\n%s", fixed)
	}
}

func assertUnwrappedErrors(
	t *testing.T,
	result analysis.PackageResult,
	ruleID string,
	want []struct {
		text string
		verb rune
		fix bool
	},
) {
	t.Helper()
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("%s diagnostics = %#v", ruleID, diagnostics)
	}
	for index, diagnostic := range diagnostics {
		reported := unwrappedErrorFormatInput[diagnostic.Range.Start:diagnostic.Range.End]
		message := "fmt.Errorf formats an error with %" +
			string(want[index].verb) +
			", so errors.Is and errors.As cannot find it"
		if diagnostic.RuleID != ruleID ||
			diagnostic.MessageKey != "unwrapped-error" ||
			reported != want[index].text ||
			diagnostic.Message != message ||
			(len(diagnostic.Fixes) == 1) != want[index].fix {
			t.Fatalf(
				"%s diagnostic[%d] = %#v covering %q",
				ruleID,
				index,
				diagnostic,
				reported,
			)
		}
		if want[index].fix &&
			(diagnostic.Fixes[0].Name != "use-wrap-verb" ||
				diagnostic.Fixes[0].Safety != rules.FixUnsafe) {
			t.Fatalf("%s diagnostic[%d] fix = %#v", ruleID, index, diagnostic.Fixes[0])
		}
	}
}

func applyUnwrappedErrorFixes(t *testing.T, result analysis.PackageResult) string {
	t.Helper()
	file, found := result.Sources.Lookup(result.Files[0].Path)
	if !found {
		t.Fatal("fixture source is missing")
	}
	selections := make([]fixengine.Selection, 0)
	for _, diagnostic := range result.Files[0].Diagnostics {
		if len(diagnostic.Fixes) == 1 {
			selections = append(
				selections,
				fixengine.Selection{
					Diagnostic: diagnostic,
					FixName: diagnostic.Fixes[0].Name,
				},
			)
		}
	}
	applied, err := fixengine.Coordinate(
		file,
		selections,
		fixengine.Options{
			AllowUnsafe: true,
			Format: glippyformat.Options{Width: 100, TabWidth: 8, FitBudget: 10_000},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(applied.Applied) != len(selections) || len(applied.Rejected) != 0 {
		t.Fatalf("use-wrap-verb result = %#v", applied)
	}
	return string(applied.Bytes)
}

func containsLine(text, line string) bool {
	for _, candidate := range splitLines(text) {
		if trimTabs(candidate) == line {
			return true
		}
	}
	return false
}

func splitLines(text string) []string {
	lines := make([]string, 0)
	start := 0
	for index := range len(text) {
		if text[index] == '\n' {
			lines = append(lines, text[start:index])
			start = index + 1
		}
	}
	return append(lines, text[start:])
}

func trimTabs(line string) string {
	for len(line) > 0 && line[0] == '\t' {
		line = line[1:]
	}
	return line
}

func TestUnwrappedErrorRulesRejectUnexpectedInput(t *testing.T) {
	t.Parallel()

	for _, rule := range
		[]rules.Rule{
			rules.NewUnwrappedErrorFormatRule(),
			rules.NewUnwrappedErrorCauseRule(),
		} {
		if _, err := rule.(rules.TypesRule).RunTypes(nil, &ast.CallExpr{}); err == nil {
			t.Fatalf("%s accepted a missing context", rule.Metadata().ID)
		}
	}
}
