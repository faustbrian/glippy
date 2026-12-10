package nilability

import (
	"go/types"
	"strings"
	"testing"
)

const deepParamProbes = `
func deepUseAll(s []*int) {
	for _, v := range s {
		_ = *v
	}
}

func deepUseChecked(s []*int) {
	for _, v := range s {
		if v != nil {
			_ = *v
		}
	}
}

func deepUseVariadic(s ...*int) {
	for _, v := range s {
		_ = *v
	}
}

func deepPassOn(s []*int) {
	deepUseAll(s)
}

func deepMapGet(m map[int]*int) {
	if v, ok := m[0]; ok {
		_ = *v
	}
}

func reportedElementsPassed() {
	s := make([]*int, 1)
	s[0] = nil
	deepUseAll(s)
}

func reportedElementsPassedOn() {
	s := make([]*int, 1)
	s[0] = nil
	deepPassOn(s)
}

func reportedVariadicNil() {
	deepUseVariadic(nil)
}

func silentElementsSet(x *int) {
	s := make([]*int, 1)
	s[0] = x
	deepUseAll(s)
}

func silentElementsChecked() {
	s := make([]*int, 1)
	s[0] = nil
	deepUseChecked(s)
}

func silentElementsUnknown(s []*int) {
	deepUseAll(s)
}

func silentMapCommaOk() {
	m := map[int]*int{}
	m[0] = nil
	deepMapGet(m)
}
`

func TestDeepParameterElements(t *testing.T) {
	solved, pkg := solveTest(t, deepParamProbes, Config{})
	demands := func(name string) Demands {
		summary, _ := solved.Summary(pkg.Func(name).Object().(*types.Func))
		return summary.Param(0).Demands
	}
	for _, name := range []string{"deepUseAll", "deepUseVariadic", "deepPassOn"} {
		if !demands(name).Has(SinkElements) {
			t.Errorf("%s does not demand its parameter's elements", name)
		}
	}
	for _, name := range []string{"deepUseChecked", "deepMapGet"} {
		if demands(name) != 0 {
			t.Errorf("%s demands %v", name, demands(name))
		}
	}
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
			if len(sinks) != 1 || sinks[0].Kind != SinkElements {
				t.Errorf(
					"%s: %v, want one passed-elements finding",
					name,
					sinkLabels(sinks),
				)
			}
		}
	}
	const probes = 7
	if checked != probes {
		t.Errorf("checked %d probes, want %d", checked, probes)
	}
}
