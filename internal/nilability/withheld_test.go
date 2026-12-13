package nilability

import (
	"go/types"
	"testing"
)

// TestWithheldSummaries covers a function defined in a build-variant
// file: another target may build a sibling with a different contract, so
// callers read no summary for it, not even the error convention, and its
// fact is not exported. A declaration still applies.
func TestWithheldSummaries(t *testing.T) {
	body := `
func Variant() *T { return nil }
func Fetch() (*T, error) { return nil, nil }
func Declared() *T { return nil }
func Shared() *T { return nil }
func reportedShared() int { return Shared().f }
func silentVariant() int { return Variant().f }
`
	withheld := func(function *types.Func) bool {
		switch function.Name() {
		case "Variant", "Fetch", "Declared":
			return true
		}
		return false
	}
	declared := func(function *types.Func) (Declared, bool) {
		if function.Name() != "Declared" {
			return Declared{}, false
		}
		return Declared{Results: map[int]Result{0: {State: ResultNonNil}}}, true
	}
	solved, pkg := solveTest(t, body, Config{Withheld: withheld, Declared: declared})
	for _, name := range []string{"Variant", "Fetch"} {
		object := pkg.Pkg.Scope().Lookup(name).(*types.Func)
		if summary, found := solved.Summary(object); found {
			t.Errorf("%s: withheld summary %+v", name, summary)
		}
	}
	if summary := summaryOf(t, solved, pkg, "Declared");
		summary.Results[0].State != ResultNonNil {
		t.Errorf("Declared: %+v, want the declared non-nil result", summary.Results[0])
	}
	if sinks := Analyze(pkg.Func("silentVariant"), solved).Sinks(); len(sinks) != 0 {
		t.Errorf("silentVariant: %v", sinkLabels(sinks))
	}
	if sinks := Analyze(pkg.Func("reportedShared"), solved).Sinks(); len(sinks) != 1 {
		t.Errorf("reportedShared: %v, want one dereference", sinkLabels(sinks))
	}
	exports, err := solved.Export()
	if err != nil {
		t.Fatal(err)
	}
	names := make(map[string]bool)
	for _, export := range exports {
		names[export.Object.Name()] = true
	}
	if !names["Shared"] || names["Variant"] || names["Fetch"] || names["Declared"] {
		t.Errorf("exports = %v, want Shared and no withheld function", names)
	}
}
