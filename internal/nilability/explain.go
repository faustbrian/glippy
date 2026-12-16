package nilability

import (
	"fmt"
	"go/token"
)

// Explanation is the chain of steps from a nil origin to a sink.
type Explanation struct {
	// Steps run origin first and sink last, at most eight.
	Steps []Step
}

// Step is one step of an explanation.
type Step struct {
	Text string
	// Pos is NoPos for steps in other packages, since facts hold no
	// positions.
	Pos token.Pos
}

const maxSteps = 8

var reasonNames = [...]string{
	ReasonNone: "none",
	ReturnsNilLiteral: "returns-nil-literal",
	ReturnsMapRead: "returns-map-read",
	ReturnsFailedAssertion: "returns-failed-assertion",
	ReturnsCheckedNil: "returns-checked-nil",
	ReturnsCalleeResult: "returns-callee-result",
	ReturnsGuardedByError: "returns-guarded-by-error",
	ReturnsParameter: "returns-parameter",
	DereferencesParameter: "dereferences-parameter",
	PassesToDemandedParameter: "passes-to-demanded-parameter",
	ExceedsLimit: "exceeds-limit",
	FollowsConvention: "follows-convention",
	DeclaredByModel: "declared-by-model",
	ReturnsPackageVariable: "returns-package-variable",
	ReturnsMapMiss: "returns-map-miss",
	ReturnsDiscardedResult: "returns-discarded-result",
	ReturnsZeroField: "returns-zero-field",
	ReturnsClosedChannel: "returns-closed-channel",
}

func (r Reason) String() string {
	if int(r) < len(reasonNames) {
		return reasonNames[r]
	}
	return "invalid"
}

var sinkNames = [...]string{
	SinkLoad: "dereferenced",
	SinkStore: "stored through",
	SinkFieldAddr: "used to access a field",
	SinkIndexAddr: "indexed as a pointer to an array",
	SinkSlice: "sliced as a pointer to an array",
	SinkCallValue: "called",
	SinkInvoke: "used to call a method",
	SinkMapUpdate: "written to as a map",
	SinkClose: "closed",
	SinkDemandedParam: "passed to a parameter that must not be nil",
	SinkElements: "passed to a parameter whose elements must not be nil",
	SinkDeclaredField: "stored into a field a project contract declares non-nil",
}

func (k SinkKind) String() string {
	if int(k) < len(sinkNames) && sinkNames[k] != "" {
		return sinkNames[k]
	}
	return "invalid"
}

func (a *analyzed) Explain(sink Sink) Explanation {
	steps := make([]Step, 0, maxSteps)
	// Sources come first and qualifiers such as a discarded or unchecked
	// guard after them.
	for _, qualifiers := range []bool{false, true} {
		for _, origin := range sink.Value.Origins {
			if isQualifier(origin.Kind) == qualifiers && len(steps) < maxSteps - 1 {
				steps = append(
					steps,
					Step{Text: originText(origin), Pos: origin.stepPos()},
				)
			}
		}
	}
	text := "the value is " + sink.Kind.String()
	if sink.Kind == SinkDemandedParam && sink.Callee != nil && sink.Field.Len > 0 {
		text = fmt.Sprintf(
			"the value is passed to %s of %s, whose field %s must not be nil",
			paramName(sink.Param),
			sink.Callee.FullName(),
			FieldPathName(sink.Operand.Type(), sink.Field),
		)
	} else if sink.Kind == SinkDemandedParam && sink.Callee != nil {
		text = fmt.Sprintf(
			"the value is passed to %s of %s, which must not be nil",
			paramName(sink.Param),
			sink.Callee.FullName(),
		)
	}
	if sink.Kind == SinkElements && sink.Callee != nil {
		text = fmt.Sprintf(
			"the collection is passed to %s of %s, whose elements must not be nil",
			paramName(sink.Param),
			sink.Callee.FullName(),
		)
	}
	steps = append(steps, Step{Text: text, Pos: sink.Instr.Pos()})
	return Explanation{Steps: steps}
}

// stepPos returns where an explanation step for the origin points: its
// position, unless another function stored it.
func (origin Origin) stepPos() token.Pos {
	if origin.Elsewhere {
		return token.NoPos
	}
	return origin.Pos
}

// calleeText describes a part of a callee's result, with the callee's
// reason for it when it has one.
func calleeText(part string, origin Origin) string {
	name := "the called function"
	if origin.Callee != nil {
		name = origin.Callee.FullName()
	}
	if origin.Reason == ReasonNone {
		return fmt.Sprintf("%s %d of %s may be nil", part, origin.Index, name)
	}
	return fmt.Sprintf("%s %d of %s may be nil (%s)", part, origin.Index, name, origin.Reason)
}

func originText(origin Origin) string {
	switch origin.Kind {
	case LiteralNil:
		return "the value is the nil constant"
	case MapRead:
		return "the value is read from a map, which gives nil for a missing key"
	case MapMiss:
		return "the value is read from a map and is nil when ok is false"
	case ClosedChannel:
		return "the value is received from a channel and is nil when ok is false because the channel is closed"
	case FailedAssertion:
		return "the value is a type assertion result and is nil when ok is false"
	case ErrorDiscarded:
		return "the error or ok result that guards the value was discarded"
	case ErrorUnchecked:
		return "the error or ok result that guards the value is not checked before this use"
	case GuardFailed:
		return "the value is used on the path where a result that guards it failed: an error was non-nil, or a bool had the value that marks it nil"
	case CheckedNil:
		return "the value was compared equal to nil"
	case CalleeCondition:
		name := "the called function"
		if origin.Callee != nil {
			name = origin.Callee.FullName()
		}
		switch origin.Index {
		case whenReturns:
			return fmt.Sprintf("%s returns only when this argument is nil", name)
		case whenTrue:
			return fmt.Sprintf(
				"%s returned true, which it does only when this argument is nil",
				name,
			)
		case whenFalse:
			return fmt.Sprintf(
				"%s returned false, which it does only when this argument is nil",
				name,
			)
		case whenNilError:
			return fmt.Sprintf(
				"the call's error was nil, which %s returns only when this argument is nil",
				name,
			)
		}
		return fmt.Sprintf("%s assumes this argument is nil", name)
	case CalleeResult:
		name := "the called function"
		if origin.Callee != nil {
			name = origin.Callee.FullName()
		}
		if origin.Reason == ReasonNone {
			return fmt.Sprintf("result %d of %s may be nil", origin.Index, name)
		}
		return fmt.Sprintf(
			"result %d of %s may be nil (%s)",
			origin.Index,
			name,
			origin.Reason,
		)
	case ResultField:
		return calleeText("a field of result", origin)
	case ResultElement:
		return calleeText("an element of result", origin)
	case Parameter:
		return fmt.Sprintf("%s may be nil", paramName(origin.Index))
	case Field:
		return "the field is not set when it is read, so it holds its nil zero value"
	case Global:
		return "the value is read from a package variable that may be nil"
	case DeclaredField:
		return "the value is read from a field a project contract declares nilable"
	case Unassigned:
		return "the variable is unassigned, so it holds its nil zero value"
	case ArgumentField:
		name := "the called function"
		if origin.Callee != nil {
			name = origin.Callee.FullName()
		}
		return fmt.Sprintf("%s may leave the field nil", name)
	case OutParameter:
		name := "the called function"
		if origin.Callee != nil {
			name = origin.Callee.FullName()
		}
		return fmt.Sprintf("the variable is set by %s only when that call succeeds", name)
	case LeftNil:
		name := "the called function"
		if origin.Callee != nil {
			name = origin.Callee.FullName()
		}
		target := "the variable"
		if origin.Index == leftNilField {
			target = "the field"
		}
		return fmt.Sprintf("%s may leave %s nil, even when it succeeds", name, target)
	}
	return "the value may be nil"
}

func paramName(index int) string {
	if index == -1 {
		return "the receiver"
	}
	return fmt.Sprintf("parameter %d", index)
}

func isQualifier(kind OriginKind) bool {
	return kind == ErrorDiscarded || kind == ErrorUnchecked || kind == GuardFailed
}
