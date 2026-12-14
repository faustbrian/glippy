package nilability

import (
	"go/token"
	"testing"
)

// TestNilBesideFailingGuard covers a value left nil on paths that set a
// non-nil error, joined with a guarded value: the join is nil only when the
// error is, so a check of the error covers it. With every file a build
// variant, the sentinels and the one an init sets keep their non-nil
// states, which the guard needs (DEVELOP-7462); only the may-nil current
// becomes Unknown.
func TestNilBesideFailingGuard(t *testing.T) {
	for _, variant := range []bool{false, true} {
		config := Config{}
		if variant {
			config.BuildVariantFile = func(*token.File) bool {
				return true
			}
		}
		checkNilBesideFailingGuard(t, config, variant)
	}
}

func checkNilBesideFailingGuard(t *testing.T, config Config, variant bool) {
	t.Helper()
	body := `
type failure struct{}
func (failure) Error() string { return "" }
var errFull error = failure{}
var errDraining error = failure{}
var errInit error
func init() { errInit = failure{} }
func make_(fail bool) (*T, error) {
	if fail {
		return nil, failure{}
	}
	return &T{}, nil
}
func check(mode int) error {
	if mode < 0 {
		return failure{}
	}
	return nil
}
func acquire(mode int) (*T, error) {
	err := check(mode)
	if err != nil {
		return nil, err
	}
	var value *T
	switch mode {
	case 0:
		err = errDraining
	case 1:
		value = &T{}
	default:
		err = errFull
	}
	return value, err
}
func acquireLeak(mode int) (*T, error) {
	err := check(mode)
	if err != nil {
		return nil, err
	}
	var value *T
	switch mode {
	case 0:
		err = errDraining
	case 1:
		value = &T{}
	}
	return value, err
}
func silentCheckedAcquire(mode int) int {
	value, err := acquire(mode)
	if err != nil {
		return 0
	}
	return value.f
}
func newError(i int) error { return failure{} }
func retry(n int) (*T, error) {
	value := &T{}
	err := check(n)
	for i := 0; i < n; i++ {
		value, err = nil, newError(i)
	}
	return value, err
}
func constructed(mode int) (*T, error) {
	err := check(mode)
	if err != nil {
		return nil, err
	}
	var value *T
	switch mode {
	case 0:
		err = newError(mode)
	default:
		value = &T{}
	}
	return value, err
}
var current *T
func reload(mode int) error {
	var next *T
	var err error
	switch mode {
	case 0:
		err = errDraining
	default:
		next = &T{}
	}
	current = next
	return err
}
func reportedReloaded() int { return current.f }
func silentChecked(mode int) int {
	var value *T
	var err error
	switch mode {
	case 0:
		err = errDraining
	case 1:
		value, err = make_(mode == 1)
	default:
		err = errFull
	}
	if err != nil {
		return 0
	}
	return value.f
}
func silentInitChecked(mode int) int {
	var value *T
	var err error
	if mode == 0 {
		err = errInit
	} else {
		value = &T{}
	}
	if err != nil {
		return 0
	}
	return value.f
}
func reportedLeak(mode int) int {
	var value *T
	var err error
	switch mode {
	case 0:
		err = errDraining
	case 1:
		value, err = make_(mode == 1)
	}
	if err != nil {
		return 0
	}
	return value.f
}
`
	solved, pkg := solveTest(t, body, config)
	for name, want := range
		map[string]ResultState{
			"acquire": ResultNilWithError,
			"acquireLeak": ResultMayNil,
			"retry": ResultNilWithError,
			"constructed": ResultNilWithError,
		} {
		if got := summaryOf(t, solved, pkg, name).Results[0].State; got != want {
			t.Errorf("%s result = %v, want %v", name, got, want)
		}
	}
	for name, reported := range
		map[string]bool{
			"silentChecked": false,
			"silentCheckedAcquire": false,
			"silentInitChecked": false,
			"reportedLeak": true,
			"reportedReloaded": !variant,
		} {
		sinks := solved.Function(pkg.Func(name)).Sinks()
		if got := len(sinks) != 0; got != reported {
			t.Errorf(
				"%s reports %v, want %v: %v",
				name,
				got,
				reported,
				sinkLabels(sinks),
			)
		}
	}
}

// TestFailingGuardUnderFlag checks that a failing-guard join used under a
// dominating bool keeps its guard: the correlated join of its raw
// operands may be nil, but must not replace the plain nil-with-error
// state (DEVELOP-7417).
func TestFailingGuardUnderFlag(t *testing.T) {
	body := `
type failure struct{}
func (failure) Error() string { return "" }
var errDraining error = failure{}
func acquireTraced(mode int, trace bool) (*T, error) {
	var value *T
	var err error
	switch mode {
	case 0:
		err = errDraining
	default:
		value = &T{}
	}
	if trace {
		return value, err
	}
	return &T{}, nil
}
func silentCheckedTraced(mode int, trace bool) int {
	value, err := acquireTraced(mode, trace)
	if err != nil {
		return 0
	}
	return value.f
}
func sinkTraced(mode int, trace bool) (int, error) {
	var value *T
	var err error
	switch mode {
	case 0:
		err = errDraining
	default:
		value = &T{}
	}
	if trace {
		return value.f, err
	}
	return 0, err
}
`
	solved, pkg := solveTest(t, body, Config{})
	got := summaryOf(t, solved, pkg, "acquireTraced").Results[0].State
	if got != ResultNilWithError {
		t.Errorf("acquireTraced result = %v, want %v", got, ResultNilWithError)
	}
	if sinks := solved.Function(pkg.Func("silentCheckedTraced")).Sinks(); len(sinks) != 0 {
		t.Errorf("silentCheckedTraced: %v, want none", sinkLabels(sinks))
	}
	sinks := solved.Function(pkg.Func("sinkTraced")).Sinks()
	if len(sinks) != 1 || !sinkHasOrigin(sinks[0], ErrorUnchecked) {
		t.Errorf("sinkTraced: %v, want the unchecked error's nil", sinkLabels(sinks))
	}
}
