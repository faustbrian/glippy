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
		return Result{State: ResultNilWithError, Guards: 1 << guard}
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
		{
			"guard keeps parameters",
			params(0b10, NonNil),
			guarded(1),
			Result{State: ResultNilWithError, Guards: 1 << 1, Params: 0b10},
		},
		{"same guard", guarded(1), guarded(1), guarded(1)},
		{
			"different guards unite",
			guarded(1),
			guarded(2),
			Result{State: ResultNilWithError, Guards: 1 << 1 | 1 << 2},
		},
		{
			"a bool in both polarities is may-nil",
			guarded(1),
			Result{State: ResultNilWithError, Guards: 1 << 1, Inverted: 1 << 1},
			Result{State: ResultMayNil},
		},
		{
			"too many guards are may-nil",
			Result{State: ResultNilWithError, Guards: 0b1111},
			guarded(5),
			Result{State: ResultMayNil},
		},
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
	for index, want := range map[int]uint64{-1: 1, 0: 2, 61: 1 << 62, 62: 1 << 63} {
		if bit, ok := paramBit(index); !ok || bit != want {
			t.Errorf("paramBit(%d) = %b %v, want %b", index, bit, ok, want)
		}
	}
	for _, index := range []int{-2, 63} {
		if _, ok := paramBit(index); ok {
			t.Errorf("parameter %d has no summary bit", index)
		}
	}
	if got := paramIndexes(0b1011); !slices.Equal(got, []int{-1, 0, 2}) {
		t.Errorf("paramIndexes = %v", got)
	}
}

func resultSample() []Result {
	return []Result{
		{},
		{State: ResultNonNil, reasons: reasonSet(0).with(ReturnsNilLiteral)},
		{State: ResultUnknown},
		{State: ResultFromParams, Params: 0b10, Floor: NonNil},
		{
			State: ResultFromParams,
			Params: 0b101,
			Floor: Unknown,
			reasons: reasonSet(0).with(ReturnsParameter),
		},
		{State: ResultNilWithError, Guards: 1 << 1},
		{
			State: ResultNilWithError,
			Guards: 1 << 2,
			reasons: reasonSet(0).with(ReturnsGuardedByError),
		},
		{State: ResultNilWithError, Guards: 1 << 1, Params: 0b100},
		{State: ResultMayNil},
	}
}

func TestJoinResultIsALattice(t *testing.T) {
	sample := resultSample()
	for _, a := range sample {
		if JoinResult(a, a) != a {
			t.Errorf("JoinResult(%+v, itself) = %+v", a, JoinResult(a, a))
		}
		for _, b := range sample {
			ab := JoinResult(a, b)
			if ab != JoinResult(b, a) {
				t.Errorf("JoinResult not commutative for %+v, %+v", a, b)
			}
			if JoinResult(a, ab) != ab || JoinResult(b, ab) != ab {
				t.Errorf(
					"JoinResult(%+v, %+v) = %+v is not an upper bound",
					a,
					b,
					ab,
				)
			}
			for _, c := range sample {
				if JoinResult(ab, c) != JoinResult(a, JoinResult(b, c)) {
					t.Errorf(
						"JoinResult not associative for %+v, %+v, %+v",
						a,
						b,
						c,
					)
				}
			}
		}
	}
}
