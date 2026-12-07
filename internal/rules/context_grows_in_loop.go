package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"maps"
	"slices"

	"golang.org/x/tools/go/types/typeutil"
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
		Summary: "detects a context reassigned from itself inside a loop or a function literal",
		Documentation: "ctx = context.WithValue(ctx, key, value) inside a loop wraps the context once more on every iteration. Each layer keeps the previous one alive, so memory grows with the iteration count, and every ctx.Value lookup walks the whole chain, so lookups slow down too. With WithCancel or WithTimeout, every iteration also adds a child that its parent tracks until it is canceled. Derive the context into a variable declared inside the loop, or derive it once before the loop. The rule reports an assignment, inside a for or range loop, of the result of a call that returns a context.Context to a variable declared outside the loop, when the call is passed that same variable. An assignment is not reported when, earlier or later in the same iteration, the variable is set from an expression that does not mention it, or when a later statement always leaves the loop, following the language's terminating statements: a return, a panic, os.Exit, log.Fatal, runtime.Goexit or a test's Fatal, FailNow or Skip method, a goto, break or continue to a label outside the loop body other than a continue to the loop's own label, an unlabeled break outside a switch or select, and an if, switch or select whose branches all leave. The same holds for a function literal that derives a context it captures from outside and stores it back: every call of the literal, such as a middleware or a callback, adds a layer. A literal passed to (*sync.Once).Do, sync.OnceFunc, OnceValue, OnceValues or a test's Cleanup runs at most once and is not reported; one called where it is written, including with go or defer, is reported only when a loop around it repeats the call. A context field reached through a variable, as in s.ctx = context.WithValue(s.ctx, key, value), counts like a variable; s.ctx = s.root resets it, and so does assigning the variable itself, as in n = n.next. The rule is modeled on golangci-lint's fatcontext; unlike fatcontext it reports any call that returns a context, such as a tracer's Start, and a context passed as a value argument, and it skips literals that run once.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeForStmt, NodeRangeStmt, NodeFuncLit},
		Categories: []Category{CategoryPerformance},
		KnownLimitations: []string{
			"A field counts only when reached through a variable, as in s.ctx; a field of a field or of a call result is not tracked, and a use of the variable other than to select another field, such as passing it to a call, counts as mentioning the field.",
			"A function literal is reported wherever it is stored; one that is only ever called once, but not where it is written, is still reported.",
			"Some growing derivations are not reported: one followed by a conditional continue, or in a function literal a conditional return, before the statement that leaves or the later reset, and one followed by a break or labeled continue out of an inner loop when the context is declared outside an enclosing loop, which runs the inner loop again.",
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
	closure := false
	literalCalls := false
	switch scope := node.(type) {
	case *ast.ForStmt:
		body = scope.Body
	case *ast.RangeStmt:
		body = scope.Body
	case *ast.FuncLit:
		body = scope.Body
		closure = true
		literalCalls = true
		// A literal passed to a run-once API does not grow a chain. One
		// called where it is written runs once each time it is reached, so
		// it grows one only per iteration of a loop around it.
		invoked, runOnce := literalCall(ctx, scope)
		if runOnce {
			return nil, nil
		}
		if invoked {
			loop := enclosingLoop(contextParents(ctx), scope)
			if loop == nil {
				return nil, nil
			}
			node = loop
			literalCalls = false
		}
	default:
		return nil, fmt.Errorf(
			"context-grows-in-loop requires a loop or a function literal",
		)
	}
	walker := contextGrowthWalker{
		ctx: ctx,
		loop: node,
		closure: closure,
		literalCalls: literalCalls,
		innerLabels: loopBodyLabels(body),
		ownLabel: loopLabel(ctx.Syntax(), node),
	}
	walker.list(
		body.List,
		map[contextTarget]bool{},
		contextLater{resets: map[contextTarget]bool{}},
		false,
	)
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
	// ownLabel is the label of the loop itself, if any; continue to it
	// starts the next iteration rather than leaving.
	ownLabel string
	// closure marks a function literal body: each call continues from the
	// previous call's context, so leaving the body does not stop growth.
	closure bool
	// literalCalls words reports as growth per call of a function literal
	// rather than per loop iteration.
	literalCalls bool
	findings []Finding
	err error
}

// list walks one statement list. reset holds the variables assigned in this
// iteration from an expression that does not mention them; leavesAfter says
// the enclosing statements leave the loop once the list completes; inSwitch
// says an unlabeled break ends a switch or select rather than the loop.
func (w *contextGrowthWalker) list(
	statements []ast.Stmt,
	reset map[contextTarget]bool,
	later contextLater,
	inSwitch bool,
) {
	reset = maps.Clone(reset)
	for index, statement := range statements {
		if w.err != nil {
			return
		}
		current := contextLater{leaves: later.leaves, resets: maps.Clone(later.resets)}
		for _, following := range statements[index + 1:] {
			current.leaves = current.leaves || w.leavesLoop(following, inSwitch)
			if assignment, ok := following.(*ast.AssignStmt); ok {
				markContextResets(w.ctx.Info(), assignment, current.resets)
			}
		}
		w.statement(statement, reset, current, inSwitch)
	}
}

// contextLater is what happens after a statement in the same iteration: the
// loop is always left, or variables are always set afresh, either of which
// keeps a derivation from growing a chain across iterations.
type contextLater struct {
	leaves bool
	resets map[contextTarget]bool
}

func (w *contextGrowthWalker) statement(
	statement ast.Stmt,
	reset map[contextTarget]bool,
	later contextLater,
	inSwitch bool,
) {
	switch statement := statement.(type) {
	case *ast.AssignStmt:
		if !later.leaves {
			skipped := maps.Clone(reset)
			for object, resets := range later.resets {
				skipped[object] = skipped[object] || resets
			}
			w.err = appendContextGrowth(
				w.ctx,
				w.loop,
				w.literalCalls,
				statement,
				skipped,
				&w.findings,
			)
		}
		markContextResets(w.ctx.Info(), statement, reset)
	case *ast.BlockStmt:
		w.list(statement.List, reset, later, inSwitch)
	case *ast.LabeledStmt:
		w.statement(statement.Stmt, reset, later, inSwitch)
	case *ast.IfStmt:
		if statement.Init != nil {
			w.statement(statement.Init, reset, later, inSwitch)
		}
		w.list(statement.Body.List, reset, later, inSwitch)
		if statement.Else != nil {
			w.statement(statement.Else, reset, later, inSwitch)
		}
	case *ast.SwitchStmt:
		if statement.Init != nil {
			w.statement(statement.Init, reset, later, inSwitch)
		}
		w.clauses(statement.Body, reset, later)
	case *ast.TypeSwitchStmt:
		w.clauses(statement.Body, reset, later)
	case *ast.SelectStmt:
		w.clauses(statement.Body, reset, later)
	}
	// Nested loops report their own assignments, and function literals run
	// on their own schedule, so neither is walked.
}

func (w *contextGrowthWalker) clauses(
	body *ast.BlockStmt,
	reset map[contextTarget]bool,
	later contextLater,
) {
	for _, clause := range body.List {
		w.list(clauseBody(clause), reset, later, true)
	}
}

func clauseBody(clause ast.Stmt) []ast.Stmt {
	if caseClause, ok := clause.(*ast.CaseClause); ok {
		return caseClause.Body
	}
	return clause.(*ast.CommClause).Body
}

// exitFunctions never return to their caller.
var exitFunctions = map[string]bool{
	"os.Exit": true,
	"runtime.Goexit": true,
	"log.Fatal": true,
	"log.Fatalf": true,
	"log.Fatalln": true,
	"(*testing.common).Fatal": true,
	"(*testing.common).Fatalf": true,
	"(*testing.common).FailNow": true,
	"(*testing.common).Skip": true,
	"(*testing.common).Skipf": true,
	"(*testing.common).SkipNow": true,
	"(*log.Logger).Fatal": true,
	"(*log.Logger).Fatalf": true,
	"(*log.Logger).Fatalln": true,
}

// leavesLoop reports whether statement, once reached, always leaves the
// loop, following the language's terminating statements: a return, a panic
// or exit call, a goto, break or continue to a label outside the loop body,
// an unlabeled break outside a switch or select, a block that does, an if
// whose branches both do, and a switch or select whose clauses all do.
func (w *contextGrowthWalker) leavesLoop(statement ast.Stmt, inSwitch bool) bool {
	if w.closure {
		return false
	}
	switch statement := statement.(type) {
	case *ast.ReturnStmt:
		return true
	case *ast.BranchStmt:
		if statement.Label != nil {
			if statement.Tok == token.CONTINUE && statement.Label.Name == w.ownLabel {
				return false
			}
			return !w.innerLabels[statement.Label.Name]
		}
		return statement.Tok == token.BREAK && !inSwitch
	case *ast.ExprStmt:
		call, ok := ast.Unparen(statement.X).(*ast.CallExpr)
		if !ok {
			return false
		}
		if builtin, ok := w.ctx.Info().Uses[contextIdentifier(call.Fun)].(*types.Builtin);
			ok {
			return builtin.Name() == "panic"
		}
		function, _ := typeutil.Callee(w.ctx.Info(), call).(*types.Func)
		return function != nil && exitFunctions[function.FullName()]
	case *ast.LabeledStmt:
		return w.leavesLoop(statement.Stmt, inSwitch)
	case *ast.BlockStmt:
		return w.listLeaves(statement.List, inSwitch)
	case *ast.IfStmt:
		return statement.Else != nil &&
			w.listLeaves(statement.Body.List, inSwitch) &&
			w.leavesLoop(statement.Else, inSwitch)
	case *ast.SwitchStmt:
		return w.clausesLeave(statement.Body, true)
	case *ast.TypeSwitchStmt:
		return w.clausesLeave(statement.Body, true)
	case *ast.SelectStmt:
		return w.clausesLeave(statement.Body, false)
	}
	return false
}

func (w *contextGrowthWalker) listLeaves(statements []ast.Stmt, inSwitch bool) bool {
	return slices.ContainsFunc(
		statements,
		func(statement ast.Stmt) bool {
			return w.leavesLoop(statement, inSwitch)
		},
	)
}

// clausesLeave reports whether every clause leaves the loop; a switch also
// needs a default clause, while a select always runs one of its clauses.
func (w *contextGrowthWalker) clausesLeave(body *ast.BlockStmt, needsDefault bool) bool {
	hasDefault := false
	for _, clause := range body.List {
		if caseClause, ok := clause.(*ast.CaseClause); ok && caseClause.List == nil {
			hasDefault = true
		}
		if !w.listLeaves(clauseBody(clause), true) {
			return false
		}
	}
	return hasDefault || !needsDefault
}

// loopLabel returns the label of the labeled statement whose statement is
// loop, or "" when the loop has none.
func loopLabel(file *ast.File, loop ast.Node) string {
	label := ""
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			if labeled, ok := node.(*ast.LabeledStmt); ok && labeled.Stmt == loop {
				label = labeled.Label.Name
			}
			return label == ""
		},
	)
	return label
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

// contextTarget is a variable, or a field reached through a variable, that
// holds a context.
type contextTarget struct {
	base types.Object
	field types.Object
	// rebound marks the entry recording that base itself was assigned, which
	// replaces every field reached through it.
	rebound bool
}

// contextTargetOf returns the variable or the variable's field that
// expression names.
func contextTargetOf(info *types.Info, expression ast.Expr) (contextTarget, bool) {
	switch expression := ast.Unparen(expression).(type) {
	case *ast.Ident:
		object := info.Uses[expression]
		return contextTarget{base: object}, object != nil
	case *ast.SelectorExpr:
		base, isIdent := ast.Unparen(expression.X).(*ast.Ident)
		selection := info.Selections[expression]
		if !isIdent ||
			selection == nil ||
			selection.Kind() != types.FieldVal ||
			info.Uses[base] == nil {
			return contextTarget{}, false
		}
		return contextTarget{base: info.Uses[base], field: selection.Obj()}, true
	}
	return contextTarget{}, false
}

// mentionsTarget reports whether root mentions target. For a field, a
// selector of that field counts, and so does a use of the variable other
// than to select a different field.
func mentionsTarget(info *types.Info, root ast.Node, target contextTarget) bool {
	if target.field == nil {
		return mentionsObject(info, root, target.base)
	}
	otherField := make(map[*ast.Ident]bool)
	found := false
	ast.Inspect(
		root,
		func(node ast.Node) bool {
			selector, ok := node.(*ast.SelectorExpr)
			if !ok {
				return !found
			}
			base, isIdent := ast.Unparen(selector.X).(*ast.Ident)
			selection := info.Selections[selector]
			if !isIdent || info.Uses[base] != target.base || selection == nil {
				return true
			}
			if selection.Obj() == target.field {
				found = true
			} else if selection.Kind() == types.FieldVal {
				otherField[base] = true
			}
			return !found
		},
	)
	if found {
		return true
	}
	ast.Inspect(
		root,
		func(node ast.Node) bool {
			if identifier, ok := node.(*ast.Ident);
				ok &&
					info.Uses[identifier] == target.base &&
					!otherField[identifier] {
				found = true
			}
			return !found
		},
	)
	return found
}

// markContextResets records the targets an assignment sets from an
// expression that does not mention them, which starts them afresh.
func markContextResets(info *types.Info, assignment *ast.AssignStmt, reset map[contextTarget]bool) {
	if assignment.Tok != token.ASSIGN {
		return
	}
	for index, expression := range assignment.Lhs {
		target, ok := contextTargetOf(info, expression)
		if !ok {
			continue
		}
		value := assignment.Rhs[0]
		if len(assignment.Rhs) == len(assignment.Lhs) {
			value = assignment.Rhs[index]
		}
		reset[target] = reset[target] || !mentionsTarget(info, value, target)
		if target.field == nil {
			// Assigning the variable rebinds every field reached through it,
			// as in n = n.next.
			reset[contextTarget{base: target.base, rebound: true}] = true
		}
	}
}

// appendContextGrowth reports an assignment that derives a context from a
// variable or field held outside scope, a loop or a function literal, and
// stores it back there.
func appendContextGrowth(
	ctx *TypesContext,
	scope ast.Node,
	closure bool,
	assignment *ast.AssignStmt,
	reset map[contextTarget]bool,
	findings *[]Finding,
) error {
	if assignment.Tok != token.ASSIGN || len(assignment.Rhs) != 1 {
		return nil
	}
	call, ok := ast.Unparen(assignment.Rhs[0]).(*ast.CallExpr)
	if !ok {
		return nil
	}
	target, ok := contextTargetOf(ctx.Info(), assignment.Lhs[0])
	if !ok ||
		reset[target] ||
		(target.field != nil && reset[contextTarget{base: target.base, rebound: true}]) ||
		!isContextType(ctx.Info().TypeOf(assignment.Lhs[0])) ||
		(target.base.Pos() >= scope.Pos() && target.base.Pos() < scope.End()) {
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
		argumentTarget, isTarget := contextTargetOf(ctx.Info(), argument)
		passed = passed || (isTarget && argumentTarget == target)
	}
	if !passed {
		return nil
	}
	range_, err := ctx.Range(assignment)
	if err != nil {
		return err
	}
	name := types.ExprString(ast.Unparen(assignment.Lhs[0]))
	finding := Finding{
		MessageKey: "context-grows-in-loop",
		Message: name +
			" is derived from itself on every iteration, so its chain grows with the loop",
		Range: range_,
		Help: "derive the context into a variable declared inside the loop",
	}
	if closure {
		finding.Message = name +
			" is derived from itself on every call of the function literal, so its chain grows with each call"
		finding.Help = "derive the context into a variable declared inside the function literal"
	}
	*findings = append(*findings, finding)
	return nil
}

// runOnceCallees take a function and call it at most once.
var runOnceCallees = map[string]bool{
	"(*sync.Once).Do": true,
	"sync.OnceFunc": true,
	"sync.OnceValue": true,
	"sync.OnceValues": true,
	"(*testing.common).Cleanup": true,
}

// contextParents maps each node of the file to its parent.
func contextParents(ctx *TypesContext) map[ast.Node]ast.Node {
	return ctx.memoized(
		"context-grows-in-loop-parents",
		func() any {
			parents := make(map[ast.Node]ast.Node)
			var stack []ast.Node
			ast.Inspect(
				ctx.Syntax(),
				func(node ast.Node) bool {
					if node == nil {
						stack = stack[:len(stack) - 1]
						return false
					}
					if len(stack) > 0 {
						parents[node] = stack[len(stack) - 1]
					}
					stack = append(stack, node)
					return true
				},
			)
			return parents
		},
	).(map[ast.Node]ast.Node)
}

// literalCall reports how literal is called where it is written: invoked
// says it is called there, including with go or defer, and runOnce says it
// is passed straight to an API, such as (*sync.Once).Do, that calls it at
// most once.
func literalCall(ctx *TypesContext, literal *ast.FuncLit) (invoked, runOnce bool) {
	call, ok := contextParents(ctx)[literal].(*ast.CallExpr)
	if !ok {
		return false, false
	}
	if ast.Unparen(call.Fun) == literal {
		return true, false
	}
	callee, _ := typeutil.Callee(ctx.Info(), call).(*types.Func)
	return false, callee != nil && runOnceCallees[callee.FullName()]
}

// enclosingLoop returns the nearest loop around node inside the same
// function, or nil.
func enclosingLoop(parents map[ast.Node]ast.Node, node ast.Node) ast.Node {
	for current := parents[node]; current != nil; current = parents[current] {
		switch current.(type) {
		case *ast.ForStmt, *ast.RangeStmt:
			return current
		case *ast.FuncLit, *ast.FuncDecl:
			return nil
		}
	}
	return nil
}
