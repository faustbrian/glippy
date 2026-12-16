package contracts

import (
	"encoding/binary"
	"fmt"
	"go/types"
	"slices"
	"sort"
)

// NormalizeNilability validates one nilability declaration outside a
// contract file, such as a library model entry, with the same rules a
// contract file applies to these fields. The declaration must state at
// least one effect.
func NormalizeNilability(raw NilabilityDeclaration, source Source) (Function, error) {
	if !validSymbol(raw.Symbol) {
		return Function{}, sourceError(source, "invalid function symbol %q", raw.Symbol)
	}
	function := Function{Symbol: raw.Symbol, NoReturn: raw.NoReturn, Source: source}
	var err error
	function.NilError, err = normalizeNilError(raw.NilError, source)
	if err != nil {
		return Function{}, err
	}
	if err := normalizeNilability(&function, raw, source); err != nil {
		return Function{}, err
	}
	if !function.HasNilability() {
		return Function{}, sourceError(
			source,
			"function %q does not declare a nilability effect",
			function.Symbol,
		)
	}
	return function, nil
}

// ValidateNilability checks the nilability fields of a declaration against
// one loaded function: every index must exist and name a value of the kind
// its field needs. Unlike a contract, a library model's nil-error relation
// may also be guarded by a final bool result, as in a comma-ok method. With a
// bool guard, when-error-nil applies when the guard is true and
// when-error-non-nil when it is false.
func ValidateNilability(declaration Function, function *types.Func) error {
	signature, _ := function.Type().(*types.Signature)
	if signature == nil {
		return sourceError(
			declaration.Source,
			"function symbol %q has no signature",
			declaration.Symbol,
		)
	}
	strict := declaration
	strict.NilError = nil
	results := signature.Results()
	for _, relation := range declaration.NilError {
		if relation.Error == results.Len() - 1 &&
			relation.Value < results.Len() &&
			isBool(results.At(relation.Error).Type()) {
			if !nilabilityCapable(results.At(relation.Value).Type()) {
				return sourceError(
					declaration.Source,
					"function symbol %q result index %d is not nil-capable",
					declaration.Symbol,
					relation.Value,
				)
			}
			continue
		}
		strict.NilError = append(strict.NilError, relation)
	}
	if err := validateNilErrorSignature(strict, signature); err != nil {
		return err
	}
	return validateNilabilitySignature(declaration, signature)
}

// normalizeNilability fills the nilability fields other than nil-error and
// noreturn, which every declaration kind already normalizes.
func normalizeNilability(function *Function, raw NilabilityDeclaration, source Source) error {
	function.WritesNothing = raw.WritesNothing
	var err error
	function.NonNilBeside, err = normalizeNonNilBeside(raw.NonNilBeside, source)
	if err != nil {
		return err
	}
	// A result nil whenever its error is non-nil cannot also be non-nil
	// beside a sentinel, which is a non-nil error.
	for _, relation := range function.NilError {
		for _, beside := range function.NonNilBeside {
			if beside.Result == relation.Value &&
				beside.Error == relation.Error &&
				relation.WhenErrorNonNil == NilStateNil {
				return sourceError(
					source,
					"result %d is nil beside every non-nil error %d, so it cannot be non-nil beside %q",
					beside.Result,
					beside.Error,
					beside.Sentinel,
				)
			}
		}
	}
	function.NilResults, err = normalizeNilResults(raw.NilResults, source)
	if err != nil {
		return err
	}
	for _, relation := range function.NilError {
		for _, result := range function.NilResults {
			if result.Result == relation.Value {
				return sourceError(
					source,
					"result %d is declared by both nil-error and nil-results",
					result.Result,
				)
			}
		}
	}
	function.RequiresNonNil, err = normalizeIndices(
		"requires-non-nil",
		raw.RequiresNonNil,
		source,
	)
	if err != nil {
		return err
	}
	function.ReceiverRequiresNonNil = raw.ReceiverRequiresNonNil
	function.MayLeaveNil, err = normalizeIndices("may-leave-nil", raw.MayLeaveNil, source)
	if err != nil {
		return err
	}
	for _, conditions := range
		[]struct {
			name string
			input []ConditionDeclaration
			output *[]ParamCondition
		}{
			{
				name: "returns-only-if",
				input: raw.ReturnsOnlyIf,
				output: &function.ReturnsOnlyIf,
			},
			{name: "true-only-if", input: raw.TrueOnlyIf, output: &function.TrueOnlyIf},
			{
				name: "nil-error-only-if",
				input: raw.NilErrorOnlyIf,
				output: &function.NilErrorOnlyIf,
			},
			{
				name: "assumes-only-if",
				input: raw.AssumesOnlyIf,
				output: &function.AssumesOnlyIf,
			},
		} {
		*conditions.output, err = normalizeConditions(
			conditions.name,
			conditions.input,
			source,
		)
		if err != nil {
			return err
		}
	}
	return nil
}

func normalizeNilResults(input []NilResultDeclaration, source Source) ([]NilResult, error) {
	if len(input) > MaxIndices {
		return nil, sourceError(
			source,
			"nil-results contains more than %d entries",
			MaxIndices,
		)
	}
	result := make([]NilResult, len(input))
	for index, raw := range input {
		if raw.Result < 0 {
			return nil, sourceError(
				source,
				"nil-results entry %d contains a negative result index",
				index + 1,
			)
		}
		var state ResultState
		switch raw.State {
		case "non-nil":
			state = ResultNonNil
		case "may-nil":
			state = ResultMayNil
		case "unknown":
			state = ResultUnknown
		case "from-params":
			state = ResultFromParams
		case "from-all-params":
			state = ResultFromAllParams
		default:
			return nil, sourceError(
				source,
				"nil-results entry %d state must be non-nil, may-nil, unknown, from-params or from-all-params",
				index + 1,
			)
		}
		followsParams := state == ResultFromParams || state == ResultFromAllParams
		if followsParams != (len(raw.Params) != 0) {
			return nil, sourceError(
				source,
				"nil-results entry %d must list params exactly when its state is from-params or from-all-params",
				index + 1,
			)
		}
		params, err := normalizeIndices(
			fmt.Sprintf("nil-results entry %d params", index + 1),
			raw.Params,
			source,
		)
		if err != nil {
			return nil, err
		}
		result[index] = NilResult{Result: raw.Result, State: state, Params: params}
	}
	sort.Slice(
		result,
		func(left, right int) bool {
			return result[left].Result < result[right].Result
		},
	)
	for index := 1; index < len(result); index++ {
		if result[index - 1].Result == result[index].Result {
			return nil, sourceError(
				source,
				"nil-results repeats result %d",
				result[index].Result,
			)
		}
	}
	return result, nil
}

func normalizeConditions(
	name string,
	input []ConditionDeclaration,
	source Source,
) ([]ParamCondition, error) {
	if len(input) > MaxIndices {
		return nil, sourceError(
			source,
			"%s contains more than %d entries",
			name,
			MaxIndices,
		)
	}
	result := make([]ParamCondition, len(input))
	for index, raw := range input {
		if raw.Param < 0 {
			return nil, sourceError(
				source,
				"%s entry %d contains a negative parameter index",
				name,
				index + 1,
			)
		}
		var state Condition
		switch raw.State {
		case "nil":
			state = ConditionNil
		case "non-nil":
			state = ConditionNonNil
		case "true":
			state = ConditionTrue
		case "false":
			state = ConditionFalse
		case "pointee-non-nil":
			state = ConditionPointeeNonNil
		case "equal":
			state = ConditionEqual
		case "not-equal":
			state = ConditionNotEqual
		case "greater":
			state = ConditionGreater
		case "at-least":
			state = ConditionAtLeast
		case "length":
			state = ConditionLength
		case "non-empty":
			state = ConditionNonEmpty
		case "passes":
			state = ConditionPasses
		default:
			return nil, sourceError(
				source,
				"%s entry %d state must be nil, non-nil, true, false, pointee-non-nil, " +
					"equal, not-equal, greater, at-least, length, non-empty or passes",
				name,
				index + 1,
			)
		}
		selected := raw.When != ""
		if selected {
			plain := state == ConditionNil ||
				state == ConditionNonNil ||
				state == ConditionTrue ||
				state == ConditionFalse
			if !plain ||
				raw.Other == nil ||
				raw.WhenNonNil != nil ||
				!validSymbol(raw.When) {
				return nil, sourceError(
					source,
					"%s entry %d when must name a valid symbol, with other, on a " +
						"nil, non-nil, true or false entry",
					name,
					index + 1,
				)
			}
		}
		if state.Compared() != (raw.Other != nil && !selected) ||
			raw.Other != nil && (*raw.Other < 0 || *raw.Other == raw.Param) {
			return nil, sourceError(
				source,
				"%s entry %d other must name another parameter exactly for " +
					"equal, not-equal, greater, at-least and length",
				name,
				index + 1,
			)
		}
		if raw.Other != nil {
			other := *raw.Other
			raw.Other = &other
		}
		if raw.WhenNonNil != nil {
			when := *raw.WhenNonNil
			nilState := state == ConditionNil || state == ConditionNonNil
			if when < 0 || when == raw.Param || !nilState || name != "true-only-if" {
				return nil, sourceError(
					source,
					"%s entry %d when-non-nil must name another parameter of a " +
						"true-only-if nil or non-nil condition",
					name,
					index + 1,
				)
			}
			raw.WhenNonNil = &when
		}
		result[index] = ParamCondition{
			Param: raw.Param,
			State: state,
			WhenNonNil: raw.WhenNonNil,
			Other: raw.Other,
			When: raw.When,
		}
	}
	sort.SliceStable(
		result,
		func(left, right int) bool {
			if result[left].Param != result[right].Param {
				return result[left].Param < result[right].Param
			}
			return result[left].When < result[right].When
		},
	)
	for index := 1; index < len(result); index++ {
		// A parameter may repeat only with conditions selected by distinct
		// values of another argument.
		if result[index - 1].Param == result[index].Param &&
			(result[index - 1].When == "" ||
				result[index].When == "" ||
				result[index - 1].When == result[index].When) {
			return nil, sourceError(
				source,
				"%s repeats parameter %d",
				name,
				result[index].Param,
			)
		}
	}
	return result, nil
}

func validateNilErrorSignature(contract Function, signature *types.Signature) error {
	resultCount := signature.Results().Len()
	errorType := types.Universe.Lookup("error").Type()
	for _, relation := range contract.NilError {
		if relation.Value >= resultCount || relation.Error >= resultCount {
			return sourceError(
				contract.Source,
				"function symbol %q nil-error result indexes %d and %d exceed %d results",
				contract.Symbol,
				relation.Value,
				relation.Error,
				resultCount,
			)
		}
		if !types.AssignableTo(signature.Results().At(relation.Error).Type(), errorType) {
			return sourceError(
				contract.Source,
				"function symbol %q result index %d is not assignable to error",
				contract.Symbol,
				relation.Error,
			)
		}
		if !nilCapable(signature.Results().At(relation.Value).Type()) {
			return sourceError(
				contract.Source,
				"function symbol %q result index %d is not nil-capable",
				contract.Symbol,
				relation.Value,
			)
		}
	}
	return nil
}

func validateNilabilitySignature(contract Function, signature *types.Signature) error {
	results := signature.Results()
	params := signature.Params()
	parameter := func(field string, index int) (types.Type, error) {
		if index >= params.Len() {
			return nil, sourceError(
				contract.Source,
				"function symbol %q %s parameter index %d exceeds %d parameters",
				contract.Symbol,
				field,
				index,
				params.Len(),
			)
		}
		return params.At(index).Type(), nil
	}
	errorType := types.Universe.Lookup("error").Type()
	for _, relation := range contract.NonNilBeside {
		if relation.Result >= results.Len() || relation.Error >= results.Len() {
			return sourceError(
				contract.Source,
				"function symbol %q non-nil-beside result indexes %d and %d exceed %d results",
				contract.Symbol,
				relation.Result,
				relation.Error,
				results.Len(),
			)
		}
		if !nilabilityCapable(results.At(relation.Result).Type()) {
			return sourceError(
				contract.Source,
				"function symbol %q result index %d is not nil-capable",
				contract.Symbol,
				relation.Result,
			)
		}
		if !types.AssignableTo(results.At(relation.Error).Type(), errorType) {
			return sourceError(
				contract.Source,
				"function symbol %q non-nil-beside index %d is not an error",
				contract.Symbol,
				relation.Error,
			)
		}
	}
	for _, result := range contract.NilResults {
		if result.Result >= results.Len() {
			return sourceError(
				contract.Source,
				"function symbol %q nil-results result index %d exceeds %d results",
				contract.Symbol,
				result.Result,
				results.Len(),
			)
		}
		if !nilabilityCapable(results.At(result.Result).Type()) {
			return sourceError(
				contract.Source,
				"function symbol %q result index %d is not nil-capable",
				contract.Symbol,
				result.Result,
			)
		}
		for _, index := range result.Params {
			type_, err := parameter("nil-results", index)
			if err != nil {
				return err
			}
			if !nilabilityCapable(type_) {
				return sourceError(
					contract.Source,
					"function symbol %q nil-results parameter %d is not nil-capable",
					contract.Symbol,
					index,
				)
			}
		}
	}
	for _, index := range contract.RequiresNonNil {
		type_, err := parameter("requires-non-nil", index)
		if err != nil {
			return err
		}
		if !nilabilityCapable(type_) {
			return sourceError(
				contract.Source,
				"function symbol %q requires-non-nil parameter %d is not nil-capable",
				contract.Symbol,
				index,
			)
		}
	}
	for _, index := range contract.MayLeaveNil {
		type_, err := parameter("may-leave-nil", index)
		if err != nil {
			return err
		}
		// The call stores through the argument, so it is a pointer to a
		// nil-capable value, or any holding one, as json.Unmarshal's is.
		pointer, isPointer := type_.Underlying().(*types.Pointer)
		if !pointerOrAny(type_) || isPointer && !nilabilityCapable(pointer.Elem()) {
			return sourceError(
				contract.Source,
				"function symbol %q may-leave-nil parameter %d does not point to a nil-capable value",
				contract.Symbol,
				index,
			)
		}
		for _, conditions := range
			[][]ParamCondition{contract.TrueOnlyIf, contract.NilErrorOnlyIf} {
			for _, condition := range conditions {
				if condition.Param == index &&
					condition.State == ConditionPointeeNonNil {
					return sourceError(
						contract.Source,
						"function symbol %q may-leave-nil parameter %d also has a pointee-non-nil condition",
						contract.Symbol,
						index,
					)
				}
			}
		}
	}
	if contract.ReceiverRequiresNonNil && signature.Recv() == nil {
		return sourceError(
			contract.Source,
			"function symbol %q declares receiver-requires-non-nil but is not a method",
			contract.Symbol,
		)
	}
	if len(contract.NilErrorOnlyIf) != 0 &&
		(results.Len() == 0 || !isError(results.At(results.Len() - 1).Type())) {
		return sourceError(
			contract.Source,
			"function symbol %q declares nil-error-only-if but its final result is not an error",
			contract.Symbol,
		)
	}
	if len(contract.TrueOnlyIf) != 0 && (results.Len() != 1 || !isBool(results.At(0).Type())) {
		return sourceError(
			contract.Source,
			"function symbol %q declares true-only-if but does not return one bool",
			contract.Symbol,
		)
	}
	for _, conditions := range
		[]struct {
			name string
			values []ParamCondition
		}{
			{name: "returns-only-if", values: contract.ReturnsOnlyIf},
			{name: "true-only-if", values: contract.TrueOnlyIf},
			{name: "nil-error-only-if", values: contract.NilErrorOnlyIf},
			{name: "assumes-only-if", values: contract.AssumesOnlyIf},
		} {
		for _, condition := range conditions.values {
			type_, err := parameter(conditions.name, condition.Param)
			if err != nil {
				return err
			}
			if condition.WhenNonNil != nil {
				when, err := parameter(conditions.name, *condition.WhenNonNil)
				if err != nil {
					return err
				}
				// An empty interface can hold a typed nil that compares
				// non-nil, and no model needs one, so it is rejected.
				if !nilabilityCapable(when) || isEmptyInterface(when) {
					return sourceError(
						contract.Source,
						"function symbol %q %s when-non-nil parameter %d is not a nil-capable non-empty-interface type",
						contract.Symbol,
						conditions.name,
						*condition.WhenNonNil,
					)
				}
			}
			if condition.Other != nil {
				other, err := parameter(conditions.name, *condition.Other)
				if err != nil {
					return err
				}
				// Comparisons take their operands as any, as testify's do,
				// and a length may also be a plain integer.
				integer := condition.State == ConditionLength && isInteger(other)
				if condition.When == "" &&
					(!isEmptyInterface(type_) ||
						!isEmptyInterface(other) && !integer) {
					return sourceError(
						contract.Source,
						"function symbol %q %s parameter %d compares parameters that are not any",
						contract.Symbol,
						conditions.name,
						condition.Param,
					)
				}
			}
			boolean := condition.State == ConditionTrue ||
				condition.State == ConditionFalse
			pointee := condition.State == ConditionPointeeNonNil
			// Out-parameters are filled when the call reports success, so
			// pointee-non-nil belongs to true-only-if and nil-error-only-if,
			// and nil-error-only-if also holds non-nil for an argument the
			// call rejects with an error rather than using.
			outParameterList := conditions.name == "true-only-if" ||
				conditions.name == "nil-error-only-if"
			if pointee && !outParameterList ||
				conditions.name == "nil-error-only-if" &&
					!pointee &&
					condition.State != ConditionNonNil {
				return sourceError(
					contract.Source,
					"function symbol %q %s parameter %d cannot use state %s",
					contract.Symbol,
					conditions.name,
					condition.Param,
					condition.State,
				)
			}
			// A selected condition may test a bool passed as any, as So's
			// actual is.
			if boolean &&
				!isBool(type_) &&
				!(condition.When != "" && isEmptyInterface(type_)) ||
				pointee && !pointerOrAny(type_) ||
				!boolean && !pointee && !nilabilityCapable(type_) ||
				// non-empty follows testify's reflection, which sees through
				// a typed nil, so it holds only of an empty interface.
				(condition.State == ConditionNonEmpty ||
					condition.State == ConditionPasses) &&
					!isEmptyInterface(type_) {
				return sourceError(
					contract.Source,
					"function symbol %q %s parameter %d cannot hold its state",
					contract.Symbol,
					conditions.name,
					condition.Param,
				)
			}
		}
	}
	return nil
}

// NilabilityCapable reports whether a value of the type can be nil, as the
// nilability fields require.
func NilabilityCapable(type_ types.Type) bool {
	return nilabilityCapable(type_)
}

// nilabilityCapable reports whether a value of the type can be nil. A type
// parameter counts only when its constraint's type set holds nil-capable
// types alone, and unsafe.Pointer counts although it is a basic type.
func nilabilityCapable(type_ types.Type) bool {
	if parameter, isParameter := type_.(*types.TypeParam); isParameter {
		constraint, _ := parameter.Constraint().Underlying().(*types.Interface)
		return constraint != nil && typeSetNilCapable(constraint)
	}
	if basic, _ := type_.Underlying().(*types.Basic); basic != nil {
		return basic.Kind() == types.UnsafePointer
	}
	return nilCapable(type_)
}

// typeSetNilCapable reports whether every type in a constraint's type set
// is nil-capable. The set is the intersection of the embedded elements, so
// one element restricted to nil-capable types suffices. An interface with
// methods alone, such as any or fmt.Stringer, admits every type and does
// not count.
func typeSetNilCapable(constraint *types.Interface) bool {
	for index := range constraint.NumEmbeddeds() {
		if elementNilCapable(constraint.EmbeddedType(index)) {
			return true
		}
	}
	return false
}

func elementNilCapable(element types.Type) bool {
	switch element := element.(type) {
	case *types.Union:
		for index := range element.Len() {
			if !elementNilCapable(element.Term(index).Type()) {
				return false
			}
		}
		return element.Len() != 0
	}
	if embedded, isInterface := element.Underlying().(*types.Interface); isInterface {
		return typeSetNilCapable(embedded)
	}
	return nilabilityCapable(element)
}

func isInteger(type_ types.Type) bool {
	basic, _ := type_.Underlying().(*types.Basic)
	return basic != nil && basic.Info() & types.IsInteger != 0
}

func isBool(type_ types.Type) bool {
	basic, _ := type_.Underlying().(*types.Basic)
	return basic != nil && basic.Info() & types.IsBoolean != 0
}

// appendNilability appends the nilability fields of every function that
// declares any. A snapshot without them keeps its earlier identity.
func appendNilability(encoded []byte, functions []Function) []byte {
	declaring := make([]Function, 0)
	for _, function := range functions {
		if len(function.NilResults) != 0 ||
			len(function.RequiresNonNil) != 0 ||
			function.ReceiverRequiresNonNil ||
			len(function.MayLeaveNil) != 0 ||
			len(function.ReturnsOnlyIf) != 0 ||
			len(function.TrueOnlyIf) != 0 ||
			len(function.NilErrorOnlyIf) != 0 ||
			len(function.AssumesOnlyIf) != 0 ||
			function.WritesNothing ||
			function.Returns {
			declaring = append(declaring, function)
		}
	}
	if len(declaring) == 0 {
		return encoded
	}
	// A snapshot without nil-error-only-if or when-non-nil keeps its
	// version 1 identity, and one without a compared condition its version
	// 2 identity.
	version7 := slices.ContainsFunc(
		declaring,
		func(function Function) bool {
			return len(function.MayLeaveNil) != 0
		},
	)
	version6 := version7 ||
		slices.ContainsFunc(
			declaring,
			func(function Function) bool {
				return function.Returns
			},
		)
	version5 := version6 || slices.ContainsFunc(declaring, usesVersion5)
	version4 := version5 ||
		slices.ContainsFunc(
			declaring,
			func(function Function) bool {
				return function.WritesNothing
			},
		)
	version3 := version4 || slices.ContainsFunc(declaring, usesVersion3)
	version2 := version3 || slices.ContainsFunc(declaring, usesVersion2)
	switch {
	case version7:
		encoded = append(encoded, "nilability-v7"...)
	case version6:
		encoded = append(encoded, "nilability-v6"...)
	case version5:
		encoded = append(encoded, "nilability-v5"...)
	case version4:
		encoded = append(encoded, "nilability-v4"...)
	case version3:
		encoded = append(encoded, "nilability-v3"...)
	case version2:
		encoded = append(encoded, "nilability-v2"...)
	default:
		encoded = append(encoded, "nilability-v1"...)
	}
	encoded = binary.AppendUvarint(encoded, uint64(len(declaring)))
	for _, function := range declaring {
		encoded = appendString(encoded, function.Symbol)
		encoded = binary.AppendUvarint(encoded, uint64(len(function.NilResults)))
		for _, result := range function.NilResults {
			encoded = binary.AppendUvarint(encoded, uint64(result.Result))
			encoded = append(encoded, byte(result.State))
			encoded = appendIndices(encoded, result.Params)
		}
		encoded = appendIndices(encoded, function.RequiresNonNil)
		encoded = appendBool(encoded, function.ReceiverRequiresNonNil)
		if version4 {
			encoded = appendBool(encoded, function.WritesNothing)
		}
		if version6 {
			encoded = appendBool(encoded, function.Returns)
		}
		if version7 {
			encoded = appendIndices(encoded, function.MayLeaveNil)
		}
		lists := [][]ParamCondition{
			function.ReturnsOnlyIf,
			function.TrueOnlyIf,
			function.AssumesOnlyIf,
		}
		if version2 {
			lists = append(lists, function.NilErrorOnlyIf)
		}
		for _, conditions := range lists {
			encoded = binary.AppendUvarint(encoded, uint64(len(conditions)))
			for _, condition := range conditions {
				encoded = binary.AppendUvarint(encoded, uint64(condition.Param))
				encoded = append(encoded, byte(condition.State))
				if version2 {
					when := uint64(0)
					if condition.WhenNonNil != nil {
						when = uint64(*condition.WhenNonNil) + 1
					}
					encoded = binary.AppendUvarint(encoded, when)
				}
				if version3 {
					other := uint64(0)
					if condition.Other != nil {
						other = uint64(*condition.Other) + 1
					}
					encoded = binary.AppendUvarint(encoded, other)
				}
				if version5 {
					encoded = appendString(encoded, condition.When)
				}
			}
		}
	}
	return encoded
}

// usesVersion5 reports whether a function declares a condition selected by
// another argument's value, which version 4 of the identity cannot encode.
func usesVersion5(function Function) bool {
	for _, conditions := range
		[][]ParamCondition{
			function.ReturnsOnlyIf,
			function.TrueOnlyIf,
			function.NilErrorOnlyIf,
			function.AssumesOnlyIf,
		} {
		for _, condition := range conditions {
			if condition.When != "" {
				return true
			}
		}
	}
	return false
}

// normalizeNonNilBeside validates non-nil-beside relations and orders them
// by result and sentinel.
func normalizeNonNilBeside(
	input []NonNilBesideDeclaration,
	source Source,
) ([]SentinelRelation, error) {
	if len(input) == 0 {
		return nil, nil
	}
	if len(input) > MaxIndices {
		return nil, sourceError(
			source,
			"non-nil-beside contains more than %d entries",
			MaxIndices,
		)
	}
	result := make([]SentinelRelation, len(input))
	for index, raw := range input {
		if raw.Result < 0 || raw.Error < 0 || raw.Result == raw.Error {
			return nil, sourceError(
				source,
				"non-nil-beside needs distinct result and error indexes, got %d and %d",
				raw.Result,
				raw.Error,
			)
		}
		if !validSymbol(raw.Sentinel) {
			return nil, sourceError(
				source,
				"invalid non-nil-beside sentinel %q",
				raw.Sentinel,
			)
		}
		result[index] = SentinelRelation{
			Result: raw.Result,
			Error: raw.Error,
			Sentinel: raw.Sentinel,
		}
	}
	sort.Slice(
		result,
		func(left, right int) bool {
			if result[left].Result != result[right].Result {
				return result[left].Result < result[right].Result
			}
			if result[left].Error != result[right].Error {
				return result[left].Error < result[right].Error
			}
			return result[left].Sentinel < result[right].Sentinel
		},
	)
	for index := 1; index < len(result); index++ {
		if result[index] == result[index - 1] {
			return nil, sourceError(
				source,
				"duplicate non-nil-beside relation for result %d and %q",
				result[index].Result,
				result[index].Sentinel,
			)
		}
	}
	return result, nil
}

// appendNonNilBeside extends the canonical identity with non-nil-beside
// relations. A snapshot without them keeps the identity it had before they
// existed.
func appendNonNilBeside(encoded []byte, functions []Function) []byte {
	declaring := make([]Function, 0)
	for _, function := range functions {
		if len(function.NonNilBeside) != 0 {
			declaring = append(declaring, function)
		}
	}
	if len(declaring) == 0 {
		return encoded
	}
	encoded = append(encoded, "non-nil-beside-v1"...)
	encoded = binary.AppendUvarint(encoded, uint64(len(declaring)))
	for _, function := range declaring {
		encoded = appendString(encoded, function.Symbol)
		encoded = binary.AppendUvarint(encoded, uint64(len(function.NonNilBeside)))
		for _, relation := range function.NonNilBeside {
			encoded = binary.AppendUvarint(encoded, uint64(relation.Result))
			encoded = binary.AppendUvarint(encoded, uint64(relation.Error))
			encoded = appendString(encoded, relation.Sentinel)
		}
	}
	return encoded
}

func cloneNilability(function *Function) {
	function.NilResults = slices.Clone(function.NilResults)
	for index := range function.NilResults {
		function.NilResults[index].Params = slices.Clone(function.NilResults[index].Params)
	}
	function.RequiresNonNil = slices.Clone(function.RequiresNonNil)
	function.MayLeaveNil = slices.Clone(function.MayLeaveNil)
	function.ReturnsOnlyIf = slices.Clone(function.ReturnsOnlyIf)
	function.TrueOnlyIf = slices.Clone(function.TrueOnlyIf)
	function.NilErrorOnlyIf = slices.Clone(function.NilErrorOnlyIf)
	function.AssumesOnlyIf = slices.Clone(function.AssumesOnlyIf)
}

// String returns the state as a nil-results entry spells it.
func (s ResultState) String() string {
	switch s {
	case ResultNonNil:
		return "non-nil"
	case ResultMayNil:
		return "may-nil"
	case ResultUnknown:
		return "unknown"
	case ResultFromParams:
		return "from-params"
	case ResultFromAllParams:
		return "from-all-params"
	default:
		return fmt.Sprintf("ResultState(%d)", s)
	}
}

// String returns the condition as a condition entry spells it.
func (c Condition) String() string {
	switch c {
	case ConditionNil:
		return "nil"
	case ConditionNonNil:
		return "non-nil"
	case ConditionTrue:
		return "true"
	case ConditionFalse:
		return "false"
	case ConditionPointeeNonNil:
		return "pointee-non-nil"
	case ConditionEqual:
		return "equal"
	case ConditionNotEqual:
		return "not-equal"
	case ConditionGreater:
		return "greater"
	case ConditionAtLeast:
		return "at-least"
	case ConditionLength:
		return "length"
	case ConditionNonEmpty:
		return "non-empty"
	case ConditionPasses:
		return "passes"
	default:
		return fmt.Sprintf("Condition(%d)", c)
	}
}

// pointerOrAny reports whether a parameter can carry an out-parameter: a
// pointer, or an empty interface that holds one, as in json.Unmarshal.
func pointerOrAny(type_ types.Type) bool {
	switch underlying := type_.Underlying().(type) {
	case *types.Pointer:
		return true
	case *types.Interface:
		return underlying.Empty()
	}
	return false
}

func isError(type_ types.Type) bool {
	return types.Identical(type_, types.Universe.Lookup("error").Type())
}

// usesVersion2 reports whether a function declares a nilability field that
// version 1 of the identity cannot encode.
func usesVersion2(function Function) bool {
	if len(function.NilErrorOnlyIf) != 0 {
		return true
	}
	return slices.ContainsFunc(
		function.TrueOnlyIf,
		func(condition ParamCondition) bool {
			return condition.WhenNonNil != nil
		},
	)
}

// usesVersion3 reports whether a function declares a compared condition,
// which version 2 of the identity cannot encode.
func usesVersion3(function Function) bool {
	for _, conditions := range
		[][]ParamCondition{
			function.ReturnsOnlyIf,
			function.TrueOnlyIf,
			function.NilErrorOnlyIf,
			function.AssumesOnlyIf,
		} {
		if slices.ContainsFunc(
			conditions,
			func(condition ParamCondition) bool {
				return condition.Other != nil
			},
		) {
			return true
		}
	}
	return false
}

func isEmptyInterface(type_ types.Type) bool {
	underlying, isInterface := type_.Underlying().(*types.Interface)
	return isInterface && underlying.Empty()
}
