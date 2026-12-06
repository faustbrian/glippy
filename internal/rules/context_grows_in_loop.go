package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"maps"
)

type contextGrowsInLoopRule struct{}

// NewContextGrowsInLoopRule constructs the rule for contexts derived from
// themselves on every loop iteration.
func NewContextGrowsInLoopRule() Rule {
	return contextGrowsInLoopRule{}
}

func (contextGrowsInLoopRule) Metadata() Metadata {
	return Metadata{
		ID: "context-grows-in-loop",
		Summary: "detects a context reassigned from itself inside a loop",
		Documentation: "ctx = context.WithValue(ctx, key, value) inside a loop wraps the context once more on every iteration. Each layer keeps the previous one alive, so memory grows with the iteration count, and every ctx.Value lookup walks the whole chain, so lookups slow down too. With WithCancel or WithTimeout, every iteration also adds a child that its parent tracks until it is canceled. Derive the context into a variable declared inside the loop, or derive it once before the loop. The rule reports an assignment, inside a for or range loop, of the result of a call that returns a context.Context to a variable declared outside the loop, when the call is passed that same variable. An assignment is not reported when, earlier in the same iteration, the variable was set from an expression that does not mention it, or when a later statement always leaves the loop: a return, a goto, a panic, or a break that ends this loop or an enclosing one. The rule is modeled on golangci-lint's fatcontext; unlike fatcontext it reports any call that returns a context, such as a tracer's Start, and a context passed as a value argument, and it does not report struct fields.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeForStmt, NodeRangeStmt},
		Categories: []Category{CategoryPerformance},
		KnownLimitations: []string{
			"Only local variables are tracked; a context stored in a struct field and rederived from it in a loop is not reported.",
			"A derivation followed by continue, inside a branch whose enclosing statements leave the loop, is treated as leaving and not reported.",
		},
		Examples: []Example{
			{
				Title: "Derive the context inside the loop",
				Incorrect: "for _, item := range items {\n\tctx = context.WithValue(ctx, itemKey, item)\n\tprocess(ctx)\n}",
				Correct: "for _, item := range items {\n\titemCtx := context.WithValue(ctx, itemKey, item)\n\tprocess(itemCtx)\n}",
			},
		},
	}
}

func (contextGrowsInLoopRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("context-grows-in-loop requires type information")
	}
	var body *ast.BlockStmt
	switch loop := node.(type) {
	case *ast.ForStmt:
		body = loop.Body
	case *ast.RangeStmt:
		body = loop.Body
	default:
		return nil, fmt.Errorf("context-grows-in-loop requires a loop")
	}
	walker := contextGrowthWalker{ctx: ctx, loop: node, innerLabels: loopBodyLabels(body)}
	walker.list(body.List, map[types.Object]bool{}, false, false)
	if walker.err != nil {
		return nil, walker.err
	}
	return walker.findings, nil
}

// contextGrowthWalker walks the statements of one loop body in order. A
// derivation is real growth only when the variable still holds the previous
// iteration's context and the iteration goes on to the next one.
type contextGrowthWalker struct {
	ctx *TypesContext
	loop ast.Node
	innerLabels map[string]bool
	findings []Finding
	err error
}

// list walks one statement list. reset holds the variables assigned in this
// iteration from an expression that does not mention them; leavesAfter says
// the enclosing statements leave the loop once the list completes; inSwitch
// says an unlabeled break ends a switch or select rather than the loop.
func (w *contextGrowthWalker) list(
	statements []ast.Stmt,
	reset map[types.Object]bool,
	leavesAfter bool,
	inSwitch bool,
) {
	reset = maps.Clone(reset)
	for index, statement := range statements {
		if w.err != nil {
			return
		}
		leaves := leavesAfter
		for _, later := range statements[index + 1:] {
			leaves = leaves || w.leavesLoop(later, inSwitch)
		}
		w.statement(statement, reset, leaves, inSwitch)
	}
}

func (w *contextGrowthWalker) statement(
	statement ast.Stmt,
	reset map[types.Object]bool,
	leavesAfter bool,
	inSwitch bool,
) {
	switch statement := statement.(type) {
	case *ast.AssignStmt:
		if !leavesAfter {
			w.err = appendContextGrowth(w.ctx, w.loop, statement, reset, &w.findings)
		}
		markContextResets(w.ctx.Info(), statement, reset)
	case *ast.BlockStmt:
		w.list(statement.List, reset, leavesAfter, inSwitch)
	case *ast.LabeledStmt:
		w.statement(statement.Stmt, reset, leavesAfter, inSwitch)
	case *ast.IfStmt:
		if statement.Init != nil {
			w.statement(statement.Init, reset, leavesAfter, inSwitch)
		}
		w.list(statement.Body.List, reset, leavesAfter, inSwitch)
		if statement.Else != nil {
			w.statement(statement.Else, reset, leavesAfter, inSwitch)
		}
	case *ast.SwitchStmt:
		if statement.Init != nil {
			w.statement(statement.Init, reset, leavesAfter, inSwitch)
		}
		w.clauses(statement.Body, reset, leavesAfter)
	case *ast.TypeSwitchStmt:
		w.clauses(statement.Body, reset, leavesAfter)
	case *ast.SelectStmt:
		w.clauses(statement.Body, reset, leavesAfter)
	}
	// Nested loops report their own assignments, and function literals run
	// on their own schedule, so neither is walked.
}

func (w *contextGrowthWalker) clauses(
	body *ast.BlockStmt,
	reset map[types.Object]bool,
	leavesAfter bool,
) {
	for _, clause := range body.List {
		switch clause := clause.(type) {
		case *ast.CaseClause:
			w.list(clause.Body, reset, leavesAfter, true)
		case *ast.CommClause:
			w.list(clause.Body, reset, leavesAfter, true)
		}
	}
}

// leavesLoop reports whether statement, once reached, always leaves the
// loop: a return, a goto, a panic call, or a break that ends this loop or an
// enclosing one.
func (w *contextGrowthWalker) leavesLoop(statement ast.Stmt, inSwitch bool) bool {
	switch statement := statement.(type) {
	case *ast.ReturnStmt:
		return true
	case *ast.BranchStmt:
		switch statement.Tok {
		case token.GOTO:
			return true
		case token.BREAK:
			if statement.Label != nil {
				return !w.innerLabels[statement.Label.Name]
			}
			return !inSwitch
		}
	case *ast.ExprStmt:
		call, ok := ast.Unparen(statement.X).(*ast.CallExpr)
		if !ok {
			return false
		}
		builtin, ok := w.ctx.Info().Uses[contextIdentifier(call.Fun)].(*types.Builtin)
		return ok && builtin.Name() == "panic"
	case *ast.LabeledStmt:
		return w.leavesLoop(statement.Stmt, inSwitch)
	}
	return false
}

func contextIdentifier(expression ast.Expr) *ast.Ident {
	identifier, _ := ast.Unparen(expression).(*ast.Ident)
	return identifier
}

// loopBodyLabels lists the labels declared inside a loop body; a break to one
// of them ends a statement inside the loop, not the loop.
func loopBodyLabels(body *ast.BlockStmt) map[string]bool {
	labels := make(map[string]bool)
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if labeled, ok := node.(*ast.LabeledStmt); ok {
				labels[labeled.Label.Name] = true
			}
			_, literal := node.(*ast.FuncLit)
			return !literal
		},
	)
	return labels
}

// markContextResets records the variables an assignment sets from an
// expression that does not mention them, which starts them afresh.
func markContextResets(info *types.Info, assignment *ast.AssignStmt, reset map[types.Object]bool) {
	if assignment.Tok != token.ASSIGN {
		return
	}
	for index, target := range assignment.Lhs {
		identifier := contextIdentifier(target)
		if identifier == nil {
			continue
		}
		object := info.Uses[identifier]
		if object == nil {
			continue
		}
		value := assignment.Rhs[0]
		if len(assignment.Rhs) == len(assignment.Lhs) {
			value = assignment.Rhs[index]
		}
		reset[object] = !mentionsObject(info, value, object)
	}
}

// appendContextGrowth reports an assignment that derives a context from a
// variable declared outside loop and stores it back into that variable.
func appendContextGrowth(
	ctx *TypesContext,
	loop ast.Node,
	assignment *ast.AssignStmt,
	reset map[types.Object]bool,
	findings *[]Finding,
) error {
	if assignment.Tok != token.ASSIGN || len(assignment.Rhs) != 1 {
		return nil
	}
	call, ok := ast.Unparen(assignment.Rhs[0]).(*ast.CallExpr)
	if !ok || len(assignment.Lhs) == 0 {
		return nil
	}
	target, ok := ast.Unparen(assignment.Lhs[0]).(*ast.Ident)
	if !ok {
		return nil
	}
	variable, ok := ctx.Info().Uses[target].(*types.Var)
	if !ok ||
		reset[variable] ||
		!isContextType(variable.Type()) ||
		(variable.Pos() >= loop.Pos() && variable.Pos() < loop.End()) {
		return nil
	}
	result := ctx.Info().TypeOf(call)
	if tuple, isTuple := result.(*types.Tuple); isTuple {
		result = tuple.At(0).Type()
	}
	if !isContextType(result) {
		return nil
	}
	passed := false
	for _, argument := range call.Args {
		identifier, isIdent := ast.Unparen(argument).(*ast.Ident)
		passed = passed || (isIdent && ctx.Info().Uses[identifier] == variable)
	}
	if !passed {
		return nil
	}
	range_, err := ctx.Range(assignment)
	if err != nil {
		return err
	}
	*findings = append(
		*findings,
		Finding{
			MessageKey: "context-grows-in-loop",
			Message: variable.Name() +
				" is derived from itself on every iteration, so its chain grows with the loop",
			Range: range_,
			Help: "derive the context into a variable declared inside the loop",
		},
	)
	return nil
}
