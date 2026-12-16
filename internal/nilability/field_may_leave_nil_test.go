package nilability

import (
	"go/types"
	"strings"
	"testing"
)

// TestMayLeaveNilFields covers a may-leave-nil call whose target is a
// struct field, as `json.Unmarshal(b, &c.f)`: a later write or dereference
// of the same field of the same object is reported, and a nil check, a
// store, another object's field, a read or a call between that could change
// the field keeps it silent. A decode on only one path is not followed yet,
// as for locals (DEVELOP-7796).
func TestMayLeaveNilFields(t *testing.T) {
	const decoders = `
type failure struct{}

func (*failure) Error() string { return "" }

func decode(data []byte, v any) error { return nil }

type config struct {
	fields map[string]int
	target *T
}
`
	cases := map[string]struct {
		body string
		want int
	}{
		"map field written": {
			`func run(b []byte) { var c config; if decode(b, &c.fields) != nil { return }; c.fields["k"] = 1 }`,
			1,
		},
		"pointer field dereferenced": {
			`func run(b []byte) int { c := &config{target: &T{}}; if decode(b, &c.target) != nil { return 0 }; return c.target.f }`,
			1,
		},
		"field set before the call": {
			`func run(b []byte) { c := config{fields: map[string]int{}}; _ = decode(b, &c.fields); c.fields["k"] = 1 }`,
			1,
		},
		"field checked": {
			`func run(b []byte) { var c config; if decode(b, &c.fields) != nil || c.fields == nil { return }; c.fields["k"] = 1 }`,
			0,
		},
		"field stored after": {
			`func run(b []byte) { var c config; _ = decode(b, &c.fields); c.fields = map[string]int{}; c.fields["k"] = 1 }`,
			0,
		},
		"other object's field": {
			`func run(b []byte) { var c config; d := config{fields: map[string]int{}}; _ = decode(b, &c.fields); d.fields["k"] = 1 }`,
			0,
		},
		"field replaced when nil": {
			`func run(b []byte) { var c config; if decode(b, &c.fields) != nil { return }; if c.fields == nil { c.fields = map[string]int{} }; c.fields["k"] = 1 }`,
			0,
		},
		"parameter's field": {
			`func run(c *config, b []byte) { if decode(b, &c.fields) != nil { return }; c.fields["k"] = 1 }`,
			1,
		},
		"field decoded on one path": {
			`func run(b []byte, ok bool) { var c config; if ok { _ = decode(b, &c.fields) }; c.fields["k"] = 1 }`,
			0,
		},
		"unrelated call between": {
			`func sink() {}; func run(b []byte) { var c config; if decode(b, &c.fields) != nil { return }; sink(); c.fields["k"] = 1 }`,
			0,
		},
		"field on the error path": {
			`func run(b []byte) { c := config{fields: map[string]int{}}; if decode(b, &c.fields) != nil { c.fields["e"] = 1 } }`,
			0,
		},
		"field read": {
			`func run(b []byte) int { var c config; if decode(b, &c.fields) != nil { return 0 }; return c.fields["k"] }`,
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
						Declared: func(
							function *types.Func,
						) (Declared, bool) {
							if function.Name() == "decode" {
								return Declared{
									MayLeaveNil: []int{1},
								}, true
							}
							return Declared{}, false
						},
					},
				)
				sinks := solved.Function(pkg.Func("run")).Sinks()
				if len(sinks) != test.want {
					t.Fatalf("sinks = %+v, want %d", sinks, test.want)
				}
				for _, sink := range sinks {
					leftNil := false
					for _, origin := range sink.Value.Origins {
						leftNil = leftNil ||
							origin.Kind == LeftNil &&
								origin.Callee != nil
					}
					if sink.Value.State != MayNil || !leftNil {
						t.Errorf(
							"sink value = %+v, want a LeftNil origin",
							sink.Value,
						)
					}
					steps := solved.
						Function(pkg.Func("run")).
						Explain(sink).
						Steps
					explained := false
					for _, step := range steps {
						explained = explained ||
							strings.Contains(
								step.Text,
								"may leave the field nil, even when it succeeds",
							)
					}
					if !explained {
						t.Errorf(
							"explanation = %+v, want it to name the field",
							steps,
						)
					}
				}
			},
		)
	}
}
