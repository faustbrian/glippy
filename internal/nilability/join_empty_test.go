package nilability

import "testing"

const joinEmptyProbes = `
type joinErr struct{}

func (joinErr) Error() string { return "" }

func join(errs ...error) error { return nil }

func reportedJoinNothing() {
	_ = join().Error()
}

func silentJoinOne() {
	_ = join(joinErr{}).Error()
}
`

// A result nil only when every argument is nil is nil when the call passes
// no argument at all.
func TestAllParamsWithoutArguments(t *testing.T) {
	pkg := buildTestPackage(t, testPrelude + joinEmptyProbes)
	resolver := testResolver{
		"join": {
			Results: []Result{
				{
					State: ResultFromParams,
					Params: 1 << 1,
					Floor: NonNil,
					AllParams: true,
				},
			},
			Params: []Param{{}},
		},
	}
	if sinks := Analyze(pkg.Func("reportedJoinNothing"), resolver).Sinks(); len(sinks) != 1 {
		t.Errorf("join() with no arguments: %v", sinkLabels(sinks))
	}
	if sinks := Analyze(pkg.Func("silentJoinOne"), resolver).Sinks(); len(sinks) != 0 {
		t.Errorf("join(err): %v", sinkLabels(sinks))
	}
}
