package nilability

import (
	"strings"
	"testing"

	"golang.org/x/tools/go/ssa"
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

func silentDeferredLiteral() {
	var t *int
	defer func() {
		print(*t)
	}()
	x := 1
	t = &x
}

func silentGoLiteral() {
	var t *int
	go func() {
		print(*t)
	}()
}

func silentCalledTwice() {
	var t *int
	f := func() {
		print(*t)
	}
	f()
	x := 1
	t = &x
	f()
}

func silentInLoop(n int) {
	var t *int
	for range n {
		func() {
			print(*t)
		}()
		x := 1
		t = &x
	}
}

func silentLoopStoreAfter(n int) {
	var t *int
	for range n {
		func() {
			print(*t)
		}()
		x := 1
		t = &x
	}
	func() {
		print(*t)
	}()
}

func silentStoreThroughAlias() {
	var t *int
	p := &t
	x := 1
	*p = &x
	func() {
		print(*t)
	}()
}

func silentWriteInsideLiteral(change func()) {
	var t *int
	func() {
		t = nil
		change()
		print(*t)
	}()
}

func silentStoreThroughPointer(p **int) {
	var t *int
	func() {
		*p = nil
		print(*t)
	}()
}

func silentNestedStore() {
	var t *int
	func() {
		x := 1
		t = &x
		func() {
			print(*t)
		}()
	}()
}

func reportedNestedLocalStores() {
	var t *int
	func() {
		x := 1
		y := &x
		print(*y)
		func() {
			print(*t)
		}()
	}()
}

func reportedAfterPrint() {
	var t *int
	println("start")
	func() {
		print(*t)
	}()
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
	for _, mode := range []ssa.BuilderMode{ssa.SanityCheckFunctions, ssa.GlobalDebug} {
		testCapturedVariables(t, buildTestPackageMode(t, testPrelude + closureProbes, mode))
	}
}

func testCapturedVariables(t *testing.T, pkg *ssa.Package) {
	t.Helper()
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
	const probes = 20
	if checked != probes {
		t.Errorf("checked %d probes, want %d", checked, probes)
	}
}
