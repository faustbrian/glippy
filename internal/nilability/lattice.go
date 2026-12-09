package nilability

import (
	"cmp"
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// State is a value's place in the may-be-nil lattice. The order is Bottom <
// NonNil < Unknown < NilWithError < MayNil, except that NilWithError values
// with different guards are incomparable.
type State uint8

const (
	// Bottom means no value reaches here yet. It is used only while solving
	// and for unreachable code.
	Bottom State = iota
	// NonNil means the value is never nil on any normal path.
	NonNil
	// Unknown means nothing is known; the value is assumed not nil and never
	// causes a report.
	Unknown
	// NilWithError means the value is nil only on paths where its guard
	// failed: an error that is non-nil or an ok bool that is false.
	NilWithError
	// MayNil means the value can be nil on some path.
	MayNil
)

var stateNames = [...]string{"bottom", "non-nil", "unknown", "nil-with-error", "may-nil"}

func (s State) String() string {
	if int(s) < len(stateNames) {
		return stateNames[s]
	}
	return "invalid"
}

// OriginKind names the evidence that made a value NilWithError or MayNil.
// The declaration order is the order in which origins are kept when a value
// has more than maxOrigins of them.
type OriginKind uint8

const (
	// LiteralNil is the nil constant.
	LiteralNil OriginKind = iota + 1
	// MapRead is a map read without comma-ok.
	MapRead
	// MapMiss is the value of a comma-ok map read whose ok was false.
	MapMiss
	// FailedAssertion is the value of a comma-ok type assertion that failed.
	FailedAssertion
	// ErrorDiscarded is a result whose guarding error or ok was discarded.
	ErrorDiscarded
	// ErrorUnchecked is a result that reaches a sink without a check of its
	// guard.
	ErrorUnchecked
	// GuardFailed is a result on a path where its guard was checked and
	// failed.
	GuardFailed
	// CheckedNil is a value on the branch where it compared equal to nil.
	CheckedNil
	// CalleeResult is a result of a called function whose summary may be nil.
	CalleeResult
	// Parameter is a parameter or receiver of the analyzed function.
	Parameter
	// Field is a struct field read. Phase 2.
	Field
	// Global is a package variable read. Phase 2.
	Global
)

// Origin is one piece of evidence for a value's nilability.
type Origin struct {
	Kind OriginKind
	// Callee is the called function for CalleeResult, and nil otherwise.
	Callee *types.Func
	// Index is the result index for CalleeResult and the parameter index for
	// Parameter, with -1 for the receiver.
	Index int
	// Reason is the callee's reason code for CalleeResult.
	Reason Reason
	// Pos is set only for origins in the current function.
	Pos token.Pos
}

// maxOrigins bounds the origins a value keeps, so joins and explanations stay
// small. A design value; see the design note's open questions.
const maxOrigins = 4

// Value is the nilability of one SSA value at one point.
type Value struct {
	State State
	// Guard is the guarding error or ok value for NilWithError.
	Guard ssa.Value
	// Origins are at most four origins, in a deterministic order.
	Origins []Origin
	// Assumed reports that an Unknown value was joined into this one, so a
	// result derived from parameters has an Unknown floor.
	Assumed bool
	// params holds the summary bit of every parameter origin, uncapped, so a
	// result derived from more than maxOrigins parameters keeps them all.
	params uint64
}

// Join returns the least upper bound of two values at a control-flow merge of
// the same SSA value. Joining NilWithError values with different guards gives
// MayNil; a Phi that merges different guards is resolved by joinPhi instead.
func Join(left, right Value) Value {
	if left.State == Bottom {
		return right
	}
	if right.State == Bottom {
		return left
	}
	assumed := left.Assumed || right.Assumed || left.State == Unknown || right.State == Unknown
	switch {
	case left.State == MayNil || right.State == MayNil:
		return Value{
			State: MayNil,
			Origins: mergeOrigins(left.Origins, right.Origins),
			Assumed: assumed,
			params: left.params | right.params,
		}
	case left.State == NilWithError && right.State == NilWithError:
		state := NilWithError
		if left.Guard != right.Guard {
			state = MayNil
		}
		joined := Value{
			State: state,
			Origins: mergeOrigins(left.Origins, right.Origins),
			Assumed: assumed,
			params: left.params | right.params,
		}
		if state == NilWithError {
			joined.Guard = left.Guard
		}
		return joined
	case left.State == NilWithError:
		left.Assumed = assumed
		return left
	case right.State == NilWithError:
		right.Assumed = assumed
		return right
	}
	return Value{State: max(left.State, right.State), Assumed: assumed}
}

// Equal reports whether two values are identical, origins included.
func (v Value) Equal(other Value) bool {
	return v.State == other.State &&
		v.Guard == other.Guard &&
		v.Assumed == other.Assumed &&
		v.params == other.params &&
		slices.Equal(v.Origins, other.Origins)
}

// Nilable reports whether the value can be nil where it is used: MayNil, or
// NilWithError without a dominating check of its guard.
func (v Value) Nilable() bool {
	return v.State == MayNil || v.State == NilWithError
}

// withOrigin returns v with one more origin.
func (v Value) withOrigin(origin Origin) Value {
	v.Origins = mergeOrigins(v.Origins, []Origin{origin})
	if origin.Kind == Parameter {
		v.params |= paramBit(origin.Index)
	}
	return v
}

// mergeOrigins returns the union of two origin lists, sorted and cut to
// maxOrigins. It never aliases its inputs.
func mergeOrigins(left, right []Origin) []Origin {
	if len(left) == 0 && len(right) == 0 {
		return nil
	}
	merged := make([]Origin, 0, len(left) + len(right))
	merged = append(merged, left...)
	merged = append(merged, right...)
	slices.SortFunc(merged, compareOrigins)
	merged = slices.Compact(merged)
	if len(merged) > maxOrigins {
		merged = merged[:maxOrigins]
	}
	return slices.Clip(merged)
}

func compareOrigins(left, right Origin) int {
	return cmp.Or(
		cmp.Compare(left.Kind, right.Kind),
		cmp.Compare(funcKey(left.Callee), funcKey(right.Callee)),
		cmp.Compare(left.Index, right.Index),
		cmp.Compare(left.Pos, right.Pos),
		cmp.Compare(left.Reason, right.Reason),
	)
}

func funcKey(function *types.Func) string {
	if function == nil {
		return ""
	}
	return function.FullName()
}

// onlyParameterOrigins reports whether every origin of a nilable value is a
// parameter of the analyzed function, and returns their summary bits.
func onlyParameterOrigins(value Value) (uint64, bool) {
	if value.params == 0 {
		return 0, false
	}
	for _, origin := range value.Origins {
		if origin.Kind != Parameter {
			return 0, false
		}
	}
	return value.params, true
}
