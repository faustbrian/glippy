package nilability

import (
	"go/constant"
	"go/token"
	"go/types"
	"testing"

	"golang.org/x/tools/go/ssa"
)

// testGuard returns a distinct SSA value to stand in for a guard.
func testGuard(n int64) ssa.Value {
	return ssa.NewConst(constant.MakeInt64(n), types.Typ[types.Int])
}

func TestJoinOrdersStates(t *testing.T) {
	ordered := []State{Bottom, NonNil, Unknown, MayNil}
	for _, left := range ordered {
		for _, right := range ordered {
			joined := Join(Value{State: left}, Value{State: right})
			if joined.State != max(left, right) {
				t.Errorf(
					"Join(%s, %s) = %s, want %s",
					left,
					right,
					joined.State,
					max(left, right),
				)
			}
		}
	}
}

func TestJoinNilWithError(t *testing.T) {
	first := testGuard(1)
	second := testGuard(2)
	guarded := Value{State: NilWithError, Guard: first, Origins: []Origin{{Kind: CalleeResult}}}
	tests := []struct {
		name string
		left, right Value
		state State
		guard ssa.Value
	}{
		{"bottom keeps guard", Value{}, guarded, NilWithError, first},
		{"non-nil keeps guard", Value{State: NonNil}, guarded, NilWithError, first},
		{"unknown keeps guard", guarded, Value{State: Unknown}, NilWithError, first},
		{"same guard", guarded, guarded, NilWithError, first},
		{
			"different guards are incomparable",
			guarded,
			Value{State: NilWithError, Guard: second},
			MayNil,
			nil,
		},
		{"may-nil absorbs", guarded, Value{State: MayNil}, MayNil, nil},
	}
	for _, test := range tests {
		t.Run(
			test.name,
			func(t *testing.T) {
				for _, joined := range
					[]Value{
						Join(test.left, test.right),
						Join(test.right, test.left),
					} {
					if joined.State != test.state ||
						joined.Guard != test.guard {
						t.Errorf(
							"got %s guard %v, want %s guard %v",
							joined.State,
							joined.Guard,
							test.state,
							test.guard,
						)
					}
				}
			},
		)
	}
}

func TestJoinTracksAssumed(t *testing.T) {
	parameter := Value{State: MayNil}.withOrigin(Origin{Kind: Parameter, Index: 0})
	if Join(parameter, Value{State: NonNil}).Assumed {
		t.Error("joining a proven value is not an assumption")
	}
	joined := Join(parameter, Value{State: Unknown})
	if !joined.Assumed || joined.State != MayNil {
		t.Errorf("got %+v, want an assumed may-nil", joined)
	}
	if bits, only := onlyParameterOrigins(joined); !only || bits != paramBit(0) {
		t.Errorf("parameter origins = %b %v", bits, only)
	}
}

func TestOriginsAreCappedAndOrdered(t *testing.T) {
	value := Value{State: MayNil}
	for index := 5; index >= 0; index-- {
		value = value.withOrigin(Origin{Kind: Parameter, Index: index})
	}
	value = value.withOrigin(Origin{Kind: LiteralNil, Pos: token.Pos(9)})
	value = value.withOrigin(Origin{Kind: LiteralNil, Pos: token.Pos(9)})
	if len(value.Origins) != maxOrigins {
		t.Fatalf("kept %d origins, want %d", len(value.Origins), maxOrigins)
	}
	if value.Origins[0].Kind != LiteralNil {
		t.Errorf("first origin is %v, want the literal nil", value.Origins[0])
	}
	for index, origin := range value.Origins[1:] {
		if origin.Kind != Parameter || origin.Index != index {
			t.Errorf("origin %d = %+v, want parameter %d", index + 1, origin, index)
		}
	}
	if _, only := onlyParameterOrigins(value); only {
		t.Error("a literal nil origin is not parameter-only")
	}
	parameters := Value{State: MayNil}
	for index := range 6 {
		parameters = parameters.withOrigin(Origin{Kind: Parameter, Index: index})
	}
	bits, only := onlyParameterOrigins(parameters)
	if !only || bits != 0b1111110 {
		t.Errorf(
			"parameter bits = %b %v, want every parameter past the origin cap",
			bits,
			only,
		)
	}
}

func TestOriginOrderIsDeterministic(t *testing.T) {
	callee := types.NewFunc(token.NoPos, types.NewPackage("example.com/p", "p"), "F", nil)
	origins := []Origin{
		{Kind: CalleeResult, Callee: callee, Index: 1},
		{Kind: CalleeResult, Callee: callee, Index: 0},
		{Kind: MapRead, Pos: token.Pos(3)},
	}
	forward := mergeOrigins(origins, nil)
	backward := mergeOrigins([]Origin{origins[2], origins[1]}, []Origin{origins[0]})
	if !(Value{Origins: forward}).Equal(Value{Origins: backward}) {
		t.Errorf("order depends on input: %v vs %v", forward, backward)
	}
	if forward[0].Kind != MapRead || forward[1].Index != 0 {
		t.Errorf("unexpected order %v", forward)
	}
}

func TestStateNames(t *testing.T) {
	if MayNil.String() != "may-nil" || State(9).String() != "invalid" {
		t.Error("unexpected state names")
	}
}
