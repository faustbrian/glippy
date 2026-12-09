package nilability

import (
	"go/types"
	"testing"
)

// TestConditionalConditions covers a true-only-if condition that holds only
// while another argument is not nil, as errors.Is is modeled: a true result
// makes err non-nil only for a non-nil target.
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
		map[string]bool{"silentNonNilTarget": false, "reportedNilTarget": true} {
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
// the target is a package-level sentinel, which is non-nil.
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
func reportedCallTarget(fail bool) int {
	err := result(fail)
	if !is(err, maybeError(fail)) {
		return 0
	}
	return len(err.Error())
}
func reportedUnknownTarget(fail bool) int {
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
			"reportedUnknownTarget": true,
			"reportedCallTarget": true,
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
