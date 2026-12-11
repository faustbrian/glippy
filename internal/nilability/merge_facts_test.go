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

func silentNilCheckedOnBothBranches(c bool, p *int) {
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
	}
	checked := 0
	for name := range pkg.Members {
		function := pkg.Func(name)
		if function == nil {
			continue
		}
		sinks := Analyze(function, resolver).Sinks()
		switch {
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
	if checked != 4 {
		t.Errorf("checked %d probes, want 4", checked)
	}
}
