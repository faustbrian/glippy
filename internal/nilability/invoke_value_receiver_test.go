package nilability

import (
	"strings"
	"testing"
)

// TestInvokeValueReceiver covers a method called through an interface that
// holds a pointer: a value-receiver method, or any method promoted from an
// embedded field, dereferences the pointer, so a nil one is reported, while
// a pointer-receiver method declared on the pointee receives it as is.
func TestInvokeValueReceiver(t *testing.T) {
	solved, pkg := solveTest(
		t,
		`
type valueErr struct{}
func (valueErr) Error() string { return "" }
type pointerErr struct{}
func (*pointerErr) Error() string { return "" }
type holder struct{ err error }

func reportedNilPointerValueMethod() string {
	var p *valueErr
	var err error = p
	return err.Error()
}

func reportedThroughField(h *holder) string {
	var p *valueErr
	h.err = p
	return h.err.Error()
}

func silentNonNilPointer() string {
	var err error = &valueErr{}
	return err.Error()
}

func silentPointerReceiver() string {
	var p *pointerErr
	var err error = p
	return err.Error()
}

func reportedOnce() string {
	var p *valueErr
	var err error = p
	_ = err.Error()
	return err.Error()
}

func reportedTwiceAfterDefer() string {
	var p *valueErr
	var err error = p
	defer err.Error()
	return err.Error()
}

func reportedTwiceAfterGo() string {
	var p *valueErr
	var err error = p
	go err.Error()
	return err.Error()
}

func silentGuarded(p *valueErr) string {
	if p == nil {
		return ""
	}
	var err error = p
	return err.Error()
}

type outer struct{ valueErr }

// A promoted method reaches its embedded field through the outer pointer,
// so the call dereferences a nil one whatever the method's receiver kind
// (DEVELOP-7298).
func reportedPromoted() string {
	var p *outer
	var err error = p
	return err.Error()
}

type outerPointer struct{ pointerErr }

func reportedPromotedPointerReceiver() string {
	var p *outerPointer
	var err error = p
	return err.Error()
}

type outerEmbeddedPointer struct{ *pointerErr }

func reportedPromotedThroughEmbeddedPointer() string {
	var p *outerEmbeddedPointer
	var err error = p
	return err.Error()
}

type outerIface struct{ error }

func reportedPromotedFromInterface() string {
	var p *outerIface
	var err error = p
	return err.Error()
}

type deeper struct{ outerPointer }

func reportedPromotedTwoLevels() string {
	var p *deeper
	var err error = p
	return err.Error()
}

func reportedOncePromoted() string {
	var p *outer
	var err error = p
	_ = err.Error()
	return err.Error()
}

func parameterDemandPromoted(p *outer) string {
	var err error = p
	return err.Error()
}

func silentPromotedNonNil() string {
	var err error = &outer{}
	return err.Error()
}

func parameterDemand(p *valueErr) string {
	var err error = p
	return err.Error()
}

func reportedCaller() string {
	return parameterDemand(nil)
}

func silentValueInInterface() string {
	var err error = valueErr{}
	return err.Error()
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
		case strings.HasPrefix(name, "reportedTwice"):
			// The deferred or go call dereferences only when it runs, so
			// the call after it still reports.
			checked++
			if len(sinks) != 2 {
				t.Errorf("%s: %v, want two findings", name, sinkLabels(sinks))
			}
		case name == "reportedOnce" || name == "reportedOncePromoted":
			checked++
			if len(sinks) != 1 {
				t.Errorf("%s: %v, want one finding", name, sinkLabels(sinks))
			}
		case strings.HasPrefix(name, "reported"):
			checked++
			if len(sinks) == 0 {
				t.Errorf("%s reports nothing", name)
			}
			for _, sink := range sinks {
				if name != "reportedCaller" && sink.Kind != SinkLoad {
					t.Errorf("%s: sink kind %v, want a load", name, sink.Kind)
				}
			}
		}
	}
	if checked != 17 {
		t.Errorf("checked %d probes, want 17", checked)
	}
	if !summaryOf(t, solved, pkg, "parameterDemandPromoted").Params[0].Demands.Has(SinkLoad) {
		t.Error(
			"a parameter whose promoted method is called through an interface gets no demand",
		)
	}
	if !summaryOf(t, solved, pkg, "parameterDemand").Params[0].Demands.Has(SinkLoad) {
		t.Error("a parameter dereferenced through an interface call gets no demand")
	}
}
