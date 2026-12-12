package nilability

import "testing"

// TestCorrelatedMergeFacts checks that a branch after a merge learns what
// held on every edge into the merge its condition still allows: a guard
// kept in a bool, one half of a conjunction, and variables set together
// (DEVELOP-7347).
func TestCorrelatedMergeFacts(t *testing.T) {
	body := `
func takeBool(ok bool, p *T) int {
	guard := ok && p != nil
	if guard {
		return p.f
	}
	return 0
}
func silentGuardInBool() int { return takeBool(true, nil) }

func takeEither(ok bool, p *T) int {
	guard := ok || p != nil
	if guard {
		return p.f
	}
	return 0
}
func reportedGuardInDisjunction() int { return takeEither(true, nil) }

func takeConjunction(a, b *T) int {
	if a == nil && b == nil {
		return 0
	}
	if a == nil {
		return b.f
	}
	return 0
}
func silentGuardInConjunction() int { return takeConjunction(nil, nil) }

func takeOtherHalf(a, b *T) int {
	if a == nil && b == nil {
		return 0
	}
	return b.f
}
func reportedConjunctionLeavesOtherNil() int { return takeOtherHalf(&T{}, nil) }

func silentCorrelatedVariables(c bool) int {
	var provider, base *T
	if c {
		provider = &T{}
		base = &T{}
	}
	if provider != nil {
		return base.f
	}
	return 0
}

func reportedIndependentVariables(c, d bool) int {
	var provider, base *T
	if c {
		provider = &T{}
	}
	if d {
		base = &T{}
	}
	if provider != nil {
		return base.f
	}
	return 0
}
`
	solved, pkg := solveTest(t, body, Config{})
	for name, reported := range
		map[string]bool{
			"silentGuardInBool": false,
			"reportedGuardInDisjunction": true,
			"silentGuardInConjunction": false,
			"reportedConjunctionLeavesOtherNil": true,
			"silentCorrelatedVariables": false,
			"reportedIndependentVariables": true,
		} {
		function := pkg.Func(name)
		if function == nil {
			t.Fatalf("no function %s", name)
		}
		if got := len(solved.Function(function).Sinks()) > 0; got != reported {
			t.Errorf("%s reports %v, want %v", name, got, reported)
		}
	}
}
