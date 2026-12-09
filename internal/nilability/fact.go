package nilability

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math/bits"
	"slices"
)

// FactSchema is the version of the fact encoding. Changing the encoding or
// the meaning of any field changes it.
const FactSchema = 5

// ResultSummary is the fact form of one Result.
type ResultSummary struct {
	State uint8
	Guard int8
	Params uint64
	Floor uint8
	Reason uint8
}

// ParamSummary is the fact form of one Param.
type ParamSummary struct {
	Demands uint16
	Reason uint8
}

// ConditionSummary is the fact form of one inferred condition: when the
// function's bool result is Truth, parameter Param, or the receiver at -1,
// is non-nil.
type ConditionSummary struct {
	Truth bool
	Param int8
}

// FunctionNilability is the per-function fact: a summary with no position,
// pointer, type string or located reason in it, so it stays the same when
// lines move.
type FunctionNilability struct {
	Schema uint8
	Results []ResultSummary
	Receiver ParamSummary
	Params []ParamSummary
	// Conditions are the inferred conditions of a function returning one
	// bool, sorted with false before true and then by parameter.
	Conditions []ConditionSummary
}

// AFact marks FunctionNilability as an object fact.
func (*FunctionNilability) AFact() {}

func (f *FunctionNilability) String() string {
	return fmt.Sprintf("nilability%+v", *f)
}

// NewFact converts an inferred summary to its fact.
func NewFact(summary Summary) (FunctionNilability, error) {
	fact := FunctionNilability{
		Schema: FactSchema,
		Results: make([]ResultSummary, len(summary.Results)),
		Receiver: paramFact(summary.Receiver),
		Params: make([]ParamSummary, len(summary.Params)),
	}
	for index, result := range summary.Results {
		if result.Guard < 0 || result.Guard > 127 {
			return FunctionNilability{}, fmt.Errorf(
				"nilability result %d guard %d is out of range",
				index,
				result.Guard,
			)
		}
		fact.Results[index] = ResultSummary{
			State: uint8(result.State),
			Guard: int8(result.Guard),
			Params: result.Params,
			Floor: uint8(result.Floor),
			Reason: uint8(result.Reason),
		}
	}
	for index, param := range summary.Params {
		fact.Params[index] = paramFact(param)
	}
	for _, list := range
		[]struct {
			truth bool
			conditions []Condition
		}{{false, summary.FalseOnlyIf}, {true, summary.TrueOnlyIf}} {
		for _, condition := range list.conditions {
			if !condition.Inferred {
				continue
			}
			if condition.Holds != ConditionNonNil ||
				condition.Param < -1 ||
				condition.Param > 127 {
				return FunctionNilability{}, fmt.Errorf(
					"nilability condition on parameter %d cannot be a fact",
					condition.Param,
				)
			}
			fact.Conditions = append(
				fact.Conditions,
				ConditionSummary{Truth: list.truth, Param: int8(condition.Param)},
			)
		}
	}
	if err := fact.validate(); err != nil {
		return FunctionNilability{}, err
	}
	return fact, nil
}

func paramFact(param Param) ParamSummary {
	return ParamSummary{Demands: uint16(param.Demands), Reason: uint8(param.Reason)}
}

// Summary converts the fact back to the summary it was made from.
func (f FunctionNilability) Summary() Summary {
	summary := Summary{
		Results: make([]Result, len(f.Results)),
		Receiver: Param{
			Demands: Demands(f.Receiver.Demands),
			Reason: Reason(f.Receiver.Reason),
		},
		Params: make([]Param, len(f.Params)),
	}
	for index, result := range f.Results {
		summary.Results[index] = Result{
			State: ResultState(result.State),
			Guard: int(result.Guard),
			Params: result.Params,
			Floor: State(result.Floor),
			Reason: Reason(result.Reason),
		}
	}
	for index, param := range f.Params {
		summary.Params[index] = Param{
			Demands: Demands(param.Demands),
			Reason: Reason(param.Reason),
		}
	}
	for _, condition := range f.Conditions {
		entry := Condition{
			Param: int(condition.Param),
			Holds: ConditionNonNil,
			Inferred: true,
		}
		if condition.Truth {
			summary.TrueOnlyIf = append(summary.TrueOnlyIf, entry)
		} else {
			summary.FalseOnlyIf = append(summary.FalseOnlyIf, entry)
		}
	}
	return summary
}

func (f FunctionNilability) validate() error {
	if f.Schema != FactSchema {
		return fmt.Errorf("nilability fact schema %d is not %d", f.Schema, FactSchema)
	}
	for index, result := range f.Results {
		state := ResultState(result.State)
		if state > ResultMayNil {
			return fmt.Errorf(
				"nilability result %d has invalid state %d",
				index,
				result.State,
			)
		}
		if Reason(result.Reason) >= maxReason {
			return fmt.Errorf(
				"nilability result %d has invalid reason %d",
				index,
				result.Reason,
			)
		}
		if state == ResultNilWithError {
			if int(result.Guard) < 0 ||
				int(result.Guard) >= len(f.Results) ||
				int(result.Guard) == index {
				return fmt.Errorf(
					"nilability result %d has invalid guard %d",
					index,
					result.Guard,
				)
			}
		} else if result.Guard != 0 {
			return fmt.Errorf(
				"nilability result %d has a guard but is %s",
				index,
				state,
			)
		}
		if state == ResultFromParams ||
			(state == ResultNilWithError && result.Params != 0) {
			if state == ResultFromParams && result.Params == 0 {
				return fmt.Errorf(
					"nilability result %d has invalid parameters",
					index,
				)
			}
			if state == ResultFromParams &&
				State(result.Floor) != NonNil &&
				State(result.Floor) != Unknown {
				return fmt.Errorf("nilability result %d has invalid floor", index)
			}
			if state == ResultNilWithError && result.Floor != 0 {
				return fmt.Errorf(
					"nilability result %d has a floor but is %s",
					index,
					state,
				)
			}
			highest := 63 - bits.LeadingZeros64(result.Params)
			if highest - 1 >= len(f.Params) {
				return fmt.Errorf(
					"nilability result %d names a parameter the function lacks",
					index,
				)
			}
		} else if result.Params != 0 || result.Floor != 0 {
			return fmt.Errorf(
				"nilability result %d has parameters but is %s",
				index,
				state,
			)
		}
	}
	for index, condition := range f.Conditions {
		if int(condition.Param) < -1 || int(condition.Param) >= len(f.Params) {
			return fmt.Errorf(
				"nilability condition %d names a parameter the function lacks",
				index,
			)
		}
		if index > 0 {
			previous := f.Conditions[index - 1]
			if previous.Truth && !condition.Truth ||
				previous.Truth == condition.Truth &&
					previous.Param >= condition.Param {
				return fmt.Errorf(
					"nilability conditions are not sorted at %d",
					index,
				)
			}
		}
	}
	if len(f.Conditions) != 0 && len(f.Results) != 1 {
		return errors.New("nilability conditions need exactly one result")
	}
	params := append([]ParamSummary{f.Receiver}, f.Params...)
	for index, param := range params {
		if param.Demands &^ validDemands != 0 {
			return fmt.Errorf("nilability parameter %d has invalid demands", index - 1)
		}
		if Reason(param.Reason) >= maxReason {
			return fmt.Errorf("nilability parameter %d has invalid reason", index - 1)
		}
	}
	return nil
}

const validDemands = uint16(1) << maxSinkKind - 2

// MarshalBinary returns the canonical encoding of the fact.
func (f *FunctionNilability) MarshalBinary() ([]byte, error) {
	if err := f.validate(); err != nil {
		return nil, err
	}
	encoded := []byte{f.Schema}
	encoded = binary.AppendUvarint(encoded, uint64(len(f.Results)))
	for _, result := range f.Results {
		encoded = append(encoded, result.State, byte(result.Guard))
		encoded = binary.AppendUvarint(encoded, result.Params)
		encoded = append(encoded, result.Floor, result.Reason)
	}
	encoded = appendParam(encoded, f.Receiver)
	encoded = binary.AppendUvarint(encoded, uint64(len(f.Params)))
	for _, param := range f.Params {
		encoded = appendParam(encoded, param)
	}
	encoded = binary.AppendUvarint(encoded, uint64(len(f.Conditions)))
	for _, condition := range f.Conditions {
		truth := byte(0)
		if condition.Truth {
			truth = 1
		}
		encoded = append(encoded, truth, byte(condition.Param))
	}
	return encoded, nil
}

func appendParam(encoded []byte, param ParamSummary) []byte {
	encoded = binary.AppendUvarint(encoded, uint64(param.Demands))
	return append(encoded, param.Reason)
}

var errTruncatedFact = errors.New("nilability fact is truncated")

// UnmarshalBinary decodes a canonical encoding and rejects anything else:
// an unknown schema, an invalid field, or trailing bytes.
func (f *FunctionNilability) UnmarshalBinary(data []byte) error {
	reader := factReader{data: data}
	decoded := FunctionNilability{Schema: reader.byte()}
	if reader.err == nil && decoded.Schema != FactSchema {
		return fmt.Errorf("nilability fact schema %d is not %d", decoded.Schema, FactSchema)
	}
	results := reader.count()
	decoded.Results = make([]ResultSummary, 0, results)
	for range results {
		result := ResultSummary{State: reader.byte(), Guard: int8(reader.byte())}
		result.Params = reader.uvarint()
		result.Floor = reader.byte()
		result.Reason = reader.byte()
		decoded.Results = append(decoded.Results, result)
	}
	decoded.Receiver = reader.param()
	params := reader.count()
	decoded.Params = make([]ParamSummary, 0, params)
	for range params {
		decoded.Params = append(decoded.Params, reader.param())
	}
	conditions := reader.count()
	for range conditions {
		truth := reader.byte()
		param := int8(reader.byte())
		if truth > 1 && reader.err == nil {
			reader.err = errors.New("nilability condition truth is not 0 or 1")
		}
		decoded.Conditions = append(
			decoded.Conditions,
			ConditionSummary{Truth: truth == 1, Param: param},
		)
	}
	if reader.err != nil {
		return reader.err
	}
	if reader.offset != len(data) {
		return fmt.Errorf(
			"nilability fact has %d trailing bytes",
			len(data) - reader.offset,
		)
	}
	if err := decoded.validate(); err != nil {
		return err
	}
	canonical, err := decoded.MarshalBinary()
	if err != nil {
		return err
	}
	if !slices.Equal(canonical, data) {
		return errors.New("nilability fact is not canonically encoded")
	}
	*f = decoded
	return nil
}

type factReader struct {
	data []byte
	offset int
	err error
}

func (r *factReader) byte() byte {
	if r.err != nil {
		return 0
	}
	if r.offset >= len(r.data) {
		r.err = errTruncatedFact
		return 0
	}
	value := r.data[r.offset]
	r.offset++
	return value
}

func (r *factReader) uvarint() uint64 {
	if r.err != nil {
		return 0
	}
	value, size := binary.Uvarint(r.data[r.offset:])
	if size <= 0 {
		r.err = errTruncatedFact
		return 0
	}
	r.offset += size
	return value
}

// count reads a length and bounds it by the bytes left. Every counted element
// takes at least one byte, so a corrupt length allocates at most a fixed
// multiple of the input size.
func (r *factReader) count() int {
	value := r.uvarint()
	if r.err == nil && value > uint64(len(r.data) - r.offset) {
		r.err = errTruncatedFact
		return 0
	}
	return int(value)
}

func (r *factReader) param() ParamSummary {
	demands := r.uvarint()
	if r.err == nil && demands > 0xffff {
		r.err = errors.New("nilability fact demands overflow")
	}
	return ParamSummary{Demands: uint16(demands), Reason: r.byte()}
}
