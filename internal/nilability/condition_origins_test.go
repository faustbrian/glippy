package nilability

import (
	"go/types"
	"strings"
	"testing"
)

// TestCalleeConditionExplanations checks that a value a callee's condition
// refined to nil explains with that callee and condition, not as a nil
// comparison the caller never wrote (DEVELOP-7335).
func TestCalleeConditionExplanations(t *testing.T) {
	body := `
type failure struct{}

func (*failure) Error() string { return "" }

func validate(p *T) (int, error) {
	if p != nil {
		return 0, &failure{}
	}
	return 0, nil
}

func mustBeNil(p *T) {
	if p != nil {
		panic("set")
	}
}

func isMissing(p *T) bool { return p == nil }

func viaNilError(p *T) int {
	_, err := validate(p)
	if err != nil {
		return 0
	}
	return p.f
}

func viaReturns(p *T) int {
	mustBeNil(p)
	return p.f
}

func viaTrue(p *T) int {
	if isMissing(p) {
		return p.f
	}
	return 0
}

func viaComparison(p *T) int {
	if p == nil {
		return p.f
	}
	return 0
}
`
	solved, pkg := solveTest(
		t,
		body,
		Config{
			Declared: func(function *types.Func) (Declared, bool) {
				if function.Name() != "isMissing" {
					return Declared{}, false
				}
				return Declared{
					TrueOnlyIf: []Condition{{Param: 0, Holds: ConditionNil}},
				}, true
			},
		},
	)
	for name, want := range
		map[string]string{
			"viaNilError": "the call's error was nil, which example.com/p.validate returns only when this argument is nil",
			"viaReturns": "example.com/p.mustBeNil returns only when this argument is nil",
			"viaTrue": "example.com/p.isMissing returned true, which it does only when this argument is nil",
			"viaComparison": "the value was compared equal to nil",
		} {
		function := pkg.Func(name)
		if function == nil {
			t.Fatalf("no function %s", name)
		}
		analyzed := solved.Function(function)
		sinks := analyzed.Sinks()
		if len(sinks) == 0 {
			t.Errorf("%s reports nothing", name)
			continue
		}
		steps := analyzed.Explain(sinks[0]).Steps
		texts := make([]string, 0, len(steps))
		for _, step := range steps {
			texts = append(texts, step.Text)
		}
		if !strings.Contains(strings.Join(texts, "\n"), want) {
			t.Errorf("%s explains %q, want %q", name, texts, want)
		}
	}
}
