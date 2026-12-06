package rules

import (
	"go/types"
	"reflect"
	"testing"
)

func TestPromotedPathFallsBackToTheNameWithoutAStruct(t *testing.T) {
	t.Parallel()

	got := promotedPath(types.Typ[types.Int], []int{0, 0}, "Count")
	if !reflect.DeepEqual(got, []string{"Count"}) {
		t.Fatalf("promotedPath() = %v", got)
	}
}
