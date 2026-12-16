package nilability

import (
	"fmt"
	"go/types"
	"slices"
	"strings"
	"testing"
)

// TestMayLeaveNilWrappers covers a function that passes one of its
// parameters on to a may-leave-nil parameter: it infers may-leave-nil for
// it, so its own callers report what the wrapped decoder may leave nil,
// and a parameter it only reads, checks first or does not forward stays
// out (DEVELOP-7796).
func TestMayLeaveNilWrappers(t *testing.T) {
	body := `
type failure struct{}

func (*failure) Error() string { return "" }

func decodeJSON(data []byte, v any) error { return nil }

func decode(data []byte, v any) error { return decodeJSON(data, v) }

func decodeTwice(first, second []byte, v any, w any) error {
	if err := decodeJSON(first, w); err != nil {
		return err
	}
	return decode(second, v)
}

func unrelated(data []byte, v any) error {
	var own map[string]int
	return decodeJSON(data, &own)
}

func check(v any) error { return nil }

func decodeChecked(data []byte, v any) error {
	if err := decodeJSON(data, v); err != nil {
		return err
	}
	return check(v)
}

func reportedOnWrapperErrorPath(b []byte) {
	m := map[string]int{}
	if decodeChecked(b, &m) != nil {
		m["e"] = 1
	}
}

func silentOnDirectErrorPath(b []byte) {
	m := map[string]int{}
	if decodeJSON(b, &m) != nil {
		m["e"] = 1
	}
}

type codec struct{}

func (codec) decode(data []byte, v any) error { return decodeJSON(data, v) }

func reportedThroughWrapper(b []byte) {
	var m map[string]int
	if decode(b, &m) != nil {
		return
	}
	m["k"] = 1
}

func reportedThroughMethod(b []byte) {
	m := map[string]int{}
	if (codec{}).decode(b, &m) != nil {
		return
	}
	m["k"] = 1
}

func silentUnrelated(b []byte) {
	m := map[string]int{}
	if unrelated(b, &m) != nil {
		return
	}
	m["k"] = 1
}
`
	solved, pkg := solveTest(
		t,
		body,
		Config{
			Declared: func(function *types.Func) (Declared, bool) {
				if function.Name() == "decodeJSON" {
					return Declared{MayLeaveNil: []int{1}}, true
				}
				return Declared{}, false
			},
		},
	)
	for name, want := range
		map[string][]int{
			"decode": {1},
			"decodeTwice": {2, 3},
			"unrelated": nil,
			"decodeChecked": {1},
		} {
		if got := summaryOf(t, solved, pkg, name).MayLeaveNil; !slices.Equal(got, want) {
			t.Errorf("%s may-leave-nil = %v, want %v", name, got, want)
		}
	}
	for name, want := range
		map[string]int{
			"reportedThroughWrapper": 1,
			"reportedThroughMethod": 1,
			"silentUnrelated": 0,
			"reportedOnWrapperErrorPath": 1,
			"silentOnDirectErrorPath": 0,
		} {
		sinks := solved.Function(pkg.Func(name)).Sinks()
		if len(sinks) != want {
			t.Errorf("%s sinks = %+v, want %d", name, sinks, want)
		}
		for _, sink := range sinks {
			if !slices.ContainsFunc(
				sink.Value.Origins,
				func(origin Origin) bool {
					return origin.Kind == LeftNil
				},
			) {
				t.Errorf("%s sink = %+v, want a LeftNil origin", name, sink.Value)
			}
		}
	}
}

// TestFactCarriesMayLeaveNil checks that a fact keeps the parameters a
// function may leave nil, so callers in other packages see them, and
// rejects one the function lacks.
func TestFactCarriesMayLeaveNil(t *testing.T) {
	summary := sampleSummary()
	summary.MayLeaveNil = []int{-1, 1}
	summary.MayLeaveNilOnError = []int{1}
	fact, err := NewFact(summary)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := fact.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	var decoded FunctionNilability
	if err := decoded.UnmarshalBinary(encoded); err != nil {
		t.Fatal(err)
	}
	if got := decoded.Summary().MayLeaveNil; !slices.Equal(got, []int{-1, 1}) {
		t.Errorf("round trip may-leave-nil = %v, want [-1 1]", got)
	}
	if got := decoded.Summary().MayLeaveNilOnError; !slices.Equal(got, []int{1}) {
		t.Errorf("round trip may-leave-nil on error = %v, want [1]", got)
	}
	outside := decoded
	outside.MayLeaveNilOnError |= 1 << 1
	if err := outside.validate(); err == nil {
		t.Error("may-leave-nil on error outside may-leave-nil was accepted")
	}
	decoded.MayLeaveNil |= 1 << 5
	if err := decoded.validate(); err == nil {
		t.Error("a may-leave-nil parameter the function lacks was accepted")
	}
	joined := JoinSummaries(Summary{MayLeaveNil: []int{1}}, Summary{MayLeaveNil: []int{0}})
	if !slices.Equal(joined.MayLeaveNil, []int{0, 1}) {
		t.Errorf("joined may-leave-nil = %v, want [0 1]", joined.MayLeaveNil)
	}
}

// TestMayLeaveNilWrapperContractFill checks that a wrapper whose contract
// declares that it fills its target outranks the may-leave-nil its body
// infers, so its callers stay silent past a nil error (DEVELOP-7796).
func TestMayLeaveNilWrapperContractFill(t *testing.T) {
	body := `
type failure struct{}

func (*failure) Error() string { return "" }

func decodeJSON(data []byte, v any) error { return nil }

func get(data []byte, out any) error { return decodeJSON(data, out) }

func run(b []byte) {
	var m map[string]int
	if get(b, &m) != nil {
		return
	}
	m["k"] = 1
}
`
	solved, pkg := solveTest(
		t,
		body,
		Config{
			Declared: func(function *types.Func) (Declared, bool) {
				switch function.Name() {
				case "decodeJSON":
					return Declared{MayLeaveNil: []int{1}}, true
				case "get":
					return Declared{
						NilErrorOnlyIf: []Condition{
							{Param: 1, Holds: ConditionPointeeNonNil},
						},
					}, true
				}
				return Declared{}, false
			},
		},
	)
	if sinks := solved.Function(pkg.Func("run")).Sinks(); len(sinks) != 0 {
		t.Errorf("sinks = %+v, want none behind the contract's fill", sinks)
	}
	if got := summaryOf(t, solved, pkg, "get").MayLeaveNil; len(got) != 0 {
		t.Errorf("get may-leave-nil = %v, want the contract's fill to drop it", got)
	}
}

// TestMayLeaveNilDeclaredOverInferredThroughInterface checks that a
// concrete method whose body forwards to may-leave-nil and whose own
// declaration repeats it keeps it through a devirtualized call whose
// interface method declares a fill, as declared may-leave-nil wins
// (DEVELOP-7796).
func TestMayLeaveNilDeclaredOverInferredThroughInterface(t *testing.T) {
	body := `
type failure struct{}

func (*failure) Error() string { return "" }

func decodeJSON(data []byte, v any) error { return nil }

type decoder interface{ decode(data []byte, v any) error }

type jsonDecoder struct{}

func (jsonDecoder) decode(data []byte, v any) error { return decodeJSON(data, v) }

func run(b []byte) {
	var d decoder = jsonDecoder{}
	m := map[string]int{}
	if d.decode(b, &m) != nil {
		return
	}
	m["k"] = 1
}
`
	solved, pkg := solveTest(
		t,
		body,
		Config{
			Declared: func(function *types.Func) (Declared, bool) {
				switch function.Name() {
				case "decodeJSON":
					return Declared{MayLeaveNil: []int{1}}, true
				case "decode":
					signature, _ := function.Type().(*types.Signature)
					if types.IsInterface(signature.Recv().Type()) {
						return Declared{
							NilErrorOnlyIf: []Condition{
								{
									Param: 1,
									Holds: ConditionPointeeNonNil,
								},
							},
						}, true
					}
					return Declared{MayLeaveNil: []int{1}}, true
				}
				return Declared{}, false
			},
		},
	)
	if sinks := solved.Function(pkg.Func("run")).Sinks(); len(sinks) != 1 {
		t.Errorf("sinks = %+v, want the write the declared may-leave-nil reports", sinks)
	}
}

// TestMayLeaveNilWrapperParameterPastFactBits checks that a forwarded
// parameter past the last fact bit is left out instead of failing export.
func TestMayLeaveNilWrapperParameterPastFactBits(t *testing.T) {
	params := make([]string, 64)
	for index := range params {
		params[index] = fmt.Sprintf("p%d any", index)
	}
	body := `
type failure struct{}

func (*failure) Error() string { return "" }

func decodeJSON(data []byte, v any) error { return nil }

func wide(data []byte, ` +
		strings.Join(params, ", ") +
		`) error {
	if err := decodeJSON(data, p61); err != nil {
		return err
	}
	return decodeJSON(data, p62)
}
`
	solved, pkg := solveTest(
		t,
		body,
		Config{
			Declared: func(function *types.Func) (Declared, bool) {
				if function.Name() == "decodeJSON" {
					return Declared{MayLeaveNil: []int{1}}, true
				}
				return Declared{}, false
			},
		},
	)
	summary := summaryOf(t, solved, pkg, "wide")
	if !slices.Equal(summary.MayLeaveNil, []int{62}) {
		t.Errorf("wide may-leave-nil = %v, want only parameter 62", summary.MayLeaveNil)
	}
	if _, err := NewFact(summary); err != nil {
		t.Errorf("NewFact() error = %v", err)
	}
	declared := summary
	declared.MayLeaveNil = []int{62, 63}
	fact, err := NewFact(declared)
	if err != nil ||
		fact.Summary().MayLeaveNil[0] != 62 ||
		len(fact.Summary().MayLeaveNil) != 1 {
		t.Errorf(
			"NewFact(declared past the bits) = %+v, %v; want only 62 kept",
			fact.MayLeaveNil,
			err,
		)
	}
}
