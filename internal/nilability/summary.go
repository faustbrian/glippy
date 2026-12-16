package nilability

import (
	"cmp"
	"math/bits"
	"slices"
	"strings"
)

// ResultState is a function result's place in the summary order: Bottom <
// NonNil < Unknown < FromParams < NilWithError < MayNil.
type ResultState uint8

const (
	// ResultBottom is a result no normal return has reached yet.
	ResultBottom ResultState = iota
	// ResultNonNil is a result never nil on a normal return.
	ResultNonNil
	// ResultUnknown is a result the engine assumes not nil.
	ResultUnknown
	// ResultFromParams is a result nil only when one of the parameters in
	// Result.Params is nil.
	ResultFromParams
	// ResultNilWithError is a result nil only when one of Result.Guards fails
	// or a parameter in Result.Params is nil.
	ResultNilWithError
	// ResultMayNil is a result that can be nil.
	ResultMayNil
)

var resultStateNames = [...]string{
	"bottom",
	"non-nil",
	"unknown",
	"from-params",
	"nil-with-error",
	"may-nil",
}

func (s ResultState) String() string {
	if int(s) < len(resultStateNames) {
		return resultStateNames[s]
	}
	return "invalid"
}

// Reason is a position-free code that names the kind of evidence for a result
// or demand. It never says where the evidence is, so a fact stays the same
// when lines move.
type Reason uint8

const (
	// ReasonNone is the reason of a result or parameter with nothing to say.
	ReasonNone Reason = iota
	// ReturnsNilLiteral is a result that returns the nil constant.
	ReturnsNilLiteral
	// ReturnsMapRead is a result that returns a map read.
	ReturnsMapRead
	// ReturnsFailedAssertion is a result that returns a failed comma-ok type
	// assertion.
	ReturnsFailedAssertion
	// ReturnsCheckedNil is a result that returns a value just compared equal
	// to nil.
	ReturnsCheckedNil
	// ReturnsCalleeResult is a result that returns a callee's nilable result.
	ReturnsCalleeResult
	// ReturnsGuardedByError is a result nil only alongside a failing error or
	// ok result.
	ReturnsGuardedByError
	// ReturnsParameter is a result nil only when a parameter is nil.
	ReturnsParameter
	// DereferencesParameter is a parameter the function reaches a sink with.
	DereferencesParameter
	// PassesToDemandedParameter is a parameter the function passes on to a
	// callee parameter that has a demand.
	PassesToDemandedParameter
	// ExceedsLimit is a function the engine did not analyze because it is
	// larger than its limits.
	ExceedsLimit
	// FollowsConvention is a result of an unsummarized callee whose last
	// result is an error or a bool.
	FollowsConvention
	// DeclaredByModel is a result or demand a library model or project
	// contract declares.
	DeclaredByModel
	// ReturnsPackageVariable is a result that returns a package variable
	// that may be nil.
	ReturnsPackageVariable
	// ReturnsMapMiss is a result that returns the value of a comma-ok map
	// read whose ok may be false.
	ReturnsMapMiss
	// ReturnsDiscardedResult is a result that returns a call's result whose
	// error or ok was discarded, and nothing else that may be nil.
	ReturnsDiscardedResult
	// ReturnsZeroField is a result that returns a field nothing set since
	// its struct was allocated.
	ReturnsZeroField
	// ReturnsClosedChannel is a result that returns the value of a comma-ok
	// receive whose ok may be false.
	ReturnsClosedChannel
	maxReason
)

// resultReasonPriority picks a result's reason code from the evidence the
// solver saw, by a fixed priority, after solving.
var resultReasonPriority = []Reason{
	DeclaredByModel,
	ExceedsLimit,
	ReturnsNilLiteral,
	ReturnsZeroField,
	ReturnsMapMiss,
	ReturnsClosedChannel,
	ReturnsFailedAssertion,
	ReturnsCheckedNil,
	ReturnsCalleeResult,
	ReturnsPackageVariable,
	ReturnsGuardedByError,
	ReturnsParameter,
	FollowsConvention,
	// Last, so a result keeps them only when plain map reads, or discarded
	// results, are its only evidence, which nil-flow's options rely on.
	ReturnsMapRead,
	ReturnsDiscardedResult,
}

// The reason bitset is 32 bits wide and the sink-kind bitset 16.
var (
	// Bit 31 is reasonExtendedGuard.
	_ [31 - maxReason]struct{}
	_ [16 - maxSinkKind]struct{}
)

// reasonExtendedGuard marks, in a reason set, a contribution whose guards
// only the extended return rules found. It is never a reason code.
const reasonExtendedGuard reasonSet = 1 << 31

// reasonSet holds the reasons seen while solving. It only grows, so carrying
// it does not affect termination.
type reasonSet uint32

func (s reasonSet) with(reason Reason) reasonSet {
	if reason == ReasonNone {
		return s
	}
	return s | 1 << reason
}

// pickResult picks a result's reason. A discarded result keeps its own
// code only when it is all the result returns; mixed with any other
// evidence it is the callee result it was before, so neither it nor a plain
// map read it would otherwise fall behind can hide that evidence.
func (s reasonSet) pickResult(state ResultState) Reason {
	// A guard found only by the extended return rules explains a result
	// that stays nil-with-error, and nothing else, so a result that a
	// conflicting return makes may-nil explains itself as it did before.
	if s & reasonExtendedGuard != 0 {
		s &^= reasonExtendedGuard
		if state == ResultNilWithError {
			return ReturnsGuardedByError
		}
	}
	discarded := reasonSet(0).with(ReturnsDiscardedResult)
	if s & discarded != 0 && s != discarded {
		s = s &^ discarded | reasonSet(0).with(ReturnsCalleeResult)
	}
	return s.pick(resultReasonPriority)
}

func (s reasonSet) pick(priority []Reason) Reason {
	for _, reason := range priority {
		if s & (1 << reason) != 0 {
			return reason
		}
	}
	return ReasonNone
}

// Result summarizes one result of a function.
type Result struct {
	State ResultState
	// Guards holds a bit per result index that guards a ResultNilWithError
	// result: the result is nil only where one of them failed. Inverted
	// marks the bool guards that fail when true rather than false.
	Guards uint64
	Inverted uint64
	// Params holds the parameters of a ResultFromParams result, and of a
	// ResultNilWithError result that is also nil when one of them is: bit 0
	// is the receiver and bit j+1 is parameter j.
	Params uint64
	// ElementParams holds, in the same bits, the parameters whose elements
	// a collection's element entry may be, as `s[i] = o[i]` makes the
	// returned s's elements: they are nil when the argument's are.
	ElementParams uint64
	// Floor is NonNil or Unknown for a ResultFromParams result: the state of
	// the result when every parameter in Params is non-nil.
	Floor State
	// AllParams makes a ResultFromParams result nil only when every
	// parameter in Params is nil, each element of a variadic one counted,
	// as for errors.Join. It is declared by models and contracts only.
	AllParams bool
	// Reason is the result's reason code, chosen after solving.
	Reason Reason
	// reasons is the evidence seen while solving.
	reasons reasonSet
}

// Beside states that result Result is not nil whenever error result Error
// is the package variable Sentinel, named package/path.Name.
type Beside struct {
	Result int
	Error int
	Sentinel string
}

// mergeBesides returns two relation lists' union, sorted and without
// repeats, as a fact requires.
// The declared relations of left come first, and right's are added only
// while the list stays within what a fact holds.
func mergeBesides(left, right []Beside) []Beside {
	merged := slices.Clone(left)
	for _, beside := range right {
		if len(merged) < maxFactBesides && !slices.Contains(merged, beside) {
			merged = append(merged, beside)
		}
	}
	slices.SortFunc(merged, compareBesides)
	return slices.Compact(merged)
}

// compareBesides orders relations by result, error and sentinel.
func compareBesides(left, right Beside) int {
	if left.Result != right.Result {
		return cmp.Compare(left.Result, right.Result)
	}
	if left.Error != right.Error {
		return cmp.Compare(left.Error, right.Error)
	}
	return strings.Compare(left.Sentinel, right.Sentinel)
}

// JoinResult returns the least upper bound of two result summaries.
func JoinResult(left, right Result) Result {
	if left.State == ResultBottom {
		return right
	}
	if right.State == ResultBottom {
		return left
	}
	reasons := left.reasons | right.reasons
	guards, inverted := left.Guards, left.Inverted
	if left.State == ResultNilWithError && right.State == ResultNilWithError {
		// The result is nil where either is, so where one of their guards
		// failed; past maxGuards, or with a bool in both polarities, it is
		// MayNil.
		var fits bool
		guards, inverted, fits = unionResultGuards(left, right)
		if !fits {
			return Result{State: ResultMayNil, reasons: reasons}
		}
	} else if right.State == ResultNilWithError {
		guards, inverted = right.Guards, right.Inverted
	}
	if left.State == ResultFromParams && right.State == ResultFromParams {
		return Result{
			State: ResultFromParams,
			Params: left.Params | right.Params,
			ElementParams: left.ElementParams | right.ElementParams,
			Floor: max(left.Floor, right.Floor),
			reasons: reasons,
		}
	}
	if left.State == ResultFromParams && right.State <= ResultUnknown {
		left.Floor = max(left.Floor, resultFloor(right.State))
		left.reasons = reasons
		return left
	}
	if right.State == ResultFromParams && left.State <= ResultUnknown {
		right.Floor = max(right.Floor, resultFloor(left.State))
		right.reasons = reasons
		return right
	}
	winner := left
	if right.State > left.State {
		winner = right
	}
	if winner.State == ResultNilWithError {
		// NilWithError keeps the parameters of a FromParams or NilWithError
		// operand: the result is nil when its guard fails or one of them is
		// nil, so a nil argument still makes it MayNil at a call.
		params := left.Params | right.Params
		return Result{
			State: ResultNilWithError,
			Guards: guards,
			Inverted: inverted,
			Params: params,
			ElementParams: left.ElementParams | right.ElementParams,
			reasons: reasons,
		}
	}
	return Result{State: winner.State, reasons: reasons}
}

// unionResultGuards unites two NilWithError results' guards and reports
// false when the union is too large or a bool guard is in both polarities.
func unionResultGuards(left, right Result) (guards, inverted uint64, fits bool) {
	guards = left.Guards | right.Guards
	inverted = left.Inverted | right.Inverted
	both := left.Guards & right.Guards
	if (left.Inverted ^ right.Inverted) & both != 0 {
		return 0, 0, false
	}
	return guards, inverted, bits.OnesCount64(guards) <= maxGuards
}

// guardBit returns the guard bit of result index, or false past the last
// bit.
func guardBit(index int) (uint64, bool) {
	if index < 0 || index > 62 {
		return 0, false
	}
	return 1 << index, true
}

// resultFloor maps a result at or below Unknown to the value state it stands
// for, as the floor of a FromParams result.
func resultFloor(state ResultState) State {
	switch state {
	case ResultNonNil:
		return NonNil
	case ResultUnknown:
		return Unknown
	}
	return Bottom
}

// SinkKind names an operation that panics on a nil operand.
type SinkKind uint8

const (
	// SinkLoad is a pointer load.
	SinkLoad SinkKind = iota + 1
	// SinkStore is a store through a pointer.
	SinkStore
	// SinkFieldAddr is the address of a field through a pointer.
	SinkFieldAddr
	// SinkIndexAddr is the address of an element through a pointer to an
	// array.
	SinkIndexAddr
	// SinkSlice is a slice of a pointer to an array.
	SinkSlice
	// SinkCallValue is a call of a function value.
	SinkCallValue
	// SinkInvoke is an interface method call.
	SinkInvoke
	// SinkMapUpdate is a write into a map.
	SinkMapUpdate
	// SinkClose is a close of a channel.
	SinkClose
	// SinkDemandedParam is an argument passed to a callee parameter or
	// receiver with a demand.
	SinkDemandedParam
	// SinkElements is an element of a parameter reaching a sink; at a call,
	// it is an argument whose elements may be nil passed to such a
	// parameter.
	SinkElements
	// SinkDeclaredField is a value stored into a struct field a project
	// contract declares non-nil (DEVELOP-7093).
	SinkDeclaredField
	maxSinkKind
)

// Demands is a set of sink kinds a function reaches with a parameter not
// refined to non-nil. An empty set means the function tolerates nil there.
type Demands uint16

// Has reports whether kind is in the set.
func (d Demands) Has(kind SinkKind) bool {
	return d & (1 << kind) != 0
}

// With returns the set with kind added.
func (d Demands) With(kind SinkKind) Demands {
	return d | 1 << kind
}

// Param summarizes one parameter or the receiver.
type Param struct {
	Demands Demands
	Reason Reason
}

// Condition is an argument state that a modeled call establishes.
type Condition struct {
	// Param is the parameter index, with -1 for the receiver.
	Param int
	// Holds is the state the argument has when the condition holds.
	Holds ConditionState
	// Conditional makes the condition hold unless the argument for
	// parameter WhenNonNil is known to be nil at the call (N37).
	Conditional bool
	WhenNonNil int
	// Other is the parameter a compared condition relates the argument to.
	Other int
	// When makes the condition hold only when the argument for Other is
	// the package-level variable or function the symbol names.
	When string
	// Inferred marks a condition the engine inferred from the function's
	// body rather than one a model or contract declares. It refines only
	// the argument itself, never a value converted into an empty interface
	// parameter, since the body saw only the interface.
	Inferred bool
}

// ConditionState is a state named by a library model condition.
type ConditionState uint8

const (
	// ConditionNil means the argument is nil.
	ConditionNil ConditionState = iota + 1
	// ConditionNonNil means the argument is not nil.
	ConditionNonNil
	// ConditionTrue means the argument is true.
	ConditionTrue
	// ConditionFalse means the argument is false.
	ConditionFalse
	// ConditionPointeeNonNil means the value the argument points to is not
	// nil, as for an out-parameter the call fills.
	ConditionPointeeNonNil
	// ConditionEqual and ConditionNotEqual mean the argument does or does
	// not equal the Other argument as testify compares them: a nil constant
	// on one side makes the other nil, or non-nil, as an interface.
	ConditionEqual
	ConditionNotEqual
	// ConditionGreater and ConditionAtLeast mean the argument is greater
	// than, or at least, the Other argument: a length above zero makes its
	// operand non-nil.
	ConditionGreater
	ConditionAtLeast
	// ConditionLength means the argument's length is the Other argument.
	ConditionLength
	// ConditionNonEmpty means the argument is neither nil nor false.
	ConditionNonEmpty
	// ConditionPasses means the argument is a passing gotest.tools
	// comparison: a bool passed as any is true, an error passed as any nil.
	ConditionPasses
)

// Summary is everything the engine knows about one function: its results,
// its receiver and parameter demands, and for modeled functions the
// conditions a call establishes. Results, Receiver, Params, the parameters
// nil whenever the function returns, for a function returning one bool the
// nil conditions its result implies, and for a function whose final result
// is an error the parameters a nil error proves non-nil are inferred and
// exported as facts; the rest come from library models and project
// contracts.
type Summary struct {
	Results []Result
	// Besides lists results that are not nil beside a named sentinel
	// error, which only project contracts declare (DEVELOP-7123).
	Besides []Beside
	Receiver Param
	Params []Param
	// NoReturn marks a call that never returns.
	NoReturn bool
	// WritesNothing marks a call that writes no memory its caller can
	// reach. Only library models and project contracts declare it.
	WritesNothing bool
	// ReturnsOnlyIf lists conditions that hold whenever the call returns.
	ReturnsOnlyIf []Condition
	// TrueOnlyIf lists conditions that hold when the call returns true.
	TrueOnlyIf []Condition
	// FalseOnlyIf lists conditions that hold when the call returns false.
	// Only inferred summaries have them.
	FalseOnlyIf []Condition
	// analyzed marks a summary made from at least one analysis, whose
	// inferred conditions a join intersects rather than replaces.
	analyzed bool
	// NilErrorOnlyIf lists conditions that hold when the call's final error
	// result is nil.
	NilErrorOnlyIf []Condition
	// AssumesOnlyIf lists conditions assumed after the call when its result
	// is discarded.
	AssumesOnlyIf []Condition
	// MayLeaveNil lists, sorted, the parameters whose pointee the call may
	// leave nil even when it succeeds, as json.Unmarshal does for a JSON
	// null: those library models and project contracts declare, and those
	// the function passes on to such a parameter (DEVELOP-7796), with -1
	// for the receiver. It is a may-property, so analyses join it.
	MayLeaveNil []int
	// MayLeaveNilOnError lists, sorted, the MayLeaveNil parameters whose
	// pointee the call may leave nil also when its final error is not nil.
	// Declared entries never are, since a failed json.Unmarshal never sets
	// a target to nil; an inferred wrapper's are, since it may fail after a
	// decode that succeeded.
	MayLeaveNilOnError []int
	// Shapes holds, by result, the field paths of a pointer-to-struct or
	// struct result that may be nil after the call. It is inferred, and nil when
	// no result has one.
	Shapes []Shape
	// FieldDemands lists, sorted by parameter and path, the demands on
	// fields of the objects parameters point to.
	FieldDemands []FieldDemand
	// FieldEffects lists, sorted by parameter and path, what the fields
	// of the objects parameters point to that the function may write hold
	// after it returns normally.
	FieldEffects []FieldEffect
	// CompleteEffects holds, in Result.Params bits, the parameters whose
	// object, and the objects reached from it along field chains, the
	// function writes only at the paths FieldEffects lists for them. It
	// is inferred and holds only where every analysis agrees.
	CompleteEffects uint64
	// ResultAliases lists, sorted, the results, or field paths of them,
	// that are an argument or one of its field chains at every normal
	// return. It is inferred and holds only where every analysis agrees.
	ResultAliases []ResultAlias
	// unreached holds a bit per result index that no normal return
	// reached by the time the function's component settled, now NonNil:
	// a value this package's functions read from it never arrives
	// (DEVELOP-7446). Facts leave it out, so other packages read NonNil.
	unreached uint64
}

// Param returns the summary of parameter index, or of the receiver for -1.
func (s Summary) Param(index int) Param {
	if index == -1 {
		return s.Receiver
	}
	if index < 0 || index >= len(s.Params) {
		return Param{}
	}
	return s.Params[index]
}

// ParamBit returns the FromParams bit of parameter index, or of the
// receiver for -1, and reports false when the summary format has none.
func ParamBit(index int) (uint64, bool) {
	return paramBit(index)
}

// paramBit returns the FromParams bit of parameter index, or of the receiver
// for -1. It reports false for a parameter past the last bit, 62; a result
// that depends on one is Unknown instead.
func paramBit(index int) (uint64, bool) {
	if index < -1 || index > 62 {
		return 0, false
	}
	return uint64(1) << (index + 1), true
}

// paramIndexes lists the parameter indexes in a FromParams set, with -1 for
// the receiver.
func paramIndexes(set uint64) []int {
	indexes := make([]int, 0, bits.OnesCount64(set))
	for set != 0 {
		bit := bits.TrailingZeros64(set)
		indexes = append(indexes, bit - 1)
		set &^= 1 << bit
	}
	return indexes
}
