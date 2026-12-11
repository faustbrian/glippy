package nilability

import (
	"strings"
	"testing"
)

// TestInvokeValueReceiver covers a method called through an interface that
// holds a pointer: a value-receiver method dereferences the pointer, so a
// nil one is reported, while a pointer-receiver method receives it as is.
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
