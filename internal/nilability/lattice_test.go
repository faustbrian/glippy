package nilability

import (
	"slices"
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
	guarded := Value{
		State: NilWithError,
		Guards: guardOf(first),
		Origins: []Origin{{Kind: CalleeResult}},
	}
	tests := []struct {
		name string
		left, right Value
		state State
		guards guardSet
	}{
		{"bottom keeps guard", Value{}, guarded, NilWithError, guardOf(first)},
		{
			"non-nil keeps guard",
			Value{State: NonNil},
			guarded,
			NilWithError,
			guardOf(first),
		},
		{
			"unknown keeps guard",
			guarded,
			Value{State: Unknown},
			NilWithError,
			guardOf(first),
		},
		{"same guard", guarded, guarded, NilWithError, guardOf(first)},
		{
			"different guards unite",
			guarded,
			Value{State: NilWithError, Guards: guardOf(second)},
			NilWithError,
			guardSet{{value: first}, {value: second}},
		},
		{
			"a bool in both polarities is may-nil",
			guarded,
			Value{
				State: NilWithError,
				Guards: guardSet{{value: first, inverted: true}},
			},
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
					want, _ := slices.Clone(test.guards).normalize()
					if joined.State != test.state ||
						!joined.Guards.equal(want) {
						t.Errorf(
							"got %s guard %v, want %s guard %v",
							joined.State,
							joined.Guards,
							test.state,
							want,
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
	if bits, overflow, only := onlyParameterOrigins(joined); !only || overflow || bits != 0b10 {
		t.Errorf("parameter origins = %b %v %v", bits, overflow, only)
	}
	right := Join(
		Value{State: Unknown},
		Value{State: MayNil}.withOrigin(Origin{Kind: Parameter, Index: 1}),
	)
	if bits, _, only := onlyParameterOrigins(right); !only || bits != 0b100 {
		t.Errorf("right parameter origins = %b %v", bits, only)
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
	if _, _, only := onlyParameterOrigins(value); only {
		t.Error("a literal nil origin is not parameter-only")
	}
	parameters := Value{State: MayNil}
	for index := range 6 {
		parameters = parameters.withOrigin(Origin{Kind: Parameter, Index: index})
	}
	bits, overflow, only := onlyParameterOrigins(parameters)
	if !only || overflow || bits != 0b1111110 {
		t.Errorf(
			"parameter bits = %b %v, want every parameter past the origin cap",
			bits,
			only,
		)
	}
	// A field origin sorts after parameters and falls off the capped list,
	// but the value is still not parameter-only.
	withField := parameters.withOrigin(Origin{Kind: Field})
	if _, _, only := onlyParameterOrigins(withField); only {
		t.Error("a field origin past the cap was treated as parameter-only")
	}
	beyond := Value{State: MayNil}.withOrigin(Origin{Kind: Parameter, Index: 63})
	if _, overflow, only := onlyParameterOrigins(beyond); !only || !overflow {
		t.Error("parameter 63 has no summary bit and must overflow")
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

// latticeSample is a small domain of values covering every state, two guards
// and parameter, literal and field origins.
func latticeSample() []Value {
	first, second := testGuard(1), testGuard(2)
	parameter := Value{State: MayNil}.withOrigin(Origin{Kind: Parameter, Index: 0})
	return []Value{
		{},
		{State: NonNil},
		{State: Unknown},
		Value{
			State: NilWithError,
			Guards: guardOf(first),
		}.withOrigin(Origin{Kind: CalleeResult, Index: 0}),
		Value{
			State: NilWithError,
			Guards: guardOf(second),
		}.withOrigin(Origin{Kind: MapMiss}),
		parameter,
		parameter.withOrigin(Origin{Kind: Parameter, Index: 1}),
		Value{State: MayNil}.withOrigin(Origin{Kind: LiteralNil, Pos: 7}),
		Value{State: MayNil}.withOrigin(Origin{Kind: Field}),
	}
}

func TestJoinIsALattice(t *testing.T) {
	sample := latticeSample()
	for _, a := range sample {
		if !Join(a, a).Equal(a) {
			t.Errorf("Join(%+v, itself) = %+v", a, Join(a, a))
		}
		for _, b := range sample {
			ab := Join(a, b)
			if !ab.Equal(Join(b, a)) {
				t.Errorf("Join not commutative for %+v, %+v", a, b)
			}
			if !Join(a, ab).Equal(ab) || !Join(b, ab).Equal(ab) {
				t.Errorf("Join(%+v, %+v) = %+v is not an upper bound", a, b, ab)
			}
			for _, c := range sample {
				if !Join(ab, c).Equal(Join(a, Join(b, c))) {
					t.Errorf("Join not associative for %+v, %+v, %+v", a, b, c)
				}
			}
		}
	}
}

func TestJoinOfNilWithErrorGuards(t *testing.T) {
	sample := latticeSample()
	both := Join(sample[3], sample[4])
	if both.State != NilWithError || len(both.Guards) != 2 {
		t.Errorf("different guards joined to %+v", both)
	}
	if len(both.Origins) != 2 || both.kinds != 1 << CalleeResult | 1 << MapMiss {
		t.Errorf("origins of both guards were not kept: %+v", both)
	}
}

func TestOnlyDiscardedGuard(t *testing.T) {
	discarded := func(kinds ...OriginKind) Value {
		value := Value{State: MayNil}.withOrigin(Origin{Kind: ErrorDiscarded})
		for _, kind := range kinds {
			value = value.withOrigin(Origin{Kind: kind})
		}
		return value
	}
	for name, test := range
		map[string]struct {
			value Value
			want bool
		}{
			"discarded result": {discarded(CalleeResult), true},
			"discarded out-parameter": {discarded(OutParameter), true},
			"joined with a nil literal": {discarded(CalleeResult, LiteralNil), false},
			"discarded map ok": {discarded(MapMiss), false},
			"discarded assertion ok": {discarded(FailedAssertion), false},
			"joined with a parameter": {discarded(Parameter), false},
			"without a discard": {
				Value{State: MayNil}.withOrigin(Origin{Kind: CalleeResult}),
				false,
			},
			"nil-with-error": {
				Value{State: NilWithError}.withOrigin(Origin{Kind: ErrorDiscarded}),
				false,
			},
		} {
		if got := test.value.OnlyDiscardedGuard(); got != test.want {
			t.Errorf("%s: OnlyDiscardedGuard() = %v, want %v", name, got, test.want)
		}
	}
}

func TestOnlyMapRead(t *testing.T) {
	capped := Value{State: MayNil}
	for index := range maxOrigins {
		capped = capped.withOrigin(
			Origin{Kind: CalleeResult, Index: index, Reason: ReturnsMapRead},
		)
	}
	read := Value{State: MayNil}.withOrigin(Origin{Kind: MapRead})
	returned := Value{
		State: MayNil,
	}.withOrigin(Origin{Kind: CalleeResult, Reason: ReturnsMapRead})
	for name, test := range
		map[string]struct {
			value Value
			want bool
		}{
			"plain map read": {read, true},
			"callee returning a map read": {returned, true},
			"both": {Join(read, returned), true},
			"callee returning a nil literal": {
				Value{
					State: MayNil,
				}.withOrigin(Origin{Kind: CalleeResult, Reason: ReturnsNilLiteral}),
				false,
			},
			"comma-ok miss": {
				Value{State: MayNil}.withOrigin(Origin{Kind: MapMiss}),
				false,
			},
			"cut origin list": {capped, false},
			"no origin": {Value{State: MayNil}, false},
			"joined with a nil literal": {
				read.withOrigin(Origin{Kind: LiteralNil}),
				false,
			},
			"nil-with-error": {
				Value{State: NilWithError}.withOrigin(Origin{Kind: MapRead}),
				false,
			},
		} {
		if got := test.value.OnlyMapRead(); got != test.want {
			t.Errorf("%s: OnlyMapRead() = %v, want %v", name, got, test.want)
		}
	}
}

func TestDiscardedGuard(t *testing.T) {
	discarded := Value{State: MayNil}.withOrigin(Origin{Kind: ErrorDiscarded})
	if !discarded.withOrigin(Origin{Kind: CalleeResult}).DiscardedGuard() ||
		!discarded.withOrigin(Origin{Kind: MapMiss}).DiscardedGuard() {
		t.Error("a discarded guard is not reported")
	}
	if discarded.withOrigin(Origin{Kind: LiteralNil}).DiscardedGuard() ||
		discarded.withOrigin(Origin{Kind: Parameter}).DiscardedGuard() {
		t.Error("a discard joined with another nil source asks for an invariant")
	}
	if (Value{State: MayNil}.withOrigin(Origin{Kind: LiteralNil})).DiscardedGuard() ||
		(Value{State: NonNil}).DiscardedGuard() {
		t.Error("a value without a discarded guard is reported as one")
	}
}

func TestDiscardedGuardPairsOriginsByPosition(t *testing.T) {
	discarded := Value{State: MayNil}.
		withOrigin(Origin{Kind: CalleeResult, Pos: 10}).
		withOrigin(Origin{Kind: ErrorDiscarded, Pos: 10})
	if !discarded.DiscardedGuard() || !discarded.OnlyDiscardedGuard() {
		t.Error("a discarded call result is not paired with its discard")
	}
	joined := discarded.withOrigin(Origin{Kind: CalleeResult, Pos: 20})
	if joined.DiscardedGuard() || joined.OnlyDiscardedGuard() {
		t.Error("another call's nil result joined with a discard asks for an invariant")
	}
	full := discarded
	for index := range maxOrigins {
		full = full.withOrigin(Origin{Kind: ErrorDiscarded, Pos: token.Pos(30 + index)})
	}
	if full.DiscardedGuard() {
		t.Error("a cut origin list does not fail closed")
	}
}

func TestOnlyDiscardedGuardThroughADiscardingCallee(t *testing.T) {
	helper := Value{
		State: MayNil,
	}.withOrigin(Origin{Kind: CalleeResult, Pos: 10, Reason: ReturnsDiscardedResult})
	if !helper.OnlyDiscardedGuard() {
		t.Error("a helper returning a discarded result is not skipped")
	}
	if helper.DiscardedGuard() {
		t.Error("a helper's result asks its caller for the invariant")
	}
	other := helper.withOrigin(Origin{Kind: CalleeResult, Pos: 20, Reason: ReturnsNilLiteral})
	if other.OnlyDiscardedGuard() {
		t.Error("a helper joined with another callee's nil is skipped")
	}
}

func TestOnlyDiscardedGuardFailsClosedOnACutList(t *testing.T) {
	helpers := Value{State: MayNil}
	for index := range maxOrigins {
		helpers = helpers.withOrigin(
			Origin{
				Kind: CalleeResult,
				Pos: token.Pos(10 + index),
				Reason: ReturnsDiscardedResult,
			},
		)
	}
	if helpers.OnlyDiscardedGuard() {
		t.Error("a cut list of helper results is skipped")
	}
}
