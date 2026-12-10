package nilability

import (
	"strings"
	"testing"
)

const devirtualizeProbes = `
type Getter interface {
	get() *T
	use(x *T) int
}

type empty struct{}

func (empty) get() *T { return nil }

func (empty) use(x *T) int { return x.f }

type full struct{}

func (full) get() *T { return &T{} }

func (full) use(x *T) int {
	if x == nil {
		return 0
	}
	return x.f
}

func reportedDevirtualizedResult() int {
	var getter Getter = empty{}
	return getter.get().f
}

func reportedDevirtualizedArgument() int {
	var getter Getter = &empty{}
	return getter.use(nil)
}

func silentGuardedArgument() int {
	var getter Getter = full{}
	return getter.use(nil) + getter.get().f
}

func silentOpaqueInterface(getter Getter) int {
	return getter.get().f
}
`

func TestDevirtualizedInterfaceCalls(t *testing.T) {
	solved, pkg := solveTest(t, devirtualizeProbes, Config{})
	checked := 0
	for name := range pkg.Members {
		function := pkg.Func(name)
		if function == nil {
			continue
		}
		sinks := solved.Function(function).Sinks()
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
	if checked != 4 {
		t.Errorf("checked %d probes, want 4", checked)
	}
}
