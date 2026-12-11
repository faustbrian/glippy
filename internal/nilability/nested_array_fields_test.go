package nilability

import (
	"strings"
	"testing"
)

// TestNestedArrayFields covers an array field reached through a pointer
// read from a constant index, as `a[0].i[0]` is: each access names the
// same collection, so a nil stored through one is read through another.
func TestNestedArrayFields(t *testing.T) {
	solved, pkg := solveTest(
		t,
		`
type holder struct{ i [2]*int }

func reportedNestedNil(a [2]*holder) int {
	a[0] = &holder{}
	var x *int
	a[0].i[0] = x
	return *a[0].i[0]
}

func silentNestedSet(a [2]*holder) int {
	a[0] = &holder{}
	a[0].i[0] = new(int)
	return *a[0].i[0]
}

func silentOtherIndex(a [2]*holder) int {
	a[0], a[1] = &holder{}, &holder{}
	var x *int
	a[1].i[0] = x
	return *a[0].i[0]
}

func silentReassigned(a [2]*holder, h *holder) int {
	a[0] = &holder{}
	var x *int
	a[0].i[0] = x
	a[0] = h
	return *a[0].i[0]
}

func silentAliasWritten(a [2]*holder, h *holder) int {
	a[0] = h
	var x *int
	a[0].i[0] = x
	h.i[0] = new(int)
	return *a[0].i[0]
}

func silentOffsetSlice(s []*holder) int {
	t := s[1:]
	var x *int
	t[0].i[0] = x
	return *s[0].i[0]
}

func silentWholeArrayAssigned(a, b [2]*holder) int {
	a[0] = &holder{}
	var x *int
	a[0].i[0] = x
	a = b
	return *a[0].i[0]
}

func silentWholeArrayLiteral(a [2]*holder) int {
	a[0] = &holder{}
	var x *int
	a[0].i[0] = x
	a = [2]*holder{&holder{}, &holder{}}
	return *a[0].i[0]
}

func silentWholeArrayThroughPointer(a, b [2]*holder) int {
	p := &a
	a[0] = &holder{}
	var x *int
	a[0].i[0] = x
	*p = b
	return *a[0].i[0]
}

func reportedAppendToSlot() int {
	var a [2][]*int
	a[0] = make([]*int, 0)
	s := append(a[0], nil)
	return *s[0]
}

func reportedThroughPointerField(h *holder) int {
	var x *int
	h.i[1] = x
	return *h.i[1]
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
	if checked != 11 {
		t.Errorf("checked %d probes, want 11", checked)
	}
}
