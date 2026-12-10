package nilability

import (
	"go/types"
	"testing"
)

// TestConditionalConditions covers a true-only-if condition that holds only
// unless another argument is known to be nil, as errors.Is is modeled: a
// true result makes err non-nil unless the target is nil (N37).
func TestConditionalConditions(t *testing.T) {
	pkg := buildTestPackage(
		t,
		testPrelude +
			`
type failure struct{}
func (failure) Error() string { return "" }
func is(err, target error) bool { return err == target }
func result(fail bool) error {
	if fail {
		return failure{}
	}
	return nil
}
func silentNonNilTarget(fail bool) int {
	err := result(fail)
	if !is(err, failure{}) {
		return 0
	}
	return len(err.Error())
}
func reportedNilTarget(fail bool) int {
	err := result(fail)
	if !is(err, nil) {
		return 0
	}
	return len(err.Error())
}
type table struct{ want error }
func silentTypedNilTarget(fail bool) int {
	err := result(fail)
	if !is(err, (*failure)(nil)) {
		return 0
	}
	return len(err.Error())
}
type coded interface {
	error
	Code() int
}
func reportedChangedInterfaceNilTarget(fail bool, target coded) int {
	if target != nil {
		return 0
	}
	err := result(fail)
	if !is(err, target) {
		return 0
	}
	return len(err.Error())
}
type renamed error
func reportedRenamedNilTarget(fail bool, target renamed) int {
	if target != nil {
		return 0
	}
	err := result(fail)
	if !is(err, error(target)) {
		return 0
	}
	return len(err.Error())
}
func reportedForwardedNilTarget(fail bool, test table) int {
	if test.want != nil {
		return 0
	}
	err := result(fail)
	if !is(err, test.want) {
		return 0
	}
	return len(err.Error())
}
func silentUnknownTarget(fail bool, test table) int {
	err := result(fail)
	if !is(err, test.want) {
		return 0
	}
	return len(err.Error())
}
func reportedCheckedNilTarget(fail bool, target error) int {
	if target != nil {
		return 0
	}
	err := result(fail)
	if !is(err, target) {
		return 0
	}
	return len(err.Error())
}
`,
	)
	resolver := testResolver{
		"result": {Results: []Result{{State: ResultMayNil}}, Params: []Param{{}}},
		"is": {
			Params: []Param{{}, {}},
			TrueOnlyIf: []Condition{
				{
					Param: 0,
					Holds: ConditionNonNil,
					Conditional: true,
					WhenNonNil: 1,
				},
			},
		},
	}
	for name, reported := range
		map[string]bool{
			"silentNonNilTarget": false,
			"reportedNilTarget": true,
			"silentUnknownTarget": false,
			"reportedCheckedNilTarget": true,
			"silentTypedNilTarget": false,
			"reportedChangedInterfaceNilTarget": true,
			"reportedForwardedNilTarget": true,
			"reportedRenamedNilTarget": true,
		} {
		sinks := Analyze(pkg.Func(name), resolver).Sinks()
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

// TestConditionalConditionsReadPackageVariables covers the common shape:
// the target is a package-level sentinel. A target not known to be nil,
// even one that may be nil, lets the condition hold, since comparing an
// error with a nil target is itself a bug (N37).
func TestConditionalConditionsReadPackageVariables(t *testing.T) {
	body := `
type failure struct{}
func (failure) Error() string { return "" }
var errSentinel error = failure{}
var errUnset error
func setUnset() { errUnset = failure{} }
func is(err, target error) bool { return err == target }
func result(fail bool) error {
	if fail {
		return errSentinel
	}
	return nil
}
func silentSentinelTarget(fail bool) int {
	err := result(fail)
	if !is(err, errSentinel) {
		return 0
	}
	return len(err.Error())
}
func newError() error { return failure{} }
func silentConstructedTarget(fail bool) int {
	err := result(fail)
	target := newError()
	if !is(err, target) {
		return 0
	}
	return len(err.Error())
}
func maybeError(fail bool) error {
	if fail {
		return failure{}
	}
	return nil
}
func silentMaybeNilCallTarget(fail bool) int {
	err := result(fail)
	if !is(err, maybeError(fail)) {
		return 0
	}
	return len(err.Error())
}
func silentUnsetVariableTarget(fail bool) int {
	err := result(fail)
	if !is(err, errUnset) {
		return 0
	}
	return len(err.Error())
}
`
	solved, pkg := solveTest(
		t,
		body,
		Config{
			Declared: func(function *types.Func) (Declared, bool) {
				if function.Name() != "is" {
					return Declared{}, false
				}
				return Declared{
					TrueOnlyIf: []Condition{
						{
							Param: 0,
							Holds: ConditionNonNil,
							Conditional: true,
							WhenNonNil: 1,
						},
					},
				}, true
			},
		},
	)
	for name, reported := range
		map[string]bool{
			"silentSentinelTarget": false,
			"silentConstructedTarget": false,
			"silentUnsetVariableTarget": false,
			"silentMaybeNilCallTarget": false,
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
