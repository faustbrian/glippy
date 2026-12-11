package nilability

import "testing"

// TestCapturedParameterDemands covers a literal that dereferences a
// parameter it captures: the enclosing function demands the parameter
// non-nil, so a caller passing nil is reported at the call.
func TestCapturedParameterDemands(t *testing.T) {
	solved, pkg := solveTest(
		t,
		`
type component func() int

func deref(p *int) component {
	return component(func() int { return *p })
}

func checked(p *int) component {
	return component(func() int {
		if p == nil {
			return 0
		}
		return *p
	})
}

func reassigned(p *int) component {
	p = new(int)
	return component(func() int { return *p })
}

func writtenInLiteral(p *int) component {
	return component(func() int {
		p = new(int)
		return *p
	})
}

func callNil() int { return deref(nil)() }
`,
		Config{},
	)
	if !summaryOf(t, solved, pkg, "deref").Params[0].Demands.Has(SinkDemandedParam) {
		t.Error("deref: a captured, dereferenced parameter gets no demand")
	}
	for _, name := range []string{"checked", "reassigned", "writtenInLiteral"} {
		if demands := summaryOf(t, solved, pkg, name).Params[0].Demands; demands != 0 {
			t.Errorf("%s: demands %v", name, demands)
		}
	}
	if sinks := Analyze(pkg.Func("callNil"), solved).Sinks(); len(sinks) != 1 {
		t.Errorf("callNil: %v, want the nil passed to deref", sinkLabels(sinks))
	}
}
