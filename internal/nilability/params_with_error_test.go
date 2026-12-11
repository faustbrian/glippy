package nilability

import "testing"

// TestParametersBesideError covers a parameter returned beside an error
// known non-nil at that return: the caller may not use it, so it leaves
// the result's parameters, as a nil beside that error does. Beside an
// error only assumed non-nil, it stays.
func TestParametersBesideError(t *testing.T) {
	solved, pkg := solveTest(
		t,
		`
type failure struct{}

func (*failure) Error() string { return "" }

func opaque() error

func besideKnownError(x *T) (*T, error) {
	if c {
		return x, &failure{}
	}
	return &T{}, nil
}

func besideUnknownError(x *T) (*T, error) {
	if c {
		return x, opaque()
	}
	return &T{}, nil
}

func (t *T) add(x *T) (*T, error) {
	if x == nil {
		return t, &failure{}
	}
	return t, nil
}

func reportedDiscardedWithNonNil(x *T) int {
	t := &T{}
	v, _ := t.add(x)
	return v.f
}

func forward(x *T) (*T, error) {
	if err := opaque(); err != nil {
		return x, err
	}
	return &T{}, nil
}

func silentCheckedForward() int {
	v, err := forward(nil)
	if err != nil {
		return 0
	}
	return v.f
}

func besideNilError(x *T) (*T, error) {
	return x, nil
}

func silentCheckedKnown() int {
	v, err := besideKnownError(nil)
	if err != nil {
		return 0
	}
	return v.f
}

func reportedUncheckedKnown() int {
	v, _ := besideKnownError(nil)
	return v.f
}

func reportedCheckedUnknown() int {
	v, err := besideUnknownError(nil)
	if err != nil {
		return 0
	}
	return v.f
}

func reportedCheckedNilError() int {
	v, err := besideNilError(nil)
	if err != nil {
		return 0
	}
	return v.f
}
`,
		Config{},
	)
	if result := summaryOf(t, solved, pkg, "besideKnownError").Results[0];
		result.State != ResultNilWithError ||
			result.Params != 0 ||
			result.Guards != 1 << 1 {
		t.Errorf(
			"besideKnownError: result 0 is %+v, want nil with an error and no parameters",
			result,
		)
	}
	for _, name := range []string{"besideUnknownError", "besideNilError"} {
		if params := summaryOf(t, solved, pkg, name).Results[0].Params; params == 0 {
			t.Errorf("%s: result 0 lost its parameter", name)
		}
	}
	for _, name := range []string{"silentCheckedKnown", "silentCheckedForward"} {
		if sinks := Analyze(pkg.Func(name), solved).Sinks(); len(sinks) != 0 {
			t.Errorf("%s: %v", name, sinkLabels(sinks))
		}
	}
	for _, name := range
		[]string{
			"reportedUncheckedKnown",
			"reportedCheckedUnknown",
			"reportedCheckedNilError",
			// A discarded error leaves the result possibly nil even for a
			// non-nil argument, as NilAway's lacking-guarding report has it.
			"reportedDiscardedWithNonNil",
		} {
		if sinks := Analyze(pkg.Func(name), solved).Sinks(); len(sinks) != 1 {
			t.Errorf("%s: %v, want one sink", name, sinkLabels(sinks))
		}
	}
}
