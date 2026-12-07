package rulecatalog_test

import (
	"go/ast"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

const failurePrefixInWrapInput = `package sample

import (
	"errors"
	"fmt"
)

const prefixed = "failed to load: %w"

func cases(err error, path string, format string) []error {
	return []error{
		fmt.Errorf("failed to open %s: %w", path, err),
		fmt.Errorf("Unable to read: %w", err),
		fmt.Errorf("couldn't parse: %w", err),
		fmt.Errorf("could not dial: %w", err),
		fmt.Errorf("FAILED TO sync: %w", err),
		fmt.Errorf(prefixed, err),
		fmt.Errorf("open %s: %w", path, err),
		fmt.Errorf("load: failed to open: %w", err),
		fmt.Errorf("failed to open: %v", err),
		fmt.Errorf("failedto: %w", err),
		fmt.Errorf("failed tonight: %w", err),
		fmt.Errorf(format, err),
		fmt.Errorf("failed to %!", err),
		errors.New("failed to open"),
	}
}
`

func TestFailurePrefixInWrapReportsFailurePhrases(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "failure-prefix-in-wrap", failurePrefixInWrapInput)
	assertRuleRanges(
		t,
		failurePrefixInWrapInput,
		result,
		"failure-prefix-in-wrap",
		"failure-prefix-in-wrap",
		[]string{
			`"failed to open %s: %w"`,
			`"Unable to read: %w"`,
			`"couldn't parse: %w"`,
			`"could not dial: %w"`,
			`"FAILED TO sync: %w"`,
			"prefixed",
		},
	)
	want := []string{
		"failed to",
		"unable to",
		"couldn't",
		"could not",
		"failed to",
		"failed to",
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message !=
			"wrap text starts with \"" +
				want[index] +
				"\", which repeats at every level of the error chain" ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf("failure-prefix-in-wrap diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestFailurePrefixInWrapRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewFailurePrefixInWrapRule().(rules.TypesRule)
	if _, err := rule.RunTypes(nil, &ast.CallExpr{}); err == nil {
		t.Fatal("failure-prefix-in-wrap accepted a missing context")
	}
}
