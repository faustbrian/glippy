package rules

import (
	"fmt"
	"go/ast"
	"go/types"
)

type elaborateSleepRule struct{}

const elaborateSleepFix = "use-time-sleep"

// NewElaborateSleepRule constructs the rule for select statements whose only
// case waits for time.After.
func NewElaborateSleepRule() Rule {
	return elaborateSleepRule{}
}

func (elaborateSleepRule) Metadata() Metadata {
	return Metadata{
		ID: "elaborate-sleep",
		Summary: "detects a select whose only case waits for time.After",
		Documentation: "A select statement whose only case receives from time.After(d) and that has no default does nothing but wait for d to pass. time.Sleep(d) says the same thing directly, without creating a timer and a channel. This is Staticcheck's S1037.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeBlockStmt, NodeCaseClause, NodeCommClause},
		Categories: []Category{CategoryStyle, CategoryComplexity},
		Fixes: []FixMetadata{
			{
				Name: elaborateSleepFix,
				Description: "replace the select with time.Sleep followed by the case body",
				Safety: FixSafe,
			},
		},
		KnownLimitations: []string{
			"Only a receive whose value is discarded is reported; a case that assigns the received time is left to single-case-select.",
			"Staticcheck offers a fix only when the case body is empty; this rule also moves a non-empty body after the time.Sleep call when that keeps behaviour.",
			"No fix is offered for a labeled select, for a case body with an unlabeled break that leaves the select, when the names the case body declares would clash with or shadow names in the enclosing block or the function's named results, or when time is dot-imported and Sleep does not name time.Sleep at the select.",
			"A diagnostic has no automatic fix when replacing the select would discard a comment outside the duration argument and the case body.",
			"A select whose case contains another single-case select gets no fix, so fixes never overlap; once the inner select is fixed, the next run fixes the outer one.",
			"No fix is offered when code follows the select's closing brace on the same line.",
		},
		Examples: []Example{
			{
				Title: "Sleep directly",
				Incorrect: "select {\ncase <-time.After(backoff):\n}",
				Correct: "time.Sleep(backoff)",
			},
		},
	}
}

func (elaborateSleepRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("elaborate-sleep requires type information")
	}
	statements, err := selectStatementList(node, "elaborate-sleep")
	if err != nil {
		return nil, err
	}
	findings := make([]Finding, 0)
	for index, statement := range statements {
		labeled, isLabeled := statement.(*ast.LabeledStmt)
		target := statement
		if isLabeled {
			target = labeled.Stmt
		}
		selection, isSelect := target.(*ast.SelectStmt)
		if !isSelect {
			continue
		}
		clause := singleCommClause(selection)
		if clause == nil {
			continue
		}
		call := elaborateSleepCall(ctx.Info(), clause)
		if call == nil {
			continue
		}
		finding, err := elaborateSleepFinding(
			ctx,
			selectInline{
				statements: statements,
				index: index,
				labeled: isLabeled,
				selection: selection,
				clause: clause,
				claimed: rangeLoopSelects(ctx),
			},
			call,
		)
		if err != nil {
			return nil, err
		}
		findings = append(findings, finding)
	}
	return findings, nil
}

func elaborateSleepFinding(
	ctx *TypesContext,
	inline selectInline,
	call *ast.CallExpr,
) (Finding, error) {
	keyword, err := selectKeywordRange(ctx, inline.selection)
	if err != nil {
		return Finding{}, err
	}
	finding := Finding{
		MessageKey: "elaborate-sleep",
		Message: "a select whose only case receives from time.After only sleeps",
		Range: keyword,
		Help: "call time.Sleep with the same duration",
	}
	sleep, found := sleepFunctionName(ctx, inline.selection, call)
	if !found {
		return finding, nil
	}
	argumentRange, err := ctx.Range(call.Args[0])
	if err != nil {
		return Finding{}, err
	}
	argument, _ := ctx.File().Slice(argumentRange)
	return inline.attachFix(
		ctx,
		finding,
		elaborateSleepFix,
		sleep + "(" + argument + ")",
		argumentRange,
	)
}

// sleepFunctionName returns how time.Sleep is written at the select: through
// the same package name as the time.After call, or unqualified when time is
// dot-imported and Sleep names time.Sleep there.
func sleepFunctionName(
	ctx *TypesContext,
	selection *ast.SelectStmt,
	call *ast.CallExpr,
) (string, bool) {
	if selector, isSelector := ast.Unparen(call.Fun).(*ast.SelectorExpr); isSelector {
		return selector.X.(*ast.Ident).Name + ".Sleep", true
	}
	scope := ctx.Package().Scope().Innermost(selection.Pos())
	_, object := scope.LookupParent("Sleep", selection.Pos())
	function, isFunction := object.(*types.Func)
	return "Sleep", isFunction && isTimeFunction(function, "Sleep")
}

// elaborateSleepCall returns the time.After call of a clause that only
// receives from it and discards the value.
func elaborateSleepCall(info *types.Info, clause *ast.CommClause) *ast.CallExpr {
	statement, isExpression := clause.Comm.(*ast.ExprStmt)
	if !isExpression {
		return nil
	}
	// The parser accepts only a receive as an expression communication.
	receive := ast.Unparen(statement.X).(*ast.UnaryExpr)
	call, isCall := ast.Unparen(receive.X).(*ast.CallExpr)
	if !isCall || len(call.Args) != 1 || call.Ellipsis.IsValid() {
		return nil
	}
	var name *ast.Ident
	switch function := ast.Unparen(call.Fun).(type) {
	case *ast.Ident:
		name = function
	case *ast.SelectorExpr:
		name = function.Sel
	default:
		return nil
	}
	function, isFunction := info.Uses[name].(*types.Func)
	if !isFunction || !isTimeFunction(function, "After") {
		return nil
	}
	return call
}

func isTimeFunction(function *types.Func, name string) bool {
	return function.Pkg() != nil &&
		function.Pkg().Path() == "time" &&
		function.Name() == name &&
		function.Signature().Recv() == nil
}
