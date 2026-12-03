package floatamount_test

import (
	"testing"

	"github.com/faustbrian/glippy/internal/policy/upstream/analyzers/floatamount"
	"golang.org/x/tools/go/analysis/analysistest"
)

func TestAnalyzer(t *testing.T) {
	t.Parallel()

	analysistest.Run(
		t,
		analysistest.TestData(),
		floatamount.Analyzer,
		"billing",
		"plain",
		"consumer",
	)
}

func TestRuleMetadata(t *testing.T) {
	t.Parallel()

	if err := floatamount.Rule.Validate(); err != nil {
		t.Fatalf("Rule.Validate() error = %v", err)
	}
	if floatamount.Rule.ID != "money/no-float-amount" {
		t.Fatalf("Rule.ID = %q", floatamount.Rule.ID)
	}
	if floatamount.Analyzer.Name != "floatamount" || len(floatamount.Analyzer.Requires) != 0 {
		t.Fatalf("Analyzer = %#v", floatamount.Analyzer)
	}
}
