package nilability

import (
	"strings"
	"testing"
)

// TestArrayCopies covers a whole array copied into another, as `b = a`
// does: the copy holds the source's elements as they were at the copy.
func TestArrayCopies(t *testing.T) {
	solved, pkg := solveTest(
		t,
		`
var cond bool

func reportedCopiedNil(a [2]*int) int {
	a[1] = nil
	var b [2]*int
	b = a
	return *b[1]
}

func silentCopiedSet() int {
	var a [2]*int
	a[0] = new(int)
	a[1] = new(int)
	var b [2]*int
	b = a
	return *b[1]
}

func reportedThroughTwoCopies() int {
	var a, b, c [2]*int
	a[1] = nil
	b = a
	c = b
	return *c[1]
}

func silentSwapLoop() int {
	var a, b [2]*int
	a[0], b[0] = new(int), new(int)
	for cond {
		a, b = b, a
	}
	return *a[0]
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
			if len(sinks) != 1 || sinks[0].Kind != SinkLoad {
				t.Errorf("%s: %v, want one dereference", name, sinkLabels(sinks))
			}
		}
	}
	if checked != 4 {
		t.Errorf("checked %d probes, want 4", checked)
	}
}
