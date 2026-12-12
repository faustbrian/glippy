package nilability

import "testing"

// TestLoopStoreGuards checks that a value a loop-carried store put in a
// global, field or lazily initialized map entry keeps no guard from an earlier iteration: the guard's
// value in this iteration says nothing about the stored one (DEVELOP-7340).
func TestLoopStoreGuards(t *testing.T) {
	body := `
var g *T

type box struct{ p *T }

func reportedGlobalStoredInEarlierIteration(m map[int]*T, ks []int) int {
	g = &T{}
	s := 0
	for _, k := range ks {
		v, ok := m[k]
		if k > 0 {
			var x *T
			if ok {
				x = v
			}
			g = x
		}
		if ok {
			s += g.f
		}
	}
	return s
}

func reportedFieldStoredInEarlierIteration(b *box, m map[int]*T, ks []int) int {
	b.p = &T{}
	s := 0
	for _, k := range ks {
		v, ok := m[k]
		if ok {
			s += b.p.f
		}
		if k > 0 {
			var x *T
			if ok {
				x = v
			}
			b.p = x
		}
	}
	return s
}

func silentGuardDefinedBeforeLoop(m map[int]*T, ks []int) int {
	v, ok := m[0]
	g = &T{}
	s := 0
	for _, k := range ks {
		if k > 0 {
			var x *T
			if ok {
				x = v
			}
			g = x
		}
		if ok {
			s += g.f
		}
	}
	return s
}

func reportedLazyMapStoredInEarlierIteration(lazy, m map[int]*T, ks []int) int {
	if _, found := lazy[0]; !found {
		lazy[0] = &T{}
	}
	s := 0
	for _, k := range ks {
		v, ok := m[k]
		if k > 0 {
			var x *T
			if ok {
				x = v
			}
			lazy[0] = x
		}
		if ok {
			s += lazy[0].f
		}
	}
	return s
}

func silentLazyMapGuardDefinedBeforeLoop(lazy, m map[int]*T, ks []int) int {
	v, ok := m[0]
	if _, found := lazy[0]; !found {
		lazy[0] = &T{}
	}
	s := 0
	for _, k := range ks {
		if k > 0 {
			var x *T
			if ok {
				x = v
			}
			lazy[0] = x
		}
		if ok {
			s += lazy[0].f
		}
	}
	return s
}

func silentResetEachIteration(m map[int]*T, ks []int) int {
	s := 0
	for _, k := range ks {
		v, ok := m[k]
		g = &T{}
		if k > 0 {
			var x *T
			if ok {
				x = v
			}
			g = x
		}
		if ok {
			s += g.f
		}
	}
	return s
}

func silentResetInOuterLoop(m map[int]*T, ks [][]int) int {
	s := 0
	for _, inner := range ks {
		v, ok := m[len(inner)]
		g = &T{}
		for _, k := range inner {
			if k > 0 {
				var x *T
				if ok {
					x = v
				}
				g = x
			}
			if ok {
				s += g.f
			}
		}
	}
	return s
}
`
	solved, pkg := solveTest(t, body, Config{})
	for name, reported := range
		map[string]bool{
			"reportedGlobalStoredInEarlierIteration": true,
			"reportedFieldStoredInEarlierIteration": true,
			"silentGuardDefinedBeforeLoop": false,
			"reportedLazyMapStoredInEarlierIteration": true,
			"silentLazyMapGuardDefinedBeforeLoop": false,
			"silentResetEachIteration": false,
			"silentResetInOuterLoop": false,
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
