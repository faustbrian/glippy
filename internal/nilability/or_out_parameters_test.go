package nilability

import (
	"go/types"
	"strings"
	"testing"
)

// TestOrOutParameters covers locals filled by a call such as errors.As
// whose bool result guards them: a call that does not fill a local cannot
// write it when only such calls take its address, and a local a fill call
// reaches only on some paths still holds its zero value on the others.
func TestOrOutParameters(t *testing.T) {
	solved, pkg := solveTest(
		t,
		`
func as(err error, target any) bool { return c }

func reportedFirstOfTwo(err error) int {
	var first, second *T
	if as(err, &first) || as(err, &second) {
		return first.f
	}
	return 0
}

func reportedSecondOfTwo(err error) int {
	var first, second *T
	if as(err, &first) || as(err, &second) {
		return second.f
	}
	return 0
}

func reportedOrDummy(err error) int {
	var target *T
	if as(err, &target) || c {
		return target.f
	}
	return 0
}

func silentAnd(err error) int {
	var first, second *T
	if as(err, &first) && as(err, &second) {
		return first.f + second.f
	}
	return 0
}

func silentFilledOnBothBranches(err error) int {
	var target *T
	if c {
		if !as(err, &target) {
			return 0
		}
	} else {
		if !as(err, &target) {
			return 0
		}
	}
	return target.f
}

func silentAfterOtherFill(err error) int {
	var first, second *T
	if !as(err, &first) {
		return 0
	}
	if !as(err, &second) {
		return 0
	}
	return first.f + second.f
}

func escaped(p **T) {}

func silentSetOnOtherBranch(err error) int {
	var target *T
	if c {
		if !as(err, &target) {
			return 0
		}
	} else {
		escaped(&target)
	}
	return target.f
}

func fatal() {}

func silentOtherBranchNeverReturns(err, other error) int {
	var target *T
	if err != nil {
		if !as(err, &target) {
			return 0
		}
	} else if other != nil {
		if !as(other, &target) {
			return 0
		}
	} else {
		fatal()
	}
	return target.f
}

func silentFlagged(err error) int {
	var target *T
	matched := err != nil && as(err, &target)
	if matched {
		return target.f
	}
	return 0
}

func silentCountedInLoop(errs []error) int {
	var target *T
	n := 0
	for _, err := range errs {
		if as(err, &target) {
			n++
			break
		}
	}
	if n > 0 {
		return target.f
	}
	return 0
}

func silentHitsInLoop(errs []error) int {
	var target *T
	var hits []error
	for _, err := range errs {
		if as(err, &target) {
			hits = append(hits, err)
			break
		}
	}
	if len(hits) > 0 {
		return target.f
	}
	return 0
}

func silentFoundEqualsTrue(errs []error) int {
	var target *T
	found := false
	for _, err := range errs {
		if as(err, &target) {
			found = true
			break
		}
	}
	if found == true {
		return target.f
	}
	return 0
}

func silentFoundInLoop(errs []error) int {
	var target *T
	found := false
	for _, err := range errs {
		if as(err, &target) {
			found = true
			break
		}
	}
	if found {
		return target.f
	}
	return 0
}
`,
		Config{
			Declared: func(function *types.Func) (Declared, bool) {
				if function.Name() == "fatal" {
					return Declared{NoReturn: true}, true
				}
				if function.Name() != "as" {
					return Declared{}, false
				}
				return Declared{
					TrueOnlyIf: []Condition{
						{Param: 1, Holds: ConditionPointeeNonNil},
					},
				}, true
			},
		},
	)
	checked := 0
	for name := range pkg.Members {
		function := pkg.Func(name)
		if function == nil {
			continue
		}
		sinks := solved.Function(function).Sinks()
		switch {
		case strings.HasPrefix(name, "silent"):
			checked++
			if len(sinks) != 0 {
				t.Errorf("%s: %v", name, sinkLabels(sinks))
			}
		case strings.HasPrefix(name, "reported"):
			checked++
			if len(sinks) != 1 {
				t.Errorf("%s: %v, want one field access", name, sinkLabels(sinks))
			}
		}
	}
	if checked != 13 {
		t.Errorf("checked %d probes, want 13", checked)
	}
}
