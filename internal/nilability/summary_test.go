package nilability

import (
	"slices"
	"testing"
)

func TestJoinResultOrder(t *testing.T) {
	params := func(set uint64, floor State) Result {
		return Result{State: ResultFromParams, Params: set, Floor: floor}
	}
	guarded := func(guard int) Result {
		return Result{State: ResultNilWithError, Guard: guard}
	}
	tests := []struct {
		name string
		left, right, want Result
	}{
		{"bottom", Result{}, Result{State: ResultNonNil}, Result{State: ResultNonNil}},
		{
			"non-nil and unknown",
			Result{State: ResultNonNil},
			Result{State: ResultUnknown},
			Result{State: ResultUnknown},
		},
		{
			"parameter sets unite",
			params(0b10, NonNil),
			params(0b101, NonNil),
			params(0b111, NonNil),
		},
		{
			"floor rises",
			params(0b10, NonNil),
			Result{State: ResultUnknown},
			params(0b10, Unknown),
		},
		{
			"non-nil keeps floor",
			params(0b10, NonNil),
			Result{State: ResultNonNil},
			params(0b10, NonNil),
		},
		{"guard beats parameters", params(0b10, NonNil), guarded(1), guarded(1)},
		{"same guard", guarded(1), guarded(1), guarded(1)},
		{"different guards", guarded(1), guarded(2), Result{State: ResultMayNil}},
		{
			"may-nil absorbs",
			guarded(1),
			Result{State: ResultMayNil},
			Result{State: ResultMayNil},
		},
	}
	for _, test := range tests {
		t.Run(
			test.name,
			func(t *testing.T) {
				for _, got := range
					[]Result{
						JoinResult(test.left, test.right),
						JoinResult(test.right, test.left),
					} {
					got.reasons = 0
					if got != test.want {
						t.Errorf("got %+v, want %+v", got, test.want)
					}
				}
			},
		)
	}
}

func TestReasonsArePickedByPriority(t *testing.T) {
	joined := JoinResult(
		Result{State: ResultMayNil, reasons: reasonSet(0).with(ReturnsCalleeResult)},
		Result{State: ResultMayNil, reasons: reasonSet(0).with(ReturnsNilLiteral)},
	)
	if got := joined.reasons.pick(resultReasonPriority); got != ReturnsNilLiteral {
		t.Errorf("picked %d, want ReturnsNilLiteral", got)
	}
	if got := reasonSet(0).pick(resultReasonPriority); got != ReasonNone {
		t.Errorf("empty set picked %d", got)
	}
}

func TestParamBits(t *testing.T) {
	if paramBit(-1) != 1 || paramBit(0) != 2 || paramBit(61) != 1 << 62 {
		t.Error("unexpected parameter bits")
	}
	if paramBit(62) != paramOverflow || paramBit(-2) != paramOverflow {
		t.Error("parameters past the fact's range must overflow")
	}
	if got := paramIndexes(0b1011); !slices.Equal(got, []int{-1, 0, 2}) {
		t.Errorf("paramIndexes = %v", got)
	}
}
