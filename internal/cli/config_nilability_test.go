package cli

import (
	"testing"

	"github.com/faustbrian/glippy/internal/contracts"
)

func TestContractEffectDescriptionListsNilabilityFields(t *testing.T) {
	t.Parallel()

	whenNonNil := 2
	other := 4
	got := contractEffectDescription(
		contracts.Function{
			NilResults: []contracts.NilResult{
				{Result: 0, State: contracts.ResultMayNil},
				{Result: 1, State: contracts.ResultFromParams, Params: []int{0, 2}},
			},
			RequiresNonNil: []int{1},
			ReceiverRequiresNonNil: true,
			MayLeaveNil: []int{0, 2},
			WritesNothing: true,
			ReturnsOnlyIf: []contracts.ParamCondition{
				{Param: 1, State: contracts.ConditionNil},
			},
			TrueOnlyIf: []contracts.ParamCondition{
				{
					Param: 0,
					State: contracts.ConditionNonNil,
					WhenNonNil: &whenNonNil,
				},
			},
			NilErrorOnlyIf: []contracts.ParamCondition{
				{Param: 1, State: contracts.ConditionPointeeNonNil},
			},
			AssumesOnlyIf: []contracts.ParamCondition{
				{Param: 2, State: contracts.ConditionFalse},
				{Param: 3, State: contracts.ConditionEqual, Other: &other},
				{
					Param: 5,
					State: contracts.ConditionNil,
					Other: &other,
					When: "example.com/p.V",
				},
			},
		},
	)
	want := "nil-results=0:may-nil,1:from-params(0,2); requires-non-nil=1; " +
		"receiver-requires-non-nil; may-leave-nil=0,2; writes-nothing; returns-only-if=1:nil; true-only-if=0:non-nil(when-non-nil=2); " +
		"nil-error-only-if=1:pointee-non-nil; assumes-only-if=2:false,3:equal(other=4),5:nil(other=4)(when=example.com/p.V)"
	if got != want {
		t.Fatalf("contractEffectDescription() =\n%s\nwant\n%s", got, want)
	}
	beside := contractEffectDescription(
		contracts.Function{
			NonNilBeside: []contracts.SentinelRelation{
				{Result: 0, Error: 3, Sentinel: "example.com/p.ErrRejected"},
			},
		},
	)
	if beside != "non-nil-beside=0/3:example.com/p.ErrRejected" {
		t.Errorf("contractEffectDescription(non-nil-beside) = %q", beside)
	}
	if got := contractEffectDescription(contracts.Function{Returns: true}); got != "returns" {
		t.Errorf("contractEffectDescription(returns) = %q, want returns", got)
	}
}
