package nilability

import (
	"go/types"
	"slices"
	"strings"
	"testing"
)

// TestMayLeaveNilLocals covers a call whose model says it may leave the
// value an argument points to nil even when it succeeds, as json.Unmarshal
// does for a JSON null (DEVELOP-7742): a later write or dereference of the
// local is reported whatever the local held before, except where the call's
// error is known not to be nil (DEVELOP-7795), and a nil check, a
// store after the call or a callee without the model keeps it silent.
func TestMayLeaveNilLocals(t *testing.T) {
	const decoders = `
type failure struct{}

func (*failure) Error() string { return "" }

func decode(data []byte, v any) error { return nil }

func decodeTyped(data []byte, p **T) error { return nil }

func other(data []byte, v any) error { return nil }
`
	// kind is the origin each sink must carry.
	cases := map[string]struct {
		body string
		want int
		kind OriginKind
	}{
		"map write after a successful call": {
			`func run(b []byte) { var m map[string]int; if decode(b, &m) != nil { return }; m["k"] = 1 }`,
			1,
			LeftNil,
		},
		"pointer dereference after a successful call": {
			`func run(b []byte) int { var p *T; if decode(b, &p) != nil { return 0 }; return p.f }`,
			1,
			LeftNil,
		},
		"typed pointer parameter": {
			`func run(b []byte) int { var p *T; if decodeTyped(b, &p) != nil { return 0 }; return p.f }`,
			1,
			LeftNil,
		},
		"dereference where the error is nil": {
			`func run(b []byte) int { var p *T; err := decode(b, &p); if err == nil { return p.f }; return 0 }`,
			1,
			LeftNil,
		},
		"made map on the error path": {
			`func run(b []byte) { m := map[string]int{}; if decode(b, &m) != nil { m["error"] = 1 } }`,
			0,
			LeftNil,
		},
		"made map on the error path through err": {
			`func run(b []byte) { m := map[string]int{}; if err := decode(b, &m); err != nil { m["error"] = 1; return }; m["ok"] = 1 }`,
			1,
			LeftNil,
		},
		"zero map on the error path": {
			`func run(b []byte) { var m map[string]int; if decode(b, &m) != nil { m["error"] = 1 } }`,
			1,
			Unassigned,
		},
		"second decode on the error path after a first": {
			`func run(b, c []byte) { m := map[string]int{}; _ = decode(b, &m); if decode(c, &m) != nil { m["x"] = 1 } }`,
			1,
			LeftNil,
		},
		"decode in a loop on the error path": {
			`func run(bs [][]byte) { m := map[string]int{}; for _, b := range bs { if decode(b, &m) != nil { m["e"] = 1 } } }`,
			1,
			LeftNil,
		},
		"made map where the error is unchecked": {
			`func run(b []byte) { m := map[string]int{}; _ = decode(b, &m); m["k"] = 1 }`,
			1,
			LeftNil,
		},
		"unrelated call between the decode and the write": {
			`func sink() {}; func run(b []byte) { var m map[string]int; if decode(b, &m) != nil { return }; sink(); m["k"] = 1 }`,
			1,
			LeftNil,
		},
		"decoded on one path": {
			`func run(b []byte, ok bool) int { var p *T; if ok { _ = decode(b, &p) }; return p.f }`,
			1,
			Unassigned,
		},
		"local made before the call": {
			`func run(b []byte) { m := map[string]int{}; if decode(b, &m) != nil { return }; m["k"] = 1 }`,
			1,
			LeftNil,
		},
		"error discarded": {
			`func run(b []byte) { var m map[string]int; _ = decode(b, &m); m["k"] = 1 }`,
			1,
			LeftNil,
		},
		"nil check after the call": {
			`func run(b []byte) { var m map[string]int; if decode(b, &m) != nil { return }; if m == nil { return }; m["k"] = 1 }`,
			0,
			LeftNil,
		},
		"replaced when nil": {
			`func run(b []byte) { var m map[string]int; if decode(b, &m) != nil { return }; if m == nil { m = map[string]int{} }; m["k"] = 1 }`,
			0,
			LeftNil,
		},
		"stored after the call": {
			`func run(b []byte) { var m map[string]int; _ = decode(b, &m); m = map[string]int{}; m["k"] = 1 }`,
			0,
			LeftNil,
		},
		"read only": {
			`func run(b []byte) int { var m map[string]int; if decode(b, &m) != nil { return 0 }; return m["k"] + len(m) }`,
			0,
			LeftNil,
		},
		"callee without the model": {
			`func run(b []byte) { m := map[string]int{}; if other(b, &m) != nil { return }; m["k"] = 1 }`,
			0,
			LeftNil,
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
						Declared: func(
							function *types.Func,
						) (Declared, bool) {
							switch function.Name() {
							case "decode", "decodeTyped":
								return Declared{
									MayLeaveNil: []int{1},
								}, true
							}
							return Declared{}, false
						},
					},
				)
				analyzed := solved.Function(pkg.Func("run"))
				sinks := analyzed.Sinks()
				if len(sinks) != test.want {
					t.Fatalf(
						"sinks = %d, want %d: %+v",
						len(sinks),
						test.want,
						sinks,
					)
				}
				kind := test.kind
				for _, sink := range sinks {
					found := slices.ContainsFunc(
						sink.Value.Origins,
						func(origin Origin) bool {
							return origin.Kind == kind &&
								(kind != LeftNil ||
									origin.Callee != nil)
						},
					)
					if sink.Value.State != MayNil ||
						!found ||
						sink.Value.DiscardedGuard() {
						t.Errorf(
							"sink value = %+v, want a %d origin",
							sink.Value,
							kind,
						)
					}
					if kind != LeftNil {
						continue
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
