package nilability

import (
	"go/types"
	"strings"
	"testing"
)

const mergeFactProbes = `
func mergeFetch() (*int, bool) { return nil, false }

func silentOkOnBothBranches(c bool) {
	p, ok := mergeFetch()
	if c {
		if !ok {
			return
		}
	} else {
		if !ok {
			return
		}
	}
	_ = *p
}

func mergeMaybe() *int { return nil }

func silentNilCheckedOnBothBranches(c bool) {
	p := mergeMaybe()
	if c {
		if p == nil {
			return
		}
	} else {
		if p == nil {
			return
		}
	}
	_ = *p
}

func reportedOkOnOneBranch(c bool) {
	p, ok := mergeFetch()
	if c {
		if !ok {
			return
		}
	}
	_ = *p
}

func silentUsedThenRechecked(c bool) {
	p := mergeMaybe()
	_ = *p
	if p != nil && c {
		println()
	}
	_ = *p
}

func silentGuardThenRechecked(c bool) {
	p, ok := mergeFetch()
	if !ok {
		return
	}
	if ok && c {
		println()
	}
	_ = *p
}

func reportedOkDisagrees(c bool) {
	p, ok := mergeFetch()
	if c {
		if ok {
			return
		}
	} else {
		if !ok {
			return
		}
	}
	_ = *p
}

func silentFlagsCorrelated(c bool) {
	var p *int
	var ok1, ok2 bool
	if c {
		p, ok1 = mergeFetch()
	} else {
		p, ok2 = mergeFetch()
	}
	if !ok1 || !ok2 {
		return
	}
	_ = *p
}

func silentFlagNarrowsMerge(c bool) {
	var p *int
	var ok1, ok2 bool
	if c {
		p, ok1 = mergeFetch()
	} else {
		p, ok2 = mergeFetch()
	}
	if !ok2 {
		return
	}
	_, _ = ok1, ok2
	_ = *p
}

func reportedFlagOtherValue(c bool) {
	var p *int
	var ok1, ok2 bool
	if c {
		p, ok1 = mergeFetch()
	} else {
		p, _ = mergeFetch()
	}
	if ok2 {
		return
	}
	_, _ = ok1, ok2
	_ = *p
}

func oneFindingAfterNilDeref(p *int) {
	q := mergeMaybe()
	if p == nil {
		_ = *p
		_ = *q
	}
}

func oneFindingDeadEdgeAtMerge(p *int, c bool) {
	q := mergeMaybe()
	if c {
		if p == nil {
			_ = *p
		} else {
			return
		}
	} else if q == nil {
		return
	}
	_ = *q
}

func reportedGuardNotAFlag(c bool) {
	var p *int
	var ok1, ok2 bool
	if c {
		p, ok1 = mergeFetch()
	} else {
		p, _ = mergeFetch()
		ok2 = true
	}
	if !ok2 {
		return
	}
	_ = ok1
	_ = *p
}

func reportedFlagPolarity(c bool) {
	var p *int
	var ok1, ok2 bool
	if c {
		p, ok1 = mergeFetch()
	} else {
		p, ok2 = mergeFetch()
	}
	if ok1 {
		return
	}
	_ = ok2
	_ = *p
}

func probeLoopContinueKeepsValue() {
	s := 0
	p, ok := mergeFetch()
	for ok {
		s += *p
		if s > 9 {
			ok = false
			continue
		}
		if s > 5 {
			continue
		}
		p, ok = mergeFetch()
	}
}

func reportedOkDisagreesMirrored(c bool) {
	p, ok := mergeFetch()
	if c {
		if !ok {
			return
		}
	} else {
		if ok {
			return
		}
	}
	_ = *p
}

func reportedOkInLoop(n int) {
	p, ok := mergeFetch()
	for range n {
		if !ok {
			continue
		}
	}
	_ = *p
}
`

func TestFactsHoldingOnEveryEdge(t *testing.T) {
	pkg := buildTestPackage(t, testPrelude + mergeFactProbes)
	resolver := testResolver{
		"mergeFetch": {
			Results: []Result{
				{State: ResultNilWithError, Guards: 1 << 1},
				{State: ResultUnknown},
			},
		},
		"mergeMaybe": {Results: []Result{{State: ResultMayNil, Reason: ReturnsNilLiteral}}},
	}
	checked := 0
	for name := range pkg.Members {
		function := pkg.Func(name)
		if function == nil {
			continue
		}
		sinks := Analyze(function, resolver).Sinks()
		switch {
		case name == "probeLoopContinueKeepsValue":
			// A Phi that is its own operand on a feasible back edge is
			// joined without narrowing again, so solving ends. The value
			// kept across continue has no settled guard (DEVELOP-7022).
			checked++
			if len(sinks) != 1 {
				t.Errorf("%s: %v, want one finding", name, sinkLabels(sinks))
			}
		case strings.HasPrefix(name, "oneFinding"):
			// The dereference of the nil p reports; nothing after it runs.
			checked++
			if len(sinks) != 1 {
				t.Errorf("%s: %v, want one finding", name, sinkLabels(sinks))
			}
		case name == "silentUsedThenRechecked":
			// The first use reports; the one after the merge does not.
			checked++
			if len(sinks) != 1 {
				t.Errorf("%s: %v, want one finding", name, sinkLabels(sinks))
			}
		case strings.HasPrefix(name, "silent"):
			checked++
			if len(sinks) != 0 {
				t.Errorf("%s: %v", name, sinkLabels(sinks))
			}
		case strings.HasPrefix(name, "reported"):
			checked++
			if len(sinks) == 0 {
				t.Errorf("%s reports nothing", name)
			}
		}
	}
	if checked != 16 {
		t.Errorf("checked %d probes, want 16", checked)
	}
}

// A return after a dereference of a parameter compared equal to nil never
// runs, so it does not make the result nil.
func TestDeadAfterNilDereference(t *testing.T) {
	solved, pkg := solveTest(
		t,
		`
func deadAfterDeref(p *int) *int {
	if p == nil {
		_ = *p
		return nil
	}
	return p
}
`,
		Config{},
	)
	summary, _ := solved.Summary(pkg.Func("deadAfterDeref").Object().(*types.Func))
	if state := summary.Results[0].State; state == ResultMayNil || state == ResultNilWithError {
		t.Errorf("result = %+v, want no nil from the dead return", summary.Results[0])
	}
}

// A parameter checked nil on one branch and only assumed nil, by a discarded
// assertion, on the other is not nil on every path to the return, so the nil
// returned after the merge does not follow it.
func TestMergedAssumptionDoesNotMakeFromParams(t *testing.T) {
	solved, pkg := solveTest(
		t,
		`
func assertNoError(err error) bool { return err == nil }
func helper(c bool, err error) *T {
	if c {
		if err != nil {
			return &T{}
		}
	} else {
		assertNoError(err)
	}
	return nil
}
`,
		Config{
			Declared: func(function *types.Func) (Declared, bool) {
				if function.Name() != "assertNoError" {
					return Declared{}, false
				}
				return Declared{
					AssumesOnlyIf: []Condition{{Param: 0, Holds: ConditionNil}},
				}, true
			},
		},
	)
	summary, _ := solved.Summary(pkg.Func("helper").Object().(*types.Func))
	if state := summary.Results[0].State; state == ResultFromParams {
		t.Errorf("helper result = %+v, want no FromParams", summary.Results[0])
	}
}
