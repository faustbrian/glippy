package nilability

import (
	"go/types"
	"testing"
)

// TestDevirtualizedMayLeaveNil covers may-leave-nil on a call through an
// interface the resolver devirtualizes: the concrete method's declaration
// reaches the call, the interface method's adds to it, and where one
// declares pointee-non-nil and the other may-leave-nil on the same
// parameter, may-leave-nil wins as the more conservative state
// (DEVELOP-7797).
func TestDevirtualizedMayLeaveNil(t *testing.T) {
	const body = `
type failure struct{}

func (*failure) Error() string { return "" }

type decoder interface{ decode(v any) error }

type jsonDecoder struct{}

func (jsonDecoder) decode(v any) error { return nil }

func run() {
	var d decoder = jsonDecoder{}
	m := map[string]int{}
	if d.decode(&m) != nil {
		return
	}
	m["k"] = 1
}
`
	onInterface := func(function *types.Func) bool {
		signature, _ := function.Type().(*types.Signature)
		return signature != nil &&
			signature.Recv() != nil &&
			types.IsInterface(signature.Recv().Type())
	}
	leaves := Declared{MayLeaveNil: []int{0}}
	fills := Declared{NilErrorOnlyIf: []Condition{{Param: 0, Holds: ConditionPointeeNonNil}}}
	cases := map[string]struct {
		concrete, iface *Declared
		want int
	}{
		"concrete may-leave-nil": {&leaves, nil, 1},
		"interface may-leave-nil": {nil, &leaves, 1},
		"interface pointee-non-nil over concrete may-leave-nil": {&leaves, &fills, 1},
		"concrete pointee-non-nil under interface may-leave-nil": {&fills, &leaves, 1},
		"pointee-non-nil only": {&fills, nil, 0},
		"no declaration": {nil, nil, 0},
	}
	for name, test := range cases {
		t.Run(
			name,
			func(t *testing.T) {
				solved, pkg := solveTest(
					t,
					body,
					Config{
						Declared: func(
							function *types.Func,
						) (Declared, bool) {
							if function.Name() != "decode" {
								return Declared{}, false
							}
							declared := test.concrete
							if onInterface(function) {
								declared = test.iface
							}
							if declared == nil {
								return Declared{}, false
							}
							return *declared, true
						},
					},
				)
				sinks := solved.Function(pkg.Func("run")).Sinks()
				if len(sinks) != test.want {
					t.Fatalf("sinks = %+v, want %d", sinks, test.want)
				}
				for _, sink := range sinks {
					if !hasLeftNil(sink.Value) {
						t.Errorf(
							"sink value = %+v, want a LeftNil origin",
							sink.Value,
						)
					}
				}
			},
		)
	}
}

func hasLeftNil(value Value) bool {
	for _, origin := range value.Origins {
		if origin.Kind == LeftNil {
			return true
		}
	}
	return false
}
