package rules

import (
	"go/types"
	"reflect"
	"testing"
)

func TestLostUpdateFieldPathFallsBackToTheNameWithoutAStruct(t *testing.T) {
	t.Parallel()

	got := lostUpdateFieldPath(types.Typ[types.Int], []int{0, 0}, "Count")
	if !reflect.DeepEqual(got, []string{"Count"}) {
		t.Fatalf("lostUpdateFieldPath() = %v", got)
	}
}
