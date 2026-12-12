package nilability

import (
	"go/types"
	"strings"
	"testing"
)

// TestInterfaceOutParameterExplanation checks that a local filled through
// an interface call the resolver devirtualizes explains with the method's
// name (DEVELOP-7366).
func TestInterfaceOutParameterExplanation(t *testing.T) {
	body := `
type failure struct{}

func (*failure) Error() string { return "" }

type filler interface{ fill(out **T) error }

type source struct{}

func (source) fill(out **T) error { return nil }

func reportedDiscardedFill() int {
	var f filler = source{}
	var out *T
	f.fill(&out)
	return out.f
}
`
	solved, pkg := solveTest(
		t,
		body,
		Config{
			Declared: func(function *types.Func) (Declared, bool) {
				if function.Name() != "fill" {
					return Declared{}, false
				}
				return Declared{
					NilErrorOnlyIf: []Condition{
						{Param: 0, Holds: ConditionPointeeNonNil},
					},
				}, true
			},
		},
	)
	analyzed := solved.Function(pkg.Func("reportedDiscardedFill"))
	sinks := analyzed.Sinks()
	if len(sinks) == 0 {
		t.Fatal("reportedDiscardedFill reports nothing")
	}
	steps := analyzed.Explain(sinks[0]).Steps
	texts := make([]string, 0, len(steps))
	for _, step := range steps {
		texts = append(texts, step.Text)
	}
	if !strings.Contains(
		strings.Join(texts, "\n"),
		"source).fill only when that call succeeds",
	) {
		t.Errorf("explanation = %q, want it to name the method", texts)
	}
}
