package rules

import (
	"go/ast"
	"go/types"
	"testing"
)

func TestSentinelErrorComparisonRequiresTheNonSentinelOption(t *testing.T) {
	t.Parallel()

	_, err := sentinelErrorComparisonRule{}.RunTypes(&TypesContext{info: &types.Info{}}, &ast.File{})
	if err == nil ||
		err.Error() != "sentinel-error-comparison requires the report-non-sentinel-comparisons option" {
		t.Fatalf("missing option error = %v", err)
	}
}
