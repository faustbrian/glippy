package nilability

import (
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
	if checked != 7 {
		t.Errorf("checked %d probes, want 7", checked)
	}
}
