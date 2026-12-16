package nilability

import (
	"cmp"
	"go/token"
	"go/types"
	"slices"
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
	// CalleeCondition is a value a callee's condition refined to nil: the
	// call returned, returned true or false, or returned a nil error, which
	// the callee does only when this argument is nil. Index names which
	// (DEVELOP-7335).
	CalleeCondition
	// CalleeResult is a result of a called function whose summary may be nil.
	CalleeResult
	// Parameter is a parameter or receiver of the analyzed function.
	Parameter
	// Field is a read of a struct field nothing set since the struct was
	// allocated in this function, which holds its nil zero value.
	Field
	// Global is a package variable read. Phase 2.
	Global
	// Unassigned is the zero value of an address-taken local that nothing
	// stored to.
	Unassigned
	// OutParameter is what a call left in a local it fills as an
	// out-parameter, which is set only when the call succeeds.
	OutParameter
	// ResultField is a field of a callee's result that the callee may
	// leave nil.
	ResultField
	// ResultElement is an element of a callee's result collection that
	// the callee may have stored nil into.
	ResultElement
	// ClosedChannel is the value of a comma-ok receive, the zero value
	// when ok is false because the channel is closed.
	ClosedChannel
	// ArgumentField is a field of an argument's object that a callee may
	// leave nil, as `x.f = nil` in the callee does.
	ArgumentField
	// DeclaredField is a read of a struct field a project contract declares
	// nilable (DEVELOP-7093).
	DeclaredField
	// LeftNil is what a call left in a local or struct field whose address
	// it takes and whose pointee a library model or contract says it may
	// leave nil even when it succeeds, as json.Unmarshal does for a JSON
	// null. Index is leftNilField for a field. Unlike OutParameter no guard
	// covers it, so a discarded error does not explain it.
	LeftNil
	maxOriginKind
)

// leftNilField is a LeftNil origin's Index for a struct field target.
const leftNilField = 1

// The conditions a CalleeCondition origin's Index names.
const (
	whenReturns = iota
	whenTrue
	whenFalse
	whenNilError
	whenAssumed
)

// Value.kinds is a 32-bit set of origin kinds.
var _ [32 - maxOriginKind]struct{}

// Origin is one piece of evidence for a value's nilability.
type Origin struct {
	Kind OriginKind
	// Callee is the called function for CalleeResult, ResultField,
	// ResultElement, ArgumentField, OutParameter, LeftNil and CalleeCondition,
	// and nil
	// otherwise or for an anonymous function.
	Callee *types.Func
	// Index is the result index for CalleeResult, the parameter index for
	// Parameter, with -1 for the receiver, the condition for
	// CalleeCondition, and leftNilField for a LeftNil field target.
	Index int
	// Reason is the callee's reason code for CalleeResult.
	Reason Reason
	// Pos is set only for origins in the current function. The nil
	// constant has no position in SSA, so a literal nil origin has none; the
	// sink's step locates the use.
	Pos token.Pos
	// Elsewhere marks an origin another function stored, as into a package
	// variable's elements: its Pos only pairs it with its discarded guard
	// and may lie in another file, so explanations do not point at it.
	Elsewhere bool
}

// maxOrigins bounds the origins a value keeps, so joins and explanations stay
// small. A design value; see the design note's open questions.
const maxOrigins = 4

// Value is the nilability of one SSA value at one point. Origins, kinds,
// params and overflow are set only through withOrigin and Join, so they
// stay consistent, and a value that cannot be nil carries none of them.
type Value struct {
	State State
	// Guards are the guards of a NilWithError value: it is nil only where
	// one of them failed.
	Guards guardSet
	// Origins are at most four origins, in a deterministic order.
	Origins []Origin
	// Assumed reports that an Unknown value was joined into this one, so a
	// result derived from parameters has an Unknown floor.
	Assumed bool
	// kinds holds every origin kind joined into the value, uncapped, so the
	// origin cap cannot hide a non-parameter origin.
	kinds uint32
	// params holds the summary bit of every parameter origin, uncapped, so a
	// result derived from more than maxOrigins parameters keeps them all.
	params uint64
	// overflow reports a parameter origin past the last summary bit.
	overflow bool
	// deepParams holds the summary bit of every parameter whose element
	// the value may be, unchecked: what the caller's collection holds. It
	// rides on any state, Unknown included: a sink reads it as an element
	// demand on those parameters, and a returned collection's element entry
	// as the parameters whose elements it may be.
	deepParams uint64
}

// Join returns the least upper bound of two values at a control-flow merge of
// the same SSA value. Joining NilWithError values unites their guards: the
// value is nil where either is, so where one of the guards failed. Past
// maxGuards, or with a bool in both polarities, it is MayNil. A Phi joins
// its operands through its own guard, which the flow analysis resolves.
func Join(left, right Value) Value {
	if left.State == Bottom {
		return right
	}
	if right.State == Bottom {
		return left
	}
	if !left.Nilable() && !right.Nilable() {
		// Unknown already says the value was assumed.
		return Value{
			State: max(left.State, right.State),
			deepParams: left.deepParams | right.deepParams,
		}
	}
	joined := Value{
		State: max(left.State, right.State),
		Origins: mergeOrigins(left.Origins, right.Origins),
		Assumed: left.Assumed ||
			right.Assumed ||
			left.State == Unknown ||
			right.State == Unknown,
		kinds: left.kinds | right.kinds,
		params: left.params | right.params,
		overflow: left.overflow || right.overflow,
		deepParams: left.deepParams | right.deepParams,
	}
	switch {
	case joined.State == MayNil:
	case left.State == NilWithError && right.State == NilWithError:
		guards, fits := left.Guards.union(right.Guards)
		if !fits {
			joined.State = MayNil
		} else {
			joined.Guards = guards
		}
	case left.State == NilWithError:
		joined.Guards = left.Guards
	default:
		joined.Guards = right.Guards
	}
	return joined
}

// Equal reports whether two values are identical, origins included.
func (v Value) Equal(other Value) bool {
	return v.State == other.State &&
		v.Guards.equal(other.Guards) &&
		v.Assumed == other.Assumed &&
		v.kinds == other.kinds &&
		v.params == other.params &&
		v.deepParams == other.deepParams &&
		v.overflow == other.overflow &&
		slices.Equal(v.Origins, other.Origins)
}

// Nilable reports whether the value can be nil where it is used: MayNil, or
// NilWithError without a dominating check of its guard.
func (v Value) Nilable() bool {
	return v.State == MayNil || v.State == NilWithError
}

// OnlyMapRead reports whether the value may be nil only because it is a
// plain map read without comma-ok, or a callee result that returns one.
func (v Value) OnlyMapRead() bool {
	mapRead := uint32(1) << MapRead
	callee := uint32(1) << CalleeResult |
		1 << ResultField |
		1 << ArgumentField |
		1 << ResultElement
	if v.State != MayNil || v.kinds &^ (mapRead | callee) != 0 || v.kinds == 0 {
		return false
	}
	if v.kinds & callee == 0 {
		return true
	}
	if len(v.Origins) >= maxOrigins {
		// The origin list is cut, so a callee result may be missing.
		return false
	}
	for _, origin := range v.Origins {
		if (origin.Kind == CalleeResult ||
			origin.Kind == ResultField ||
			origin.Kind == ArgumentField ||
			origin.Kind == ResultElement) &&
			origin.Reason != ReturnsMapRead {
			return false
		}
	}
	return true
}

// DiscardedGuard reports whether the value may be nil only because the
// error or ok result guarding it was discarded: each call result,
// out-parameter, comma-ok map read or type assertion it may be is one whose
// own guard was discarded at the same position, and it has no other nil
// source.
func (v Value) DiscardedGuard() bool {
	return v.onlyDiscarded(
		1 << CalleeResult |
			1 << ResultField |
			1 << ArgumentField |
			1 << ResultElement |
			1 << OutParameter |
			1 << MapMiss |
			1 << FailedAssertion,
	)
}

// OnlyDiscardedGuard reports whether the value may be nil only because the
// error or ok result guarding a call's result, or an out-parameter it
// fills, was discarded at that call.
// A call result whose callee only returns such a discarded result, as a
// test helper's `m, _ := New(); return m` does, counts too.
func (v Value) OnlyDiscardedGuard() bool {
	if v.State != MayNil {
		return false
	}
	if v.onlyDiscarded(
		1 << CalleeResult |
			1 << ResultField |
			1 << ArgumentField |
			1 << ResultElement |
			1 << OutParameter,
	) {
		return true
	}
	if v.kinds &^
		(1 << CalleeResult | 1 << ResultField | 1 << ArgumentField | 1 << ResultElement) !=
		0 ||
		v.kinds == 0 ||
		len(v.Origins) >= maxOrigins {
		return false
	}
	for _, origin := range v.Origins {
		if origin.Reason != ReturnsDiscardedResult {
			return false
		}
	}
	return true
}

// onlyDiscarded reports whether every origin of the value is a discarded
// guard or a source of one of the given kinds paired with a discarded guard
// at its position. A cut origin list fails closed.
func (v Value) onlyDiscarded(sources uint32) bool {
	discarded := uint32(1) << ErrorDiscarded
	if !v.Nilable() || v.kinds & discarded == 0 || v.kinds &^ (sources | discarded) != 0 {
		return false
	}
	if len(v.Origins) >= maxOrigins {
		return false
	}
	paired := make(map[token.Pos]bool, len(v.Origins))
	for _, origin := range v.Origins {
		if origin.Kind == ErrorDiscarded {
			paired[origin.Pos] = true
		}
	}
	for _, origin := range v.Origins {
		if origin.Kind != ErrorDiscarded && !paired[origin.Pos] {
			return false
		}
	}
	return true
}

// withOrigin returns v with one more origin.
func (v Value) withOrigin(origin Origin) Value {
	v.Origins = mergeOrigins(v.Origins, []Origin{origin})
	v.kinds |= 1 << origin.Kind
	if origin.Kind == Parameter {
		bit, ok := paramBit(origin.Index)
		v.params |= bit
		v.overflow = v.overflow || !ok
	}
	return v
}

// mergeOrigins returns the union of two origin lists, sorted and cut to
// maxOrigins. Origin lists are never changed in place, so an operand that
// already is the union is returned as it is, which saves the allocation
// solving would otherwise make on every join.
func mergeOrigins(left, right []Origin) []Origin {
	switch {
	case len(left) == 0 && len(right) == 0:
		return nil
	case len(right) == 0 && sortedOrigins(left):
		return left
	case len(left) == 0 && sortedOrigins(right):
		return right
	case slices.Equal(left, right) && sortedOrigins(left):
		return left
	}
	merged := make([]Origin, 0, len(left) + len(right))
	merged = append(merged, left...)
	merged = append(merged, right...)
	// An origin another function stored, at the same position as a local
	// one, is the same origin: the local one, which explanations can point
	// at, sorts first and stays.
	slices.SortFunc(
		merged,
		func(left, right Origin) int {
			return cmp.Or(compareOrigins(left, right), compareElsewhere(left, right))
		},
	)
	merged = slices.CompactFunc(
		merged,
		func(left, right Origin) bool {
			return compareOrigins(left, right) == 0
		},
	)
	if len(merged) > maxOrigins {
		merged = merged[:maxOrigins]
	}
	return slices.Clip(merged)
}

// sortedOrigins reports whether a list is already in merged form.
func sortedOrigins(origins []Origin) bool {
	if len(origins) > maxOrigins {
		return false
	}
	for index := 1; index < len(origins); index++ {
		if compareOrigins(origins[index - 1], origins[index]) >= 0 {
			return false
		}
	}
	return true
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

// compareElsewhere puts an origin of this function before the same origin
// stored elsewhere.
func compareElsewhere(left, right Origin) int {
	switch {
	case left.Elsewhere == right.Elsewhere:
		return 0
	case right.Elsewhere:
		return -1
	}
	return 1
}

func funcKey(function *types.Func) string {
	if function == nil {
		return ""
	}
	return function.FullName()
}

// onlyParameterOrigins reports whether every origin of a nilable value,
// including those past the origin cap, is a parameter of the analyzed
// function, and returns their summary bits. overflow reports a parameter that
// has no summary bit.
func onlyParameterOrigins(value Value) (bits uint64, overflow bool, only bool) {
	if value.kinds != 1 << Parameter {
		return 0, false, false
	}
	return value.params, value.overflow, true
}
