package nilability

import "testing"

// TestGlobalWritesThroughOwnAddress checks that a store into a field or
// element of a struct or array global, made through the global's own
// address, changes the value a later load of the whole global reads
// (DEVELOP-7341).
func TestGlobalWritesThroughOwnAddress(t *testing.T) {
	body := `
type S struct{ p *T }

var s S
var arr [2]*T
var g *T

func reportedStructGlobalFieldCleared() int {
	s = S{p: &T{}}
	s.p = nil
	v := s
	return v.p.f
}

func reportedArrayGlobalElementCleared() int {
	arr = [2]*T{&T{}, &T{}}
	arr[0] = nil
	v := arr
	return v[0].f
}

func clearGlobal() { g = nil }

func silentPointerGlobalKeptAcrossPointeeWrite(h *T) int {
	g = &T{}
	h.f = 1
	v := g
	return v.f
}
`
	solved, pkg := solveTest(t, body, Config{})
	for name, reported := range
		map[string]bool{
			"reportedStructGlobalFieldCleared": true,
			"reportedArrayGlobalElementCleared": true,
			"silentPointerGlobalKeptAcrossPointeeWrite": false,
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
