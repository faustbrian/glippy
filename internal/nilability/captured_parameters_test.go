package nilability

import (
	"testing"

	"golang.org/x/tools/go/ssa"
)

// TestCapturedParameterDemands covers a literal that dereferences a
// parameter it captures: the enclosing function demands the parameter
// non-nil, so a caller passing nil is reported at the call.
func TestCapturedParameterDemands(t *testing.T) {
	for _, mode := range []ssa.BuilderMode{ssa.SanityCheckFunctions, ssa.GlobalDebug} {
		pkg := buildTestPackageMode(t, testPrelude + capturedParameterProbes, mode)
		testCapturedParameterDemands(t, NewPackage(pkg, Config{}), pkg)
	}
}

const capturedParameterProbes = `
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

func guardedAfterCall(p *int) component {
	println("x")
	if p == nil {
		return nil
	}
	return component(func() int { return *p })
}

func guardedAfterOpaqueCall(p *int, check func() error) component {
	if check() != nil {
		return nil
	}
	if p == nil {
		return nil
	}
	return component(func() int { return *p })
}

func isNil(p *int) bool { return p == nil }

func checkedByHelper(p *int) component {
	return component(func() int {
		if isNil(p) {
			return 0
		}
		return *p
	})
}

func isNilAny(v any) bool { return v == nil }

type user struct{ email *int }

func (u *user) name() string { return "" }

func card(u *user) component {
	return component(func() int {
		print(u.name())
		return *u.email
	})
}

func checkedByConvertingHelper(p *int) component {
	return component(func() int {
		if isNilAny(p) {
			return 0
		}
		return *p
	})
}

func writtenInSibling(p *int) component {
	ensure := func() {
		if p == nil {
			p = new(int)
		}
	}
	return component(func() int {
		ensure()
		return *p
	})
}

func helperBeforeGuard(p *int) int {
	get := func() int { return *p }
	if p == nil {
		return 0
	}
	return get()
}

type box struct{ n int }

func fieldAccess(b *box) component {
	return component(func() int { return b.n })
}

func callNil() int { return deref(nil)() }
`

func testCapturedParameterDemands(t *testing.T, solved *Package, pkg *ssa.Package) {
	t.Helper()
	if !summaryOf(t, solved, pkg, "deref").Params[0].Demands.Has(SinkLoad) {
		t.Error("deref: a captured, dereferenced parameter gets no demand")
	}
	if !summaryOf(t, solved, pkg, "card").Params[0].Demands.Has(SinkFieldAddr) {
		t.Error("card: a method call beside a field read drops the demand")
	}
	if !summaryOf(t, solved, pkg, "fieldAccess").Params[0].Demands.Has(SinkFieldAddr) {
		t.Error("fieldAccess: no field-access demand")
	}
	for _, name := range
		[]string{
			"checked",
			"reassigned",
			"writtenInLiteral",
			"guardedAfterCall",
			"guardedAfterOpaqueCall",
			"checkedByHelper",
			"checkedByConvertingHelper",
			"writtenInSibling",
			"helperBeforeGuard",
		} {
		if demands := summaryOf(t, solved, pkg, name).Params[0].Demands; demands != 0 {
			t.Errorf("%s: demands %v", name, demands)
		}
	}
	if sinks := Analyze(pkg.Func("callNil"), solved).Sinks();
		len(sinks) != 1 || sinks[0].Kind != SinkDemandedParam {
		t.Errorf("callNil: %v, want the nil passed to deref", sinkLabels(sinks))
	}
}
