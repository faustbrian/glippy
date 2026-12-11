package nilability

import (
	"go/types"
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

func keep(*A) {}

func silentEscaped() {
	a := &A{}
	p := a
	if cond {
		p = getA()
	}
	keep(p)
	more()
	_ = p.f.f
}

func silentPrepend(other *A) {
	p := other
	for cond {
		a := &A{}
		_ = p.f.f
		a.f = &A{}
		p = a
	}
}

func fatal() {}

var cond2 bool

func silentAfterNoReturn(other *A) {
	p := other
	if cond {
		fatal()
		p = &A{}
	}
	_ = p.f.f
}

func silentInCutOffBlock(other *A) {
	p := other
	if cond {
		fatal()
		if cond2 {
			println()
		}
		p = &A{}
	}
	_ = p.f.f
}

func silentWriteThroughAlias(b *A) {
	a := &A{}
	p := a
	if cond {
		p = b
	}
	p.f = &A{}
	_ = a.f.f
}

func reportedAliasRead(b *A) {
	a := &A{}
	p := a
	if cond {
		p = b
	}
	_ = p.f
	more()
	_ = a.f.f
}
`,
		Config{
			Declared: func(function *types.Func) (Declared, bool) {
				return Declared{NoReturn: true}, function.Name() == "fatal"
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
			if len(sinks) != 1 || sinks[0].Kind != SinkFieldAddr {
				t.Errorf("%s: %v, want one field access", name, sinkLabels(sinks))
			}
		}
	}
	if checked != 10 {
		t.Errorf("checked %d probes, want 10", checked)
	}
}
