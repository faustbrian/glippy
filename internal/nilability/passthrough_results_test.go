package nilability

import "testing"

// TestPassthroughKeepsCalleeResults covers returning a callee's results
// directly: a result the callee may return nil beside a passing guard stays
// may-nil, while one the callee guards by its own result stays guarded.
func TestPassthroughKeepsCalleeResults(t *testing.T) {
	solved, pkg := solveTest(
		t,
		`
var dummy bool
func nilWithTrue() (*int, bool) {
	if dummy {
		return nil, true
	}
	return nil, false
}
func guarded() (*int, bool) {
	if dummy {
		return new(int), true
	}
	return nil, false
}
func passNilWithTrue() (*int, bool) { return nilWithTrue() }
func passGuarded() (*int, bool) { return guarded() }
func recursive(n int) (*int, bool) {
	if n == 0 {
		return nil, false
	}
	return recursive(n - 1)
}
func withError() (*int, error) {
	if dummy {
		return nil, errFailed
	}
	return new(int), nil
}
type failed struct{}
func (failed) Error() string { return "" }
var errFailed error = failed{}
func wrapOnError() (*int, error) {
	v, err := withError()
	if err != nil {
		return v, err
	}
	return v, nil
}
func wrapOnOk() (*int, bool) {
	v, ok := guarded()
	if !ok {
		return v, ok
	}
	return v, true
}
func silentWrappedError() int {
	v, err := wrapOnError()
	if err != nil {
		return 0
	}
	return *v
}
func failWith(err error) (*int, error) { return nil, err }
func wrapFailure(c bool) (*int, error) {
	if c {
		return failWith(errFailed)
	}
	return new(int), nil
}
func silentWrappedFailure(c bool) int {
	v, err := wrapFailure(c)
	if err != nil {
		return 0
	}
	return *v
}
func wrapNilOnFalse() (*int, bool) {
	v, ok := nilWithTrue()
	if !ok {
		return v, ok
	}
	return new(int), true
}
func unknownErr() error
func wrapUnknownError() (*int, error) { return failWith(unknownErr()) }
func mutualA(n int) (*int, bool) {
	if n == 0 {
		return nil, true
	}
	return mutualB(n - 1)
}
func mutualB(n int) (*int, bool) { return mutualA(n) }
func twoFlags() (*int, bool, bool) {
	if dummy {
		return nil, false, true
	}
	return new(int), true, false
}
func passKnownFalse() (*int, bool) {
	v, a, b := twoFlags()
	if !a {
		return v, a
	}
	println(b)
	return new(int), true
}
func reportedMutualChecked() int {
	if v, ok := mutualB(1); ok {
		return *v
	}
	return 0
}
func reportedThroughPassthrough() int {
	if v, ok := passNilWithTrue(); ok {
		return *v
	}
	return 0
}
func nilOnTrue() (*int, bool) {
	if dummy {
		return nil, true
	}
	return new(int), false
}
func passInverted() (*int, bool) { return nilOnTrue() }
func reportedInvertedPassthrough() int {
	if v, ok := passInverted(); ok {
		return *v
	}
	return 0
}
func silentInvertedPassthroughChecked() int {
	if v, ok := passInverted(); !ok {
		return *v
	}
	return 0
}
func silentGuardedPassthrough() int {
	if v, ok := passGuarded(); ok {
		return *v
	}
	return 0
}
`,
		Config{},
	)
	if state := summaryOf(t, solved, pkg, "passNilWithTrue").Results[0].State;
		state != ResultMayNil {
		t.Errorf("passNilWithTrue result 0 = %v, want may-nil", state)
	}
	// An error the function cannot see keeps the convention that a nil
	// beside it is guarded by it.
	for _, name := range
		[]string{
			"passGuarded",
			"recursive",
			"wrapOnError",
			"wrapOnOk",
			"wrapUnknownError",
			"wrapNilOnFalse",
		} {
		if state := summaryOf(t, solved, pkg, name).Results[0].State;
			state != ResultNilWithError {
			t.Errorf("%s result 0 = %v, want nil-with-error", name, state)
		}
	}
	for _, name := range []string{"reportedThroughPassthrough", "reportedInvertedPassthrough"} {
		if sinks := Analyze(pkg.Func(name), solved).Sinks(); len(sinks) != 1 {
			t.Errorf("%s: %v, want one finding", name, sinkLabels(sinks))
		}
	}
	// A passthrough whose guard is known false keeps the plain mapping.
	if result := summaryOf(t, solved, pkg, "passKnownFalse").Results[0];
		result.State != ResultNilWithError ||
			result.Guards != 1 << 1 ||
			result.Inverted != 0 {
		t.Errorf(
			"passKnownFalse result 0 = %+v, want nil-with-error on plain guard g2",
			result,
		)
	}
	// A passthrough keeps the callee's inverted guard (DEVELOP-7318).
	if result := summaryOf(t, solved, pkg, "passInverted").Results[0];
		result.State != ResultNilWithError ||
			result.Inverted != result.Guards ||
			result.Guards == 0 {
		t.Errorf(
			"passInverted result 0 = %+v, want nil-with-error on an inverted guard",
			result,
		)
	}
	for _, name := range
		[]string{
			"silentGuardedPassthrough",
			"silentWrappedError",
			"silentWrappedFailure",
			"silentInvertedPassthroughChecked",
		} {
		if sinks := Analyze(pkg.Func(name), solved).Sinks(); len(sinks) != 0 {
			t.Errorf("%s: %v", name, sinkLabels(sinks))
		}
	}
	// A cycle whose function returns nil beside true is nil exactly where
	// ok is true, which the passthrough now keeps as an inverted guard
	// (DEVELOP-7318), so a caller checking ok is still reported.
	for _, name := range []string{"mutualA", "mutualB"} {
		result := summaryOf(t, solved, pkg, name).Results[0]
		if result.State != ResultNilWithError ||
			result.Inverted != result.Guards ||
			result.Guards == 0 {
			t.Errorf(
				"%s result 0 = %+v, want nil-with-error on an inverted guard",
				name,
				result,
			)
		}
	}
	if sinks := Analyze(pkg.Func("reportedMutualChecked"), solved).Sinks(); len(sinks) != 1 {
		t.Errorf("reportedMutualChecked: %v, want one finding", sinkLabels(sinks))
	}
}
