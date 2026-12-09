package nilability

import "testing"

// TestLocalSummaries covers address-taken locals across a function's
// summary: a deferred call can change a captured named result before it is
// returned, and a captured error still guards the value stored beside it.
func TestLocalSummaries(t *testing.T) {
	body := `
type failure struct{}
func (failure) Error() string { return "" }
func dial(fail bool) (*T, error) {
	if fail {
		return nil, failure{}
	}
	return &T{}, nil
}
func deferredSet() (value *T) {
	defer func() { value = &T{} }()
	return nil
}
func deferredClear(fail bool) (value *T) {
	value = &T{}
	defer func() {
		if fail {
			value = nil
		}
	}()
	return value
}
func capturedPair(fail bool) (conn *T, err error) {
	read := func() { _, _ = conn, err }
	_ = read
	conn, err = dial(fail)
	return
}
func silentCheckedThroughCapturedError(fail bool) (err error) {
	var conn *T
	defer func() {
		if conn != nil && err != nil {
			conn = nil
		}
	}()
	conn, err = dial(fail)
	if err != nil {
		return err
	}
	_ = conn.f
	return nil
}
func silentDeferredSet() int { return deferredSet().f }
func lookupPair(m map[string]*T) (value *T, ok bool) {
	read := func() { _, _ = value, ok }
	_ = read
	value, ok = m["k"]
	return
}
func silentCallerChecksLookupPair(m map[string]*T) int {
	value, ok := lookupPair(m)
	if !ok {
		return 0
	}
	return value.f
}
func silentCallerChecksCapturedPair(fail bool) int {
	conn, err := capturedPair(fail)
	if err != nil {
		return 0
	}
	return conn.f
}
`
	solved, pkg := solveTest(t, body, Config{})
	for name, want := range
		map[string]ResultState{
			"deferredSet": ResultUnknown,
			"deferredClear": ResultUnknown,
			"capturedPair": ResultNilWithError,
			"lookupPair": ResultNilWithError,
		} {
		if got := summaryOf(t, solved, pkg, name).Results[0].State; got != want {
			t.Errorf("%s result = %v, want %v", name, got, want)
		}
	}
	for _, name := range
		[]string{
			"silentCheckedThroughCapturedError",
			"silentDeferredSet",
			"silentCallerChecksCapturedPair",
			"silentCallerChecksLookupPair",
		} {
		if sinks := solved.Function(pkg.Func(name)).Sinks(); len(sinks) != 0 {
			t.Errorf("%s: %v", name, sinkLabels(sinks))
		}
	}
}
