package nilability

import (
	"go/types"
	"strings"
	"testing"
)

// TestComparisonConditions covers the compared conditions testify's Equal,
// NotEqual, ordering, Len and NotEmpty assertions declare, and gotest.tools'
// passing comparison: each silent probe
// uses a value its assertion settles, and each reported probe one it does
// not.
func TestComparisonConditions(t *testing.T) {
	body := `
type failure struct{}
func (failure) Error() string { return "" }
func fetch(fail bool) (*T, error) {
	if fail {
		return nil, failure{}
	}
	return &T{}, nil
}
func maybe() *T { return nil }
func maybeErr() error { return nil }
func maybeMap() map[int]int { return nil }
func requireEqual(expected, actual any) {}
func requireNotEqual(expected, actual any) {}
func requireGreater(e1, e2 any) {}
func requireAtLeast(e1, e2 any) {}
func requireLen(object any, length int) {}
func requireNonEmpty(object any) {}
func requirePasses(comparison any) {}

func silentEqualNil() int { x, err := fetch(true); requireEqual(nil, err); return x.f }
func silentEqualNilSwapped() int { x, err := fetch(true); requireEqual(err, nil); return x.f }
func reportedEqualOther() int { x, err := fetch(true); requireEqual(err, err); return x.f }
func silentNotEqualInterface() string { err := maybeErr(); requireNotEqual(nil, err); return err.Error() }
func reportedNotEqualPointer() int { p := maybe(); requireNotEqual(nil, p); return p.f }
func silentGreaterLen() int { m := maybeMap(); requireGreater(len(m), 0); m[0] = 1; return 0 }
func reportedGreaterBelowZero() int { m := maybeMap(); requireGreater(len(m), -1); m[0] = 1; return 0 }
func silentAtLeastLen() int { m := maybeMap(); requireAtLeast(len(m), 1); m[0] = 1; return 0 }
func reportedAtLeastZero() int { m := maybeMap(); requireAtLeast(len(m), 0); m[0] = 1; return 0 }
func silentLen() int { m := maybeMap(); requireLen(m, 2); m[0] = 1; return 0 }
func reportedLenZero() int { m := maybeMap(); requireLen(m, 0); m[0] = 1; return 0 }
func silentNonEmptyBool(m map[int]*T) int { v, ok := m[0]; requireNonEmpty(ok); return v.f }
func silentNonEmptyPointer() int { p := maybe(); requireNonEmpty(p); return p.f }
func reportedNonEmptyOther(m map[int]*T) int { v, ok := m[0]; requireNonEmpty(!ok); return v.f }
func silentPassesBool() int { p := maybe(); requirePasses(p != nil); return p.f }
func silentPassesError() int { x, err := fetch(true); requirePasses(err); return x.f }
func reportedPassesPointer() int { p := maybe(); requirePasses(p); return p.f }
func reportedPassesFalse() int { p := maybe(); requirePasses(p == nil); return p.f }
func reportedLenArrayPointer() { var p *[2]int; requireLen(p, 2); p[0] = 1 }
`
	compared := func(state ConditionState, param, other int) Declared {
		return Declared{
			ReturnsOnlyIf: []Condition{{Param: param, Holds: state, Other: other}},
		}
	}
	declared := map[string]Declared{
		"requireEqual": compared(ConditionEqual, 0, 1),
		"requireNotEqual": compared(ConditionNotEqual, 0, 1),
		"requireGreater": compared(ConditionGreater, 0, 1),
		"requireAtLeast": compared(ConditionAtLeast, 0, 1),
		"requireLen": compared(ConditionLength, 0, 1),
		"requireNonEmpty": {
			ReturnsOnlyIf: []Condition{{Param: 0, Holds: ConditionNonEmpty}},
		},
		"requirePasses": {ReturnsOnlyIf: []Condition{{Param: 0, Holds: ConditionPasses}}},
	}
	solved, pkg := solveTest(
		t,
		body,
		Config{
			Declared: func(function *types.Func) (Declared, bool) {
				entry, found := declared[function.Name()]
				return entry, found
			},
		},
	)
	checked := 0
	for name := range pkg.Members {
		function := pkg.Func(name)
		if function == nil {
			continue
		}
		sinks := Analyze(function, solved).Sinks()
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
	if checked != 19 {
		t.Errorf("checked %d probes, want 19", checked)
	}
}
