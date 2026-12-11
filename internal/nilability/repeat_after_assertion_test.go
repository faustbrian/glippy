package nilability

import (
	"go/types"
	"strings"
	"testing"
)

// TestRepeatedReadAcrossAssertion covers a map read repeated after a call
// declared to write nothing, which cannot change the map between the two
// reads, and keys converted to an interface for a map keyed by any.
func TestRepeatedReadAcrossAssertion(t *testing.T) {
	body := `
func requireTrue(v bool) {}
func requireNotNil(v any, msgAndArgs ...any) {}
func writes(v bool) {}
var key *int

func silentOkAsserted(m map[int]*int, x int) int {
	_, ok := m[x]
	requireTrue(ok)
	return *m[x]
}

func silentValueAsserted(m map[int]*int, x int) int {
	requireNotNil(m[x])
	return *m[x]
}

func silentValueAssertedWithMessage(m map[int]*int, x, y int) int {
	requireNotNil(m[x], "missing %d", y)
	return *m[x]
}

func reportedAfterGlobalStore(m map[int]*int, x int) int {
	_, ok := m[x]
	requireTrue(ok)
	key = nil
	return *m[x]
}

func reportedAfterWritingCall(m map[int]*int, x int) int {
	_, ok := m[x]
	writes(ok)
	return *m[x]
}

func silentInterfaceKey(m map[any]*int, x *int) int {
	if _, ok := m[x]; !ok {
		return 0
	}
	return *m[x]
}

func reportedInterfaceKeyOther(m map[any]*int, x, y *int) int {
	if _, ok := m[x]; !ok {
		return 0
	}
	return *m[y]
}

func reportedInterfaceKeyNaN(m map[any]*int, x float64) int {
	if _, ok := m[x]; !ok {
		return 0
	}
	return *m[x]
}

func reportedInterfaceKeyNaNWritten(m map[any]*int, x float64) int {
	v := 1
	m[x] = &v
	return *m[x]
}

type checker interface{ check(bool) }

func reportedAssertionThroughInterface(m map[int]*int, x int, c checker) int {
	_, ok := m[x]
	c.check(ok)
	return *m[x]
}

func silentInterfaceKeyLoaded(m map[any]*int) int {
	if _, ok := m[key]; !ok {
		return 0
	}
	return *m[key]
}

func reportedInterfaceKeyReloaded(m map[any]*int, other *int) int {
	if _, ok := m[key]; !ok {
		return 0
	}
	key = other
	return *m[key]
}
`
	solved, pkg := solveTest(
		t,
		body,
		Config{
			Declared: func(function *types.Func) (Declared, bool) {
				switch function.Name() {
				case "requireTrue", "check":
					return Declared{
						WritesNothing: true,
						ReturnsOnlyIf: []Condition{
							{Param: 0, Holds: ConditionTrue},
						},
					}, true
				case "requireNotNil":
					return Declared{
						WritesNothing: true,
						ReturnsOnlyIf: []Condition{
							{Param: 0, Holds: ConditionNonNil},
						},
					}, true
				case "writes":
					return Declared{
						ReturnsOnlyIf: []Condition{
							{Param: 0, Holds: ConditionTrue},
						},
					}, true
				}
				return Declared{}, false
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
	if checked != 12 {
		t.Errorf("checked %d probes, want 12", checked)
	}
}
