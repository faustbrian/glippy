package nilability

import (
	"go/types"
	"testing"

	"golang.org/x/tools/go/ssa"
)

// TestLoopStoreGuards checks that a value a loop-carried store put in a
// global, field or lazily initialized map entry keeps no guard from an
// earlier iteration, and that the read's checks of a stored value a later
// iteration defines again do not refine it: the value in this iteration
// says nothing about the stored one (DEVELOP-7340, DEVELOP-7351).
func TestLoopStoreGuards(t *testing.T) {
	body := `
var g *T

type box struct{ p *T }

func reset() { g = &T{} }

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

func reportedGlobalCheckedBeforeStore(m map[int]*T, ks []int) int {
	g = &T{}
	s := 0
	for _, k := range ks {
		v, ok := m[k]
		if g == nil {
			s--
		}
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

func silentResetAndReadBeforeStore(m map[int]*T, ks []int) int {
	s := 0
	for _, k := range ks {
		v, ok := m[k]
		g = &T{}
		s += g.f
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

func silentFieldResetAfterStore(b *box, m map[int]*T, ks []int) int {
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
		b.p = &T{}
	}
	return s
}

func silentLazyMapResetAfterStore(lazy, m map[int]*T, ks []int) int {
	if _, found := lazy[0]; !found {
		lazy[0] = &T{}
	}
	s := 0
	for _, k := range ks {
		v, ok := m[k]
		if ok {
			s += lazy[0].f
		}
		if k > 0 {
			var x *T
			if ok {
				x = v
			}
			lazy[0] = x
		}
		lazy[0] = &T{}
	}
	return s
}

func silentGlobalResetByCallAfterRead(m map[int]*T, ks []int) int {
	s := 0
	for _, k := range ks {
		v, ok := m[k]
		if g == nil {
			s--
		}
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
		reset()
	}
	return s
}

func resetBox(b *box) { b.p = &T{} }

func silentFieldResetByCallInNestedLoop(b *box, m map[int]*T, kss [][]int) int {
	b.p = &T{}
	s := 0
	for _, ks := range kss {
		v, ok := m[len(ks)]
		resetBox(b)
		if b.p == nil {
			s--
		}
		for _, k := range ks {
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
	}
	return s
}

func reportedFieldStoredInEarlierOuterIteration(b *box, m map[int]*T, kss [][]int) int {
	b.p = &T{}
	s := 0
	for _, ks := range kss {
		v, ok := m[len(ks)]
		if b.p == nil {
			s--
		}
		for _, k := range ks {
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
	}
	return s
}

func reportedReadBeforeGuardForwarded(m map[int]*T, ks []int) int {
	g = &T{}
	s := 0
	for _, k := range ks {
		if g == nil {
			s--
		}
		v, ok := m[k]
		if ok {
			s += g.f
		}
		var x *T
		if ok {
			x = v
		}
		g = x
	}
	return s
}

func silentGuardBeforeConditionalStore(m map[int]*T, k int, c bool) int {
	g = &T{}
	v, ok := m[k]
	var x *T
	if ok {
		x = v
	}
	if c {
		g = x
	}
	if ok {
		return g.f
	}
	return 0
}

func reportedFieldReadBeforeGuardForwarded(b *box, m map[int]*T, ks []int) int {
	b.p = &T{}
	s := 0
	for _, k := range ks {
		if b.p == nil {
			s--
		}
		v, ok := m[k]
		if ok {
			s += b.p.f
		}
		var x *T
		if ok {
			x = v
		}
		b.p = x
	}
	return s
}

func reportedLazyMapReadBeforeGuardForwarded(lazy, m map[int]*T, ks []int) int {
	if _, found := lazy[0]; !found {
		lazy[0] = &T{}
	}
	s := 0
	for _, k := range ks {
		if lazy[0] == nil {
			s--
		}
		v, ok := m[k]
		if ok {
			s += lazy[0].f
		}
		var x *T
		if ok {
			x = v
		}
		lazy[0] = x
	}
	return s
}

func reportedAheadStoreCheckedInLaterIteration(ks []int, y *T) int {
	g = &T{}
	s := 0
	for _, k := range ks {
		x := y
		if k > 7 {
			x = nil
		}
		if k > 5 {
			g = x
		}
		if x != nil {
			s += g.f
		}
	}
	return s
}

func silentAheadStoreOfValueFromBeforeLoop(ks []int, x *T) int {
	g = &T{}
	s := 0
	for _, k := range ks {
		if k > 5 {
			g = x
		}
		if x != nil {
			s += g.f
		}
	}
	return s
}

var h *T

func silentAheadStoreOfForwardedGlobal(ks []int) int {
	var v *T
	if len(ks) > 3 {
		v = &T{}
	}
	h = v
	g = &T{}
	s := 0
	for _, k := range ks {
		x := h
		if k > 5 {
			g = x
		}
		if x != nil {
			s += g.f
		}
	}
	return s
}

func silentAheadStoreOfInstructionFromBeforeLoop(ks []int) int {
	var x *T
	if len(ks) > 3 {
		x = &T{}
	}
	g = &T{}
	s := 0
	for _, k := range ks {
		if k > 5 {
			g = x
		}
		if x != nil {
			s += g.f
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
			"reportedGlobalCheckedBeforeStore": true,
			"silentGuardDefinedBeforeLoop": false,
			"reportedReadBeforeGuardForwarded": true,
			"silentGuardBeforeConditionalStore": false,
			"reportedFieldReadBeforeGuardForwarded": true,
			"reportedLazyMapReadBeforeGuardForwarded": true,
			"reportedAheadStoreCheckedInLaterIteration": true,
			"silentAheadStoreOfValueFromBeforeLoop": false,
			"silentAheadStoreOfForwardedGlobal": false,
			"silentAheadStoreOfInstructionFromBeforeLoop": false,
			"silentGlobalResetByCallAfterRead": false,
			"silentFieldResetByCallInNestedLoop": false,
			"reportedFieldStoredInEarlierOuterIteration": true,
			"silentFieldResetAfterStore": false,
			"silentLazyMapResetAfterStore": false,
			"silentResetAndReadBeforeStore": false,
			"reportedLazyMapStoredInEarlierIteration": true,
			"silentLazyMapGuardDefinedBeforeLoop": false,
			"silentResetEachIteration": false,
			"silentResetInOuterLoop": false,
		} {
		function := pkg.Func(name)
		if function == nil {
			t.Fatalf("no function %s", name)
		}
		sinks := solved.Function(function).Sinks()
		if !reported {
			if len(sinks) > 0 {
				t.Errorf("%s reports %d sinks, want none", name, len(sinks))
			}
			continue
		}
		// The one finding is the read of field f through the stored value.
		if len(sinks) != 1 {
			t.Errorf("%s reports %d sinks, want 1", name, len(sinks))
			continue
		}
		address, isField := sinks[0].Instr.(*ssa.FieldAddr)
		if !isField || fieldName(address) != "f" {
			t.Errorf("%s reports at %v, want the read of f", name, sinks[0].Instr)
		}
	}
}

// fieldName names the field a field address selects.
func fieldName(address *ssa.FieldAddr) string {
	pointer := address.X.Type().Underlying().(*types.Pointer)
	return pointer.Elem().Underlying().(*types.Struct).Field(address.Field).Name()
}
