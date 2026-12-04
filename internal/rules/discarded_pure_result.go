package rules

import (
	"fmt"
	"go/ast"
	"go/types"
	"path/filepath"
	"strings"

	"golang.org/x/tools/go/analysis/passes/unusedresult"
	"golang.org/x/tools/go/types/typeutil"
)

type discardedPureResultRule struct{}

// NewDiscardedPureResultRule constructs the rule for call statements whose
// callee has no side effects.
func NewDiscardedPureResultRule() Rule {
	return discardedPureResultRule{}
}

func (discardedPureResultRule) Metadata() Metadata {
	return Metadata{
		ID: "discarded-pure-result",
		Summary: "detects call statements that discard the result of a function without side effects",
		Documentation: "A pure function, such as strings.TrimSpace or a helper that only computes a value from its arguments, has no side effects: its only effect is its result. A call statement that discards that result does nothing, which usually means the result was meant to be assigned, as in s = strings.TrimSpace(s). Purity comes from Glippy's cross-package purity facts for the selected modules and a standard-library table matching Staticcheck. This is the Glippy counterpart of Staticcheck's SA4017.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireControlFlow,
		RequiresEffectFacts: true,
		RequiresPurityFacts: true,
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only call statements are reported; an explicit blank assignment such as _ = f() states the discard on purpose and is not reported, as in Staticcheck.",
			"Only statically resolved calls to functions proven pure are reported; interface calls, function values, closures, calls passing a function value, and functions in third-party modules are treated as having side effects.",
			"A function is pure only when it has a result, takes basic or basic-field struct parameters, touches no memory outside its own frame, and calls only other pure functions, so most functions taking slices, maps, or pointers are never reported.",
			"Calls that unused-result reports, such as fmt.Sprintf, errors.New, and String or Error methods, are left to that rule, which is in the default correctness preset; with unused-result disabled they are not reported. A call that discarded-error or must-use-result reports at the same range is reported only by that rule.",
			"Functions in test files that take a *testing.B are skipped, because benchmarks call pure functions only to measure them.",
			"A fmt.Sprint-family call is pure even when an argument's String method has side effects, as in Staticcheck.",
			"A report means the callee has no side effects. The arguments are still evaluated and the callee may still panic, so removing the call can drop an argument's side effects or a panic.",
			"No fix is offered because the call may be meant to be assigned or removed.",
		},
		Examples: []Example{
			{
				Title: "Use the trimmed value",
				Incorrect: "strings.TrimSpace(name)",
				Correct: "name = strings.TrimSpace(name)",
			},
		},
	}
}

func (discardedPureResultRule) RunControlFlow(ctx *ControlFlowContext) ([]Finding, error) {
	if ctx == nil || ctx.Body() == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"discarded-pure-result requires a complete control-flow context",
		)
	}
	if discardedPureResultInBenchmark(ctx) {
		return nil, nil
	}
	findings := make([]Finding, 0)
	var failure error
	ast.Inspect(
		ctx.Body(),
		func(node ast.Node) bool {
			if _, nested := node.(*ast.FuncLit); nested || failure != nil {
				return false
			}
			statement, ok := node.(*ast.ExprStmt)
			if !ok {
				return true
			}
			call, _ := ast.Unparen(statement.X).(*ast.CallExpr)
			if call == nil || !ctx.Pure(call) {
				return true
			}
			callee := typeutil.StaticCallee(ctx.Info(), call)
			if unusedResultReports(callee) {
				return true
			}
			callRange, err := ctx.Range(call)
			if err != nil {
				failure = err
				return false
			}
			findings = append(
				findings,
				Finding{
					MessageKey: "discarded-pure-result",
					Message: fmt.Sprintf(
						"%s has no side effects and its result is discarded",
						callee.Name(),
					),
					Range: callRange,
					Help: "use the result or remove the call",
				},
			)
			return true
		},
	)
	if failure != nil {
		return nil, failure
	}
	return findings, nil
}

func discardedPureResultInBenchmark(ctx *ControlFlowContext) bool {
	if !strings.HasSuffix(filepath.Base(ctx.File().Path()), "_test.go") {
		return false
	}
	var functionType *ast.FuncType
	switch function := ctx.Function().(type) {
	case *ast.FuncDecl:
		functionType = function.Type
	case *ast.FuncLit:
		functionType = function.Type
	}
	for _, field := range functionType.Params.List {
		pointer, ok := types.Unalias(ctx.Info().TypeOf(field.Type)).(*types.Pointer)
		if !ok {
			continue
		}
		named, ok := types.Unalias(pointer.Elem()).(*types.Named)
		if ok &&
			named.Obj().Pkg() != nil &&
			named.Obj().Pkg().Path() == "testing" &&
			named.Obj().Name() == "B" {
			return true
		}
	}
	return false
}

var unusedResultFunctions = func() map[string]struct{} {
	functions := make(map[string]struct{})
	for _, name := range
		strings.Split(unusedresult.Analyzer.Flags.Lookup("funcs").Value.String(), ",") {
		functions[name] = struct{}{}
	}
	return functions
}()

// unusedResultReports mirrors the default catalog of the adapted unusedresult
// analyzer, which reports the same call statements.
func unusedResultReports(callee *types.Func) bool {
	signature := callee.Signature()
	if signature.Recv() != nil {
		return (callee.Name() == "String" || callee.Name() == "Error") &&
			signature.Params().Len() == 0 &&
			signature.Results().Len() == 1 &&
			types.Identical(signature.Results().At(0).Type(), types.Typ[types.String])
	}
	_, found := unusedResultFunctions[callee.Pkg().Path() + "." + callee.Name()]
	return found
}
