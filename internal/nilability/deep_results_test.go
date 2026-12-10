package nilability

import (
	"go/types"
	"strings"
	"testing"
)

const deepResultProbes = `
func deepNilElements() []*int {
	s := make([]*int, 2)
	s[1] = nil
	return s
}

func deepSetElements(x *int) []*int {
	s := make([]*int, 1)
	s[0] = x
	return s
}

func deepFullElements() []*int {
	x := 1
	s := make([]*int, 1)
	s[0] = &x
	return s
}

func deepNilMap() (map[int]*int, error) {
	m := make(map[int]*int)
	m[1] = nil
	return m, nil
}

func deepChained() []*int {
	return deepNilElements()
}

func reportedResultElement() {
	_ = *deepNilElements()[0]
}

func reportedResultElementRange() {
	for _, v := range deepNilElements() {
		_ = *v
	}
}

func reportedResultElementSecond() {
	m, _ := deepNilMap()
	for _, v := range m {
		_ = *v
	}
}

func reportedResultElementChained() {
	_ = *deepChained()[0]
}

func reportedResultElementNilArgument() {
	_ = *deepSetElements(nil)[0]
}

func silentResultElementArgument() {
	x := 1
	_ = *deepSetElements(&x)[0]
}

func silentResultElementFull() {
	_ = *deepFullElements()[0]
}

type deepError struct{}

func (deepError) Error() string { return "" }

var deepFail bool

func deepGuarded() ([]*int, error) {
	s := make([]*int, 1)
	if deepFail {
		s[0] = nil
		return s, deepError{}
	}
	x := 1
	s[0] = &x
	return s, nil
}

func silentResultElementGuarded() {
	s, err := deepGuarded()
	if err != nil {
		return
	}
	_ = *s[0]
}

func deepRemoveAt(s []*int, i int) []*int {
	copy(s[i:], s[i+1:])
	s[len(s)-1] = nil
	return s[:len(s)-1]
}

func deepInsertAt(s []*int, i int, v *int) []*int {
	s = append(s, nil)
	copy(s[i+1:], s[i:])
	s[i] = v
	return s
}

func silentRemoveAtResult(s []*int) {
	for _, v := range deepRemoveAt(s, 0) {
		_ = *v
	}
}

func silentInsertAtResult(s []*int) {
	x := 1
	for _, v := range deepInsertAt(s, 0, &x) {
		_ = *v
	}
}



func reportedResultElementUnchecked() error {
	s, err := deepGuarded()
	_ = *s[0]
	return err
}

func deepClone(p *int) (*int, error) {
	if p == nil {
		return nil, deepError{}
	}
	return p, nil
}

func deepClones(ps []*int) []*int {
	r := make([]*int, len(ps))
	for i, p := range ps {
		r[i], _ = deepClone(p)
	}
	return r
}

// Elements filled with a discarded error's value report at callers, as a
// direct result with a discarded error does.
func reportedResultElementDiscarded(ps []*int) {
	for _, v := range deepClones(ps) {
		_ = *v
	}
}
`

func TestDeepResultElements(t *testing.T) {
	solved, pkg := solveTest(t, deepResultProbes, Config{})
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
			// Elements nil only through a parameter take the argument's
			// state, here the nil constant.
			origin := ResultElement
			if strings.HasSuffix(name, "NilArgument") {
				origin = LiteralNil
			}
			if len(sinks) != 1 || !sinkHasOrigin(sinks[0], origin) {
				t.Errorf(
					"%s reports no result element: %v",
					name,
					sinkLabels(sinks),
				)
			}
		}
	}
	const probes = 12
	if checked != probes {
		t.Errorf("checked %d probes, want %d", checked, probes)
	}
}

// Element shapes, those nil only through a parameter included, survive a
// fact's encoding.
func TestDeepResultElementFacts(t *testing.T) {
	solved, pkg := solveTest(t, deepResultProbes, Config{})
	for _, name := range []string{"deepNilElements", "deepSetElements", "deepNilMap"} {
		object := pkg.Func(name).Object().(*types.Func)
		summary, found := solved.Summary(object)
		if !found || len(summary.Shapes) == 0 || len(summary.Shapes[0]) == 0 {
			t.Fatalf("%s has no element shape: %+v", name, summary)
		}
		fact, err := NewFact(summary)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		encoded, err := fact.MarshalBinary()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var decoded FunctionNilability
		if err := decoded.UnmarshalBinary(encoded); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !shapesEqual(decoded.Summary().Shapes, fact.Summary().Shapes) {
			t.Errorf("%s: shapes do not survive encoding", name)
		}
	}
}
