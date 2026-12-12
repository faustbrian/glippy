package nilability

import (
	"go/types"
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

func requireTrue(v bool) {}

func assertNil(v *T) bool { return v == nil }

func comparedInsideCondition(p *T) int {
	requireTrue(p == nil)
	return p.f
}

func viaMergedReturns(p *T, c bool) int {
	if c {
		mustBeNil(p)
	} else {
		mustBeNil(p)
	}
	return p.f
}

func comparedThenAssumed(p *T) int {
	if p == nil {
		assertNil(p)
		return p.f
	}
	return 0
}

func viaMixedMerge(p *T, c bool) int {
	if c {
		mustBeNil(p)
	} else if p != nil {
		return 0
	}
	return p.f
}

func comparedThenAssumedReturns(p *T) *T {
	if p == nil {
		assertNil(p)
		return nil
	}
	return &T{}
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
				switch function.Name() {
				case "isMissing":
					return Declared{
						TrueOnlyIf: []Condition{
							{Param: 0, Holds: ConditionNil},
						},
					}, true
				case "requireTrue":
					return Declared{
						ReturnsOnlyIf: []Condition{
							{Param: 0, Holds: ConditionTrue},
						},
					}, true
				case "assertNil":
					return Declared{
						AssumesOnlyIf: []Condition{
							{Param: 0, Holds: ConditionNil},
						},
					}, true
				}
				return Declared{}, false
			},
		},
	)
	for name, want := range
		map[string]string{
			"viaNilError": "the call's error was nil, which example.com/p.validate returns only when this argument is nil",
			"viaReturns": "example.com/p.mustBeNil returns only when this argument is nil",
			"viaTrue": "example.com/p.isMissing returned true, which it does only when this argument is nil",
			"viaComparison": "the value was compared equal to nil",
			"comparedInsideCondition": "the value was compared equal to nil",
			"viaMergedReturns": "example.com/p.mustBeNil returns only when this argument is nil",
			"comparedThenAssumed": "the value was compared equal to nil",
			"viaMixedMerge": "the value was compared equal to nil",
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
		// The first step heads the finding's message.
		if len(texts) == 0 || texts[0] != want {
			t.Errorf("%s explains %q, want %q", name, texts, want)
		}
	}
	// The restored comparison keeps the result following its parameter:
	// nil exactly when p is.
	summary := summaryOf(t, solved, pkg, "comparedThenAssumedReturns")
	if summary.Results[0].State != ResultFromParams {
		t.Errorf(
			"comparedThenAssumedReturns result = %+v, want from-params",
			summary.Results[0],
		)
	}
}
