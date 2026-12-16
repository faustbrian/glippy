package nilability

import (
	"go/types"
	"strings"
	"testing"
)

// TestMayLeaveNilLocals covers a call whose model says it may leave the
// value an argument points to nil even when it succeeds, as json.Unmarshal
// does for a JSON null (DEVELOP-7742): a later write or dereference of the
// local is reported whatever the local held before, and a nil check, a
// store after the call or a callee without the model keeps it silent.
func TestMayLeaveNilLocals(t *testing.T) {
	const decoders = `
type failure struct{}

func (*failure) Error() string { return "" }

func decode(data []byte, v any) error { return nil }

func decodeTyped(data []byte, p **T) error { return nil }

func other(data []byte, v any) error { return nil }
`
	cases := map[string]struct {
		body string
		want int
	}{
		"map write after a successful call": {
			`func run(b []byte) { var m map[string]int; if decode(b, &m) != nil { return }; m["k"] = 1 }`,
			1,
		},
		"pointer dereference after a successful call": {
			`func run(b []byte) int { var p *T; if decode(b, &p) != nil { return 0 }; return p.f }`,
			1,
		},
		"typed pointer parameter": {
			`func run(b []byte) int { var p *T; if decodeTyped(b, &p) != nil { return 0 }; return p.f }`,
			1,
		},
		"dereference where the error is nil": {
			`func run(b []byte) int { var p *T; err := decode(b, &p); if err == nil { return p.f }; return 0 }`,
			1,
		},
		"dereference where the error is not nil": {
			`func run(b []byte) int { var p *T; if err := decode(b, &p); err != nil { return p.f }; return 0 }`,
			1,
		},
		"local made before the call": {
			`func run(b []byte) { m := map[string]int{}; if decode(b, &m) != nil { return }; m["k"] = 1 }`,
			1,
		},
		"error discarded": {
			`func run(b []byte) { var m map[string]int; _ = decode(b, &m); m["k"] = 1 }`,
			1,
		},
		"nil check after the call": {
			`func run(b []byte) { var m map[string]int; if decode(b, &m) != nil { return }; if m == nil { return }; m["k"] = 1 }`,
			0,
		},
		"replaced when nil": {
			`func run(b []byte) { var m map[string]int; if decode(b, &m) != nil { return }; if m == nil { m = map[string]int{} }; m["k"] = 1 }`,
			0,
		},
		"stored after the call": {
			`func run(b []byte) { var m map[string]int; _ = decode(b, &m); m = map[string]int{}; m["k"] = 1 }`,
			0,
		},
		"read only": {
			`func run(b []byte) int { var m map[string]int; if decode(b, &m) != nil { return 0 }; return m["k"] + len(m) }`,
			0,
		},
		"callee without the model": {
			`func run(b []byte) { m := map[string]int{}; if other(b, &m) != nil { return }; m["k"] = 1 }`,
			0,
		},
	}
	for name, test := range cases {
		t.Run(
			name,
			func(t *testing.T) {
				solved, pkg := solveTest(
					t,
					decoders + test.body,
					Config{
						Declared: func(function *types.Func) (Declared, bool) {
							switch function.Name() {
							case "decode", "decodeTyped":
								return Declared{MayLeaveNil: []int{1}}, true
							}
							return Declared{}, false
						},
					},
				)
				analyzed := solved.Function(pkg.Func("run"))
				sinks := analyzed.Sinks()
				if len(sinks) != test.want {
					t.Fatalf("sinks = %d, want %d: %+v", len(sinks), test.want, sinks)
				}
				for _, sink := range sinks {
					if sink.Value.State != MayNil ||
						len(sink.Value.Origins) != 1 ||
						sink.Value.Origins[0].Kind != LeftNil ||
						sink.Value.Origins[0].Callee == nil ||
						sink.Value.DiscardedGuard() {
						t.Errorf("sink value = %+v, want only a LeftNil origin", sink.Value)
					}
					steps := analyzed.Explain(sink).Steps
					texts := make([]string, 0, len(steps))
					for _, step := range steps {
						texts = append(texts, step.Text)
					}
					if !strings.Contains(
						strings.Join(texts, "\n"),
						"may leave the variable nil, even when it succeeds",
					) {
						t.Errorf("explanation = %q", texts)
					}
				}
			},
		)
	}
}
