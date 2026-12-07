package rulecatalog_test

import (
	"go/ast"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

const wrapVerbPositionInput = `package sample

import (
	"errors"
	"fmt"
)

var ErrInvalid = errors.New("invalid")

const middle = "read %w from %s"

func cases(err error, path string, format string) []error {
	return []error{
		fmt.Errorf("open %w at %s", err, path),
		fmt.Errorf("load: %w.", err),
		fmt.Errorf(middle, err, path),
		fmt.Errorf("%w: %s", ErrInvalid, path),
		fmt.Errorf("load %s: %w", path, err),
		fmt.Errorf("%w", err),
		fmt.Errorf("load: %v", err),
		fmt.Errorf("%w: %w", ErrInvalid, err),
		fmt.Errorf("a %w b %w c", ErrInvalid, err),
		fmt.Errorf("load %+w here", err),
		fmt.Errorf("load %[1]w here", err),
		fmt.Errorf(format, err),
		fmt.Errorf("%!", err),
		errors.New("open %w at"),
	}
}
`

func TestWrapVerbPositionReportsWrapInTheMiddle(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "wrap-verb-position", wrapVerbPositionInput)
	assertRuleRanges(
		t,
		wrapVerbPositionInput,
		result,
		"wrap-verb-position",
		"wrap-verb-position",
		[]string{`"open %w at %s"`, `"load: %w."`, "middle"},
	)
	for _, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message !=
			"%w sits in the middle of the format, so the wrapped error's text is not where readers look for it" ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf("wrap-verb-position diagnostic = %#v", diagnostic)
		}
	}
}

func TestWrapVerbPositionRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewWrapVerbPositionRule().(rules.TypesRule)
	if _, err := rule.RunTypes(nil, &ast.CallExpr{}); err == nil {
		t.Fatal("wrap-verb-position accepted a missing context")
	}
}
