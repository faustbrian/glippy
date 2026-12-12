package nilability

import (
	"go/types"
	"testing"
)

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

func newProvider() (*T, error) { if c { return nil, errFailed }; return &T{}, nil }

type failed struct{}

func (failed) Error() string { return "" }

var errFailed error = failed{}

func silentCorrelatedResults(enabled bool) (int, error) {
	var provider, base *T
	if enabled {
		var err error
		provider, err = newProvider()
		if err != nil {
			return 0, err
		}
		base, err = newProvider()
		if err != nil {
			return 0, err
		}
	}
	if provider != nil {
		return base.f, nil
	}
	return 0, nil
}

func silentCorrelatedAcrossMerges(c, d bool) int {
	var provider, base *T
	if c {
		provider = &T{}
		base = &T{}
	}
	s := 0
	if d {
		s++
	}
	if provider != nil {
		return base.f + s
	}
	return s
}

func reportedIndependentAcrossMerges(c, d, e bool) int {
	var provider, base *T
	if c {
		provider = &T{}
	}
	if d {
		base = &T{}
	}
	s := 0
	if e {
		s++
	}
	if provider != nil {
		return base.f + s
	}
	return s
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
			"silentCorrelatedResults": false,
			"silentCorrelatedAcrossMerges": false,
			"reportedIndependentAcrossMerges": true,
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

// TestCorrelatedMergeUnsureFacts checks that a fact an assumption gave,
// which may not hold, rules out no edge into a merge: a failed assertion
// continues, so the value it narrowed may still be nil.
func TestCorrelatedMergeUnsureFacts(t *testing.T) {
	body := `
func assertNotNil(v any) bool { return v != nil }

func assertTrue(v bool) bool { return v }

func reportedPhiAfterAssumedBool(c bool) int {
	var p *T
	if c {
		p = &T{}
	}
	assertTrue(c)
	return p.f
}

func reportedEdgeAssumedBool(c, d bool) int {
	var p *T
	if c {
		assertTrue(!d)
	} else {
		p = &T{}
	}
	if d {
		return p.f
	}
	return 0
}

func silentAfterRestatedBool(c, d bool) int {
	var p *T
	if c {
		p = &T{}
	}
	n := 0
	if d {
		n = 1
	}
	if c {
		assertTrue(c)
		return p.f + n
	}
	return 0
}

func assertNilPointer(p *T) bool { return p == nil }

func silentRestatedGenuineNil(a, b *T) int {
	var x *T
	if a == nil {
		if b == nil {
			return 0
		}
		assertNilPointer(a)
	} else {
		x = &T{}
	}
	if a != nil {
		return x.f
	}
	return 0
}

func silentRestatedGenuineNonNil(a, b *T) int {
	var x *T
	if a != nil {
		if b == nil {
			return 0
		}
		assertNotNil(a)
	} else {
		x = &T{}
	}
	if a == nil {
		return x.f
	}
	return 0
}

// A genuine non-nil fact after an assumed nil is sure, so the merge's
// p == nil edge is ruled out and q is non-nil (DEVELOP-7369).
func silentGenuineNonNilAfterAssumedNil(p *T) int {
	var q *T
	if p == nil {
	} else {
		q = &T{}
	}
	assertNilPointer(p)
	if p != nil {
		return q.f
	}
	return 0
}

func reportedFlagAfterAssumedBool(c bool) int {
	var ok bool
	var p *T
	if c {
		p = &T{}
		ok = true
	}
	assertTrue(ok)
	return p.f
}

func reportedAfterAssertedEdge(p *T, c bool) int {
	var q *T
	if c {
		assertNotNil(p)
	} else {
		q = &T{}
	}
	if p == nil {
		return q.f
	}
	return 0
}

func reportedLoopCarriedPhi(ks []int) int {
	var prev, base *T
	s := 0
	for _, k := range ks {
		if prev != nil {
			s += base.f
		}
		prev = &T{}
		if k > 0 {
			base = &T{}
		} else {
			base = nil
		}
	}
	return s
}

func silentSwitchGuardInBool(k int, p *T) int {
	var guard bool
	switch k {
	case 1, 2:
		guard = p != nil
	}
	if guard {
		return p.f
	}
	return 0
}
func callSwitch() int { return silentSwitchGuardInBool(1, nil) }
`
	solved, pkg := solveTest(
		t,
		body,
		Config{
			Declared: func(function *types.Func) (Declared, bool) {
				switch function.Name() {
				case "assertNotNil":
					return Declared{
						TrueOnlyIf: []Condition{
							{Param: 0, Holds: ConditionNonNil},
						},
						AssumesOnlyIf: []Condition{
							{Param: 0, Holds: ConditionNonNil},
						},
					}, true
				case "assertNilPointer":
					return Declared{
						AssumesOnlyIf: []Condition{
							{Param: 0, Holds: ConditionNil},
						},
					}, true
				case "assertTrue":
					return Declared{
						TrueOnlyIf: []Condition{
							{Param: 0, Holds: ConditionTrue},
						},
						AssumesOnlyIf: []Condition{
							{Param: 0, Holds: ConditionTrue},
						},
					}, true
				}
				return Declared{}, false
			},
		},
	)
	for name, reported := range
		map[string]bool{
			"reportedAfterAssertedEdge": true,
			"reportedPhiAfterAssumedBool": true,
			"reportedFlagAfterAssumedBool": true,
			"reportedEdgeAssumedBool": true,
			"silentAfterRestatedBool": false,
			"silentRestatedGenuineNil": false,
			"silentRestatedGenuineNonNil": false,
			"silentGenuineNonNilAfterAssumedNil": false,
			"reportedLoopCarriedPhi": true,
			"callSwitch": false,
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
