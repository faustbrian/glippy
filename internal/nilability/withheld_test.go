package nilability

import (
	"go/types"
	"slices"
	"testing"

	"golang.org/x/tools/go/ssa"
)

// TestWithheldSummaries covers functions defined in build-variant files:
// another target may build a sibling with a different contract, so none
// exports a fact. A withheld one leaves callers only the convention its
// signature gives, which a sibling shares, and what is declared; a local
// one, referenced only from files of its own variant, keeps its summary.
func TestWithheldSummaries(t *testing.T) {
	body := `
func Variant() *T { return nil }
func Fetch() (*T, error) { return nil, nil }
func Declared() *T { return nil }
func Local() *T { return nil }
func Shared() *T { return nil }
func reportedShared() int { return Shared().f }
func reportedLocal() int { return Local().f }
func silentVariant() int { return Variant().f }
type getter interface{ get() *T }
type V struct{}
func (V) get() *T { return nil }
type W struct{}
func (W) get() *T { return nil }
func silentDevirtualized() int { var g getter = V{}; return g.get().f }
func reportedDevirtualized() int { var g getter = W{}; return g.get().f }
type G[X any] struct{}
func (G[X]) get() *T { return nil }
func silentGeneric() int { var g getter = G[int]{}; return g.get().f }
func reportedConvention() int { t, _ := Fetch(); return t.f }
func Open() (*T, error) { return &T{}, nil }
func reportedOpen() int { t, _ := Open(); return t.f }
`
	// A variant method is not devirtualized, even a local one.
	variant := func(function *types.Func) (bool, bool) {
		if receiver := function.Signature().Recv(); receiver != nil {
			name := types.TypeString(receiver.Type(), nil)
			return name == "example.com/p.V" || name == "example.com/p.G[X]", false
		}
		switch function.Name() {
		case "Variant", "Fetch", "Open", "Declared":
			return true, true
		case "Local":
			return true, false
		}
		return false, false
	}
	declared := func(function *types.Func) (Declared, bool) {
		if function.Name() != "Declared" {
			return Declared{}, false
		}
		return Declared{Results: map[int]Result{0: {State: ResultNonNil}}}, true
	}
	solved, pkg := solveTest(t, body, Config{BuildVariant: variant, Declared: declared})
	object := pkg.Pkg.Scope().Lookup("Variant").(*types.Func)
	if summary, found := solved.Summary(object); found {
		t.Errorf("Variant: withheld summary %+v", summary)
	}
	if summary := summaryOf(t, solved, pkg, "Fetch");
		summary.Results[0].Reason != FollowsConvention {
		t.Errorf("Fetch: %+v, want the error convention", summary.Results[0])
	}
	if summary := summaryOf(t, solved, pkg, "Declared");
		summary.Results[0].State != ResultNonNil {
		t.Errorf("Declared: %+v, want the declared non-nil result", summary.Results[0])
	}
	for _, name := range []string{"silentVariant", "silentDevirtualized", "silentGeneric"} {
		if sinks := Analyze(pkg.Func(name), solved).Sinks(); len(sinks) != 0 {
			t.Errorf("%s: %v", name, sinkLabels(sinks))
		}
	}
	// The error convention of a withheld Fetch or Open still reports a
	// pointer used after its error is discarded, even when Open's own body
	// never returns nil, so the report comes from the convention.
	for _, name := range
		[]string{
			"reportedShared",
			"reportedLocal",
			"reportedDevirtualized",
			"reportedConvention",
			"reportedOpen",
		} {
		if sinks := Analyze(pkg.Func(name), solved).Sinks(); len(sinks) != 1 {
			t.Errorf("%s: %v, want one dereference", name, sinkLabels(sinks))
		}
	}
	exports, err := solved.Export()
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(exports))
	for _, export := range exports {
		names = append(names, export.Object.Name())
	}
	if slices.Sort(names); !slices.Equal(names, []string{"M", "Shared"}) {
		t.Errorf("exports = %v, want M and Shared", names)
	}
}

func TestSyntheticMethodsAreVariants(t *testing.T) {
	solved, _ := solveTest(t, "", Config{})
	if !solved.variantMethod(&ssa.Function{}) {
		t.Error("a method without an object is not a variant")
	}
}
