package nilability

import (
	"go/types"
	"slices"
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
		map[string][]int{"decode": {1}, "decodeTwice": {2, 3}, "unrelated": nil} {
		if got := summaryOf(t, solved, pkg, name).MayLeaveNil; !slices.Equal(got, want) {
			t.Errorf("%s may-leave-nil = %v, want %v", name, got, want)
		}
	}
	for name, want := range
		map[string]int{
			"reportedThroughWrapper": 1,
			"reportedThroughMethod": 1,
			"silentUnrelated": 0,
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
	decoded.MayLeaveNil |= 1 << 5
	if err := decoded.validate(); err == nil {
		t.Error("a may-leave-nil parameter the function lacks was accepted")
	}
	joined := JoinSummaries(Summary{MayLeaveNil: []int{1}}, Summary{MayLeaveNil: []int{0}})
	if !slices.Equal(joined.MayLeaveNil, []int{0, 1}) {
		t.Errorf("joined may-leave-nil = %v, want [0 1]", joined.MayLeaveNil)
	}
}
