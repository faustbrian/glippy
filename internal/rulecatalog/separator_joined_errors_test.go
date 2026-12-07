package rulecatalog_test

import (
	"go/ast"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

const separatorJoinedErrorsInput = `package sample

import (
	"errors"
	"fmt"
)

var ErrInvalid = errors.New("invalid")

const joined = "%w | %w"

func cases(first, second, third error, format string) []error {
	return []error{
		fmt.Errorf("%w; %w", first, second),
		fmt.Errorf("%w\n%w", first, second),
		fmt.Errorf("%w, %w, %w", first, second, third),
		fmt.Errorf(joined, first, second),
		fmt.Errorf("%w: %w", ErrInvalid, first),
		fmt.Errorf("%w (%w)", first, second),
		fmt.Errorf("%w; %v", first, second),
		fmt.Errorf("%w; %w, %w", first, second, third),
		fmt.Errorf("load %w; %w", first, second),
		fmt.Errorf("%w; %w.", first, second),
		fmt.Errorf("%w%w", first, second),
		fmt.Errorf("%w", first),
		fmt.Errorf("%[1]w; %[2]w", first, second),
		fmt.Errorf("%w; 100%% %w", first, second),
		fmt.Errorf("%w or %w", first, second),
		fmt.Errorf(format, first, second),
		fmt.Errorf("%!", first),
		errors.Join(first, second),
	}
}
`

func TestSeparatorJoinedErrorsReportsSeparatorOnlyFormats(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "separator-joined-errors", separatorJoinedErrorsInput)
	assertRuleRanges(
		t,
		separatorJoinedErrorsInput,
		result,
		"separator-joined-errors",
		"separator-joined-errors",
		[]string{
			`fmt.Errorf("%w; %w", first, second)`,
			`fmt.Errorf("%w\n%w", first, second)`,
			`fmt.Errorf("%w, %w, %w", first, second, third)`,
			"fmt.Errorf(joined, first, second)",
		},
	)
	for _, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message !=
			"fmt.Errorf only joins errors with a separator; errors.Join says so directly" ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf("separator-joined-errors diagnostic = %#v", diagnostic)
		}
	}
}

func TestSeparatorJoinedErrorsRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewSeparatorJoinedErrorsRule().(rules.TypesRule)
	if _, err := rule.RunTypes(nil, &ast.CallExpr{}); err == nil {
		t.Fatal("separator-joined-errors accepted a missing context")
	}
}
