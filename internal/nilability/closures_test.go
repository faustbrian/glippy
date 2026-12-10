package nilability

import (
	"strings"
	"testing"
)

const closureProbes = `
func reportedUnassignedCapture() {
	var t *int
	func() {
		print(*t)
	}()
}

func reportedNilCapture() {
	x := 1
	t := &x
	t = nil
	func() {
		print(*t)
	}()
}

func reportedStoreInLiteral() {
	x := 1
	t := &x
	func() {
		t = nil
		print(*t)
	}()
}

func reportedNested() {
	var t *int
	func() {
		func() {
			print(*t)
		}()
	}()
}

func silentAssignedCapture() {
	x := 1
	var t *int
	t = &x
	func() {
		print(*t)
	}()
}

func silentCheckedInLiteral() {
	var t *int
	func() {
		if t != nil {
			print(*t)
		}
	}()
}

func silentCallBetween(change func()) {
	var t *int
	change()
	func() {
		print(*t)
	}()
}

func silentCalledLater() {
	var t *int
	f := func() {
		print(*t)
	}
	x := 1
	t = &x
	f()
}

func silentCallInLiteral(change func()) {
	var t *int
	func() {
		change()
		print(*t)
	}()
}
`

func TestCapturedVariables(t *testing.T) {
	pkg := buildTestPackage(t, testPrelude + closureProbes)
	checked := 0
	for name := range pkg.Members {
		function := pkg.Func(name)
		if function == nil {
			continue
		}
		var sinks []Sink
		for _, literal := range function.AnonFuncs {
			sinks = append(sinks, Analyze(literal, testResolver{}).Sinks()...)
			for _, nested := range literal.AnonFuncs {
				sinks = append(sinks, Analyze(nested, testResolver{}).Sinks()...)
			}
		}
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
	const probes = 9
	if checked != probes {
		t.Errorf("checked %d probes, want %d", checked, probes)
	}
}
