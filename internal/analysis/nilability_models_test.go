package analysis

import (
	"testing"

	"github.com/faustbrian/glippy/internal/contracts"
	"github.com/faustbrian/glippy/internal/nilability"
	"github.com/faustbrian/glippy/internal/nilability/models"
)

func TestDeclaredNilabilityConversion(t *testing.T) {
	t.Parallel()

	if _, found := declaredNilability(models.Declared{}); found {
		t.Error("an empty declaration was converted")
	}
	condition := contracts.ConditionNil
	truth := contracts.ConditionTrue
	declared, found := declaredNilability(
		models.Declared{
			NoReturn: true,
			Results: map[int]models.Result{
				0: {State: &contracts.NilResult{State: contracts.ResultNonNil}},
				1: {State: &contracts.NilResult{State: contracts.ResultMayNil}},
				2: {
					State: &contracts.NilResult{
						State: contracts.ResultFromParams,
						Params: []int{0, 2},
					},
				},
				3: {State: &contracts.NilResult{State: contracts.ResultUnknown}},
				4: {
					NilError: []contracts.NilErrorRelation{
						{
							Value: 4,
							Error: 6,
							WhenErrorNil: contracts.NilStateNonNil,
						},
					},
				},
				5: {
					NilError: []contracts.NilErrorRelation{
						{
							Value: 5,
							Error: 6,
							WhenErrorNil: contracts.NilStateNil,
						},
					},
				},
			},
			Params: map[int]models.Param{
				-1: {RequiresNonNil: true},
				1: {ReturnsOnlyIf: &condition, TrueOnlyIf: &truth},
				2: {AssumesOnlyIf: &condition},
			},
		},
	)
	if !found || !declared.NoReturn {
		t.Fatalf("declared = %+v, %t", declared, found)
	}
	want := map[int]nilability.Result{
		0: {State: nilability.ResultNonNil},
		1: {State: nilability.ResultMayNil},
		2: {State: nilability.ResultFromParams, Params: 0b1010, Floor: nilability.NonNil},
		3: {State: nilability.ResultUnknown},
		4: {State: nilability.ResultNilWithError, Guard: 6},
		5: {State: nilability.ResultMayNil},
	}
	for index, result := range want {
		if declared.Results[index] != result {
			t.Errorf(
				"result %d = %+v, want %+v",
				index,
				declared.Results[index],
				result,
			)
		}
	}
	if !declared.Params[-1].Demands.Has(nilability.SinkDemandedParam) {
		t.Errorf("receiver demand = %+v", declared.Params[-1])
	}
	if _, found := declared.Params[1]; found {
		t.Error("a parameter with only conditions got a demand")
	}
	if len(declared.ReturnsOnlyIf) != 1 ||
		declared.ReturnsOnlyIf[0] !=
			(nilability.Condition{Param: 1, Holds: nilability.ConditionNil}) ||
		len(declared.TrueOnlyIf) != 1 ||
		declared.TrueOnlyIf[0].Holds != nilability.ConditionTrue ||
		len(declared.AssumesOnlyIf) != 1 ||
		declared.AssumesOnlyIf[0].Param != 2 {
		t.Errorf(
			"conditions = %+v %+v %+v",
			declared.ReturnsOnlyIf,
			declared.TrueOnlyIf,
			declared.AssumesOnlyIf,
		)
	}
}

func TestStandardImportPath(t *testing.T) {
	t.Parallel()

	for path, want := range
		map[string]bool{
			"errors": true,
			"net/url": true,
			"example.com/project": false,
			"command-line-arguments": false,
			"": false,
		} {
		if standardImportPath(path) != want {
			t.Errorf("standardImportPath(%q) = %t", path, !want)
		}
	}
}
