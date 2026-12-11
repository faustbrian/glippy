package nilability

import (
	"strings"
	"testing"
)

// TestZeroFieldThroughPhi covers a field read through a Phi of a local
// allocation, as a loop walking a list from it does: the field may still
// be zero where some path brings the allocation there with nothing that
// could set the field on the way.
func TestZeroFieldThroughPhi(t *testing.T) {
	solved, pkg := solveTest(
		t,
		`
type A struct{ f *A }
var cond bool
var sink *A
func more() bool { return cond }
func getA() *A { return &A{} }

func reportedWalk() {
	a := &A{}
	for cond {
		a = a.f
	}
}

func reportedAfterSettingLoop() {
	a := &A{}
	for more() {
		a.f = getA()
		a = a.f
	}
	for more() {
		a = a.f
	}
}

func silentSetFirst() {
	a := &A{}
	a.f = &A{}
	b := a
	if cond {
		b = &A{f: &A{}}
	}
	_ = b.f.f
}

func silentOtherRoute(other *A) {
	a := &A{}
	a.f = &A{}
	p := other
	if cond {
		p = a
	}
	_ = p.f.f
}

func silentEscaped() {
	a := &A{}
	p := a
	if cond {
		p = getA()
	}
	sink = p
	more()
	_ = p.f.f
}
`,
		Config{},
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
	if checked != 5 {
		t.Errorf("checked %d probes, want 5", checked)
	}
}
