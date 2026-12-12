package nilability

import "testing"

// TestPredicateHelperGuards checks that a bool guard a caller passes to a
// predicate helper counts as checked when the helper returns true only if
// the bool is true (DEVELOP-7338).
func TestPredicateHelperGuards(t *testing.T) {
	body := `
type content struct{ n int }
type complexType struct{ Content *content; simple bool }
type element struct{ inline *complexType }

func lookup(e element) (complexType, bool) {
	if e.inline != nil {
		return *e.inline, true
	}
	return complexType{}, false
}

func isSequence(v complexType, exists bool) bool {
	return exists && v.Content != nil && v.Content.n > 0 && !v.simple
}

func isEither(v complexType, exists bool) bool {
	return exists || !v.simple
}

func isMissing(v complexType, exists bool) bool {
	return !exists
}

func silentCheckedByHelper(e element) int {
	t, ok := lookup(e)
	if !isSequence(t, ok) {
		return 0
	}
	return t.Content.n
}

func reportedHelperDoesNotImplyGuard(e element) int {
	t, ok := lookup(e)
	if !isEither(t, ok) {
		return 0
	}
	return t.Content.n
}

func silentCheckedByNegatedHelper(e element) int {
	t, ok := lookup(e)
	if isMissing(t, ok) {
		return 0
	}
	return t.Content.n
}

func reportedHelperFalseBranch(e element) int {
	t, ok := lookup(e)
	if isSequence(t, ok) {
		return 0
	}
	return t.Content.n
}
`
	solved, pkg := solveTest(t, body, Config{})
	for name, reported := range
		map[string]bool{
			"silentCheckedByHelper": false,
			"reportedHelperDoesNotImplyGuard": true,
			"silentCheckedByNegatedHelper": false,
			"reportedHelperFalseBranch": true,
		} {
		function := pkg.Func(name)
		if function == nil {
			t.Fatalf("no function %s", name)
		}
		if got := len(solved.Function(function).Sinks()) > 0; got != reported {
			t.Errorf("%s reports %v, want %v", name, got, reported)
		}
	}
}
