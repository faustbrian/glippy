package rules

import (
	"fmt"
	"go/ast"
	"go/types"
)

const benchmarkNInLoopID = "benchmark-n-in-loop"

type benchmarkNInLoopRule struct{}

// NewBenchmarkNInLoopRule constructs the rule for b.N read inside a
// b.Loop loop.
func NewBenchmarkNInLoopRule() Rule {
	return benchmarkNInLoopRule{}
}

func (benchmarkNInLoopRule) Metadata() Metadata {
	return Metadata{
		ID: benchmarkNInLoopID,
		Summary: "detects b.N read inside a for b.Loop() loop",
		Documentation: "Since Go 1.24 a benchmark can run its measured code in a for b.Loop() loop instead of a loop to b.N. The testing package documents that a benchmark should use one or the other, not both, and that b.N holds the total number of iterations only after Loop returns false. Inside the loop b.N does not count the iterations, so code that sizes work, indexes data or computes a metric from it there measures the wrong thing. go-skills' testing reference asks not to mix the two. The rule reports b.N, for the same *testing.B whose Loop method is the loop's whole condition, anywhere in the loop body, including function literals in it. Reading it after the loop, as ReportMetric calls do, is not reported.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeForStmt},
		Categories: []Category{CategorySuspicious},
		KnownLimitations: []string{
			"Only a loop whose condition is exactly b.Loop(), with no init or post statement, is a b.Loop loop, as the compiler's own recognition of the form requires.",
			"Only b.N of the same variable whose Loop method the loop calls is reported; the N of an enclosing benchmark read inside a sub-benchmark's loop is not.",
			"Reads inside a deferred function literal or a cleanup callback registered in the loop run after the loop and are not reported; the arguments of a deferred call are evaluated in the loop and are.",
			"No fix is offered because the intended value depends on what the code computes.",
		},
		Examples: []Example{
			{
				Title: "Read b.N after the loop",
				Incorrect: "for b.Loop() {\n\tprocess(items[:b.N])\n}",
				Correct: "for b.Loop() {\n\tprocess(items)\n}\nb.ReportMetric(float64(len(items)*b.N), \"items\")",
			},
		},
	}
}

func (benchmarkNInLoopRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	loop, _ := node.(*ast.ForStmt)
	if loop == nil || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"%s requires a for statement and type information",
			benchmarkNInLoopID,
		)
	}
	info := ctx.Info()
	benchmark := benchmarkLoopReceiver(info, loop)
	if benchmark == nil {
		return nil, nil
	}
	condition, err := ctx.Range(loop.Cond)
	if err != nil {
		return nil, err
	}
	// Deferred function literals and cleanup callbacks run after the loop,
	// when b.N holds the total, so their reads are not reported.
	later := cleanupCallbacks(info, loop.Body)
	findings := make([]Finding, 0)
	var rangeErr error
	ast.Inspect(
		loop.Body,
		func(node ast.Node) bool {
			if deferred, _ := node.(*ast.DeferStmt); deferred != nil {
				if literal, _ := ast.Unparen(deferred.Call.Fun).(*ast.FuncLit);
					literal != nil {
					later[literal] = true
				}
			}
			if literal, _ := node.(*ast.FuncLit); literal != nil && later[literal] {
				return false
			}
			selector, _ := node.(*ast.SelectorExpr)
			if rangeErr != nil || selector == nil || selector.Sel.Name != "N" {
				return rangeErr == nil
			}
			receiver, _ := ast.Unparen(selector.X).(*ast.Ident)
			if receiver == nil || info.Uses[receiver] != benchmark {
				return true
			}
			range_, err := ctx.Range(selector)
			if err != nil {
				rangeErr = err
				return false
			}
			findings = append(
				findings,
				Finding{
					MessageKey: benchmarkNInLoopID,
					Message: fmt.Sprintf(
						"%s.N is read inside a %s.Loop loop, where it does not count the iterations; it holds the total only after Loop returns false",
						receiver.Name,
						receiver.Name,
					),
					Range: range_,
					Label: "read inside the loop",
					Related: []Related{
						{
							Range: condition,
							Message: "the b.Loop loop",
							Label: "the b.Loop loop",
						},
					},
					Help: "use the loop's own data inside it and read b.N only after the loop",
				},
			)
			return true
		},
	)
	if rangeErr != nil {
		return nil, rangeErr
	}
	return findings, nil
}

// benchmarkLoopReceiver returns the *testing.B variable of a for b.Loop()
// loop, or nil when the loop has another form.
func benchmarkLoopReceiver(info *types.Info, loop *ast.ForStmt) types.Object {
	if loop.Init != nil || loop.Post != nil {
		return nil
	}
	call, _ := ast.Unparen(loop.Cond).(*ast.CallExpr)
	if call == nil || len(call.Args) != 0 {
		return nil
	}
	selector, _ := call.Fun.(*ast.SelectorExpr)
	if selector == nil || selector.Sel.Name != "Loop" {
		return nil
	}
	receiver, _ := selector.X.(*ast.Ident)
	if receiver == nil || testingContextType(info.TypeOf(receiver)) != "B" {
		return nil
	}
	return info.Uses[receiver]
}
