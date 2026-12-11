package nilability

import (
	"strings"
	"testing"
)

// TestNestedArrayCopies covers arrays nested in another, as a [2][2]*int:
// an element store into a nested array is one of the outer collection's,
// and a whole copy of the outer array brings the nested elements along.
func TestNestedArrayCopies(t *testing.T) {
	solved, pkg := solveTest(
		t,
		`
var grid [2][2]*int

func reportedNestedNil() int {
	var a [2][2]*int
	a[0][0] = nil
	return *a[1][1]
}

func silentNestedSet() int {
	var a [2][2]*int
	a[0][0], a[0][1] = new(int), new(int)
	a[1][0], a[1][1] = new(int), new(int)
	return *a[1][1]
}

func reportedCopiedIntoGlobal() int {
	var a [2][2]*int
	a[0][0] = nil
	grid = a
	return *grid[0][0]
}

func silentCopiedSetIntoGlobal() int {
	var a [2][2]*int
	a[0][0], a[0][1] = new(int), new(int)
	a[1][0], a[1][1] = new(int), new(int)
	grid = a
	return *grid[0][0]
}

func reportedLocalCopy() int {
	var a, b [2][2]*int
	a[1][0] = nil
	b = a
	return *b[1][0]
}

func silentCopiedBeforeNil() int {
	var a, b [2][2]*int
	a[0][0], a[0][1] = new(int), new(int)
	a[1][0], a[1][1] = new(int), new(int)
	b = a
	a[0][0] = nil
	return *b[0][0]
}

func reportedThreeLevels() int {
	var a, b [2][2][2]*int
	a[1][1][1] = nil
	b = a
	return *b[0][1][0]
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
	if checked != 7 {
		t.Errorf("checked %d probes, want 7", checked)
	}
}
