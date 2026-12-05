package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"path/filepath"
	"strings"
)

type uncancellableLoopRule struct{}

// NewUncancellableLoopRule constructs the rule for endless blocking loops
// that ignore the function's context.
func NewUncancellableLoopRule() Rule {
	return uncancellableLoopRule{}
}

func (uncancellableLoopRule) Metadata() Metadata {
	includeTestsDefault := BooleanOption(false)
	return Metadata{
		ID: "uncancellable-loop",
		Summary: "detects endless blocking loops that ignore the function's context",
		Documentation: "A function that takes a context.Context promises to stop when the context is canceled. An endless for loop that blocks on each iteration, receiving from a channel, sending, selecting or sleeping, but never looks at any context keeps running after cancellation, holds its goroutine and resources until the process exits, and makes shutdown wait for a timeout. Check ctx.Done() in a select or ctx.Err() on each iteration, or pass the context to the blocking call.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl, NodeFuncLit},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		Options: []OptionMetadata{
			{
				Name: "include-tests",
				Summary: "report loops in files whose base name ends in _test.go",
				Kind: OptionBoolean,
				Default: &includeTestsDefault,
			},
		},
		KnownLimitations: []string{
			"Only for loops without a condition, in functions with a context.Context parameter, are checked; range loops, such as ranging over a channel until it is closed, and loops with a condition are not. A loop nested in a reported loop is not reported again.",
			"A loop counts as context-aware when it uses any value of type context.Context, including passing one to a call that may ignore it, a variable or field assigned from a context's Done method, or a call to a local function variable whose literal uses a context. A function literal inside the loop counts only when the loop calls it directly.",
			"A loop that receives with the comma-ok form, as in v, ok := <-ch, notices when the channel closes, like a range over it, and is not reported.",
			"A loop counts as blocking when its body, outside nested function literals, receives from or sends on a channel outside a select with a default case, has a select without a default case, or calls time.Sleep. Statements in a list that always ends in return, panic, goto or a break out of the loop run once and don't count. Other blocking calls, such as network reads, are not recognized.",
			"Test files are excluded by default; include-tests enables the same check for tests.",
			"No fix is offered because the right cancellation check is a program decision.",
		},
		Examples: []Example{
			{
				Title: "Stop the loop on cancellation",
				Incorrect: "func poll(ctx context.Context, jobs <-chan Job) {\n\tfor {\n\t\thandle(<-jobs)\n\t}\n}",
				Correct: "func poll(ctx context.Context, jobs <-chan Job) {\n\tfor {\n\t\tselect {\n\t\tcase job := <-jobs:\n\t\t\thandle(job)\n\t\tcase <-ctx.Done():\n\t\t\treturn\n\t\t}\n\t}\n}",
			},
		},
	}
}

func (uncancellableLoopRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	info, body, err := uncancellableFunction(ctx, node, "uncancellable-loop")
	if err != nil || body == nil {
		return nil, err
	}
	includeTests, found := ctx.BooleanOption("include-tests")
	if !found {
		return nil, fmt.Errorf("uncancellable-loop requires the include-tests option")
	}
	if ctx.File() != nil &&
		!includeTests &&
		strings.HasSuffix(filepath.Base(ctx.File().Path()), "_test.go") {
		return nil, nil
	}
	aware := uncancellableAware(info, ctx.Syntax())
	findings := make([]Finding, 0)
	var walkErr error
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if walkErr != nil {
				return false
			}
			switch value := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.ForStmt:
				if value.Cond != nil ||
					uncancellableCloseAware(value.Body) ||
					!uncancellableBlocksList(info, value.Body.List, true) ||
					uncancellableUsesContext(info, aware, value) {
					return true
				}
				range_, err := ctx.TokenRange(value.For)
				if err != nil {
					walkErr = err
					return false
				}
				findings = append(
					findings,
					Finding{
						MessageKey: "uncancellable-loop",
						Message: "this endless loop blocks on every iteration but never checks a context, so it keeps running after the function's context is canceled",
						Range: range_,
						Help: "check ctx.Done() in a select or ctx.Err() on each iteration",
					},
				)
				// A loop nested in this one is part of the same report.
				return false
			}
			return true
		},
	)
	if walkErr != nil {
		return nil, walkErr
	}
	return findings, nil
}

// uncancellableAwareSet holds the objects that observe a context: values
// assigned from a context's Done method count when used, and local function
// variables whose literal observes a context count when called.
type uncancellableAwareSet struct {
	done map[types.Object]bool
	calls map[types.Object]bool
}

// called reports whether a call invokes a function variable whose literal
// observes a context.
func (set uncancellableAwareSet) called(info *types.Info, call *ast.CallExpr) bool {
	identifier, ok := ast.Unparen(call.Fun).(*ast.Ident)
	return ok && set.calls[info.Uses[identifier]]
}

// uncancellableAware returns the objects whose use observes a context: the
// variables and fields a file assigns from a context's Done method, and the
// local function variables whose literal uses a context or such an object.
func uncancellableAware(info *types.Info, file *ast.File) uncancellableAwareSet {
	aware := uncancellableAwareSet{
		done: make(map[types.Object]bool),
		calls: make(map[types.Object]bool),
	}
	if file == nil {
		return aware
	}
	target := func(expression ast.Expr) types.Object {
		switch value := ast.Unparen(expression).(type) {
		case *ast.Ident:
			if object := info.Defs[value]; object != nil {
				return object
			}
			return info.Uses[value]
		case *ast.SelectorExpr:
			if selection := info.Selections[value];
				selection != nil && selection.Kind() == types.FieldVal {
				return fieldOrigin(selection.Obj())
			}
		}
		return nil
	}
	doneCall := func(expression ast.Expr) bool {
		call, ok := ast.Unparen(expression).(*ast.CallExpr)
		if !ok {
			return false
		}
		selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
		return ok &&
			selector.Sel.Name == "Done" &&
			uncancellableContext(info.TypeOf(selector.X))
	}
	for changed := true; changed; {
		changed = false
		mark := func(set map[types.Object]bool, object types.Object) {
			if object != nil && !set[object] {
				set[object] = true
				changed = true
			}
		}
		ast.Inspect(
			file,
			func(node ast.Node) bool {
				switch value := node.(type) {
				case *ast.AssignStmt:
					if len(value.Lhs) != len(value.Rhs) {
						return true
					}
					for index, right := range value.Rhs {
						if doneCall(right) {
							mark(aware.done, target(value.Lhs[index]))
						}
						if literal, ok := ast.Unparen(right).(*ast.FuncLit);
							ok &&
								uncancellableObserves(
									info,
									aware,
									literal.Body,
								) {
							mark(aware.calls, target(value.Lhs[index]))
						}
					}
				case *ast.ValueSpec:
					for index, name := range value.Names {
						if index < len(value.Values) &&
							doneCall(value.Values[index]) {
							mark(aware.done, info.Defs[name])
						}
					}
				case *ast.KeyValueExpr:
					if key, ok := value.Key.(*ast.Ident);
						ok && doneCall(value.Value) {
						if field, ok := info.Uses[key].(*types.Var);
							ok && field.IsField() {
							mark(aware.done, fieldOrigin(field))
						}
					}
				}
				return true
			},
		)
	}
	return aware
}

// uncancellableObserves reports whether a node uses a context value or an
// aware object, entering function literals.
func uncancellableObserves(info *types.Info, aware uncancellableAwareSet, node ast.Node) bool {
	found := false
	ast.Inspect(
		node,
		func(inner ast.Node) bool {
			if found {
				return false
			}
			switch value := inner.(type) {
			case *ast.CallExpr:
				found = aware.called(info, value)
			case *ast.Ident:
				found = aware.done[info.Uses[value]]
			case *ast.SelectorExpr:
				if selection := info.Selections[value];
					selection != nil && selection.Kind() == types.FieldVal {
					found = aware.done[fieldOrigin(selection.Obj())]
				}
			}
			if expression, ok := inner.(ast.Expr);
				ok && uncancellableContext(info.TypeOf(expression)) {
				found = true
			}
			return !found
		},
	)
	return found
}

// uncancellableCloseAware reports whether a loop body receives with the
// comma-ok form, which notices that the channel closed.
func uncancellableCloseAware(body *ast.BlockStmt) bool {
	found := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if found {
				return false
			}
			if _, literal := node.(*ast.FuncLit); literal {
				return false
			}
			assign, ok := node.(*ast.AssignStmt)
			if !ok || len(assign.Lhs) != 2 || len(assign.Rhs) != 1 {
				return true
			}
			receive, ok := ast.Unparen(assign.Rhs[0]).(*ast.UnaryExpr)
			found = ok && receive.Op == token.ARROW
			return !found
		},
	)
	return found
}

// uncancellableFunction returns the body of a function declaration or
// literal that has a context.Context parameter.
func uncancellableFunction(
	ctx *TypesContext,
	node ast.Node,
	rule string,
) (*types.Info, *ast.BlockStmt, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, nil, fmt.Errorf("%s requires type information", rule)
	}
	var signature *ast.FuncType
	var body *ast.BlockStmt
	switch value := node.(type) {
	case *ast.FuncDecl:
		signature, body = value.Type, value.Body
	case *ast.FuncLit:
		signature, body = value.Type, value.Body
	default:
		return nil, nil, fmt.Errorf("%s requires a function", rule)
	}
	if body == nil || signature.Params == nil {
		return nil, nil, nil
	}
	info := ctx.Info()
	for _, field := range signature.Params.List {
		if uncancellableContext(info.TypeOf(field.Type)) {
			return info, body, nil
		}
	}
	return nil, nil, nil
}

func uncancellableContext(type_ types.Type) bool {
	named, _ := types.Unalias(type_).(*types.Named)
	return named != nil &&
		named.Obj().Pkg() != nil &&
		named.Obj().Pkg().Path() == "context" &&
		named.Obj().Name() == "Context"
}

// uncancellableBlocksList reports whether a statement list can block on
// each iteration. A list that always ends in return, panic, goto, or a break
// that leaves the loop runs at most once, so its operations don't count.
func uncancellableBlocksList(info *types.Info, statements []ast.Stmt, breakLeavesLoop bool) bool {
	if len(statements) != 0 &&
		uncancellableLeaves(info, statements[len(statements) - 1], breakLeavesLoop) {
		return false
	}
	for _, statement := range statements {
		if uncancellableBlocksStatement(info, statement, breakLeavesLoop) {
			return true
		}
	}
	return false
}

func uncancellableLeaves(info *types.Info, statement ast.Stmt, breakLeavesLoop bool) bool {
	switch value := statement.(type) {
	case *ast.ReturnStmt:
		return true
	case *ast.BranchStmt:
		return value.Tok == token.GOTO ||
			value.Tok == token.BREAK && (breakLeavesLoop || value.Label != nil)
	case *ast.ExprStmt:
		call, ok := ast.Unparen(value.X).(*ast.CallExpr)
		if !ok {
			return false
		}
		identifier, ok := ast.Unparen(call.Fun).(*ast.Ident)
		if !ok {
			return false
		}
		builtin, _ := info.Uses[identifier].(*types.Builtin)
		return builtin != nil && builtin.Name() == "panic"
	}
	return false
}

func uncancellableBlocksStatement(info *types.Info, statement ast.Stmt, breakLeavesLoop bool) bool {
	switch value := statement.(type) {
	case nil:
		return false
	case *ast.SendStmt:
		return true
	case *ast.BlockStmt:
		return uncancellableBlocksList(info, value.List, breakLeavesLoop)
	case *ast.LabeledStmt:
		return uncancellableBlocksStatement(info, value.Stmt, breakLeavesLoop)
	case *ast.IfStmt:
		return uncancellableBlocksStatement(info, value.Init, breakLeavesLoop) ||
			uncancellableBlocksExpression(info, value.Cond) ||
			uncancellableBlocksList(info, value.Body.List, breakLeavesLoop) ||
			uncancellableBlocksStatement(info, value.Else, breakLeavesLoop)
	case *ast.ForStmt:
		return uncancellableBlocksExpression(info, value.Cond) ||
			uncancellableBlocksList(info, value.Body.List, false)
	case *ast.RangeStmt:
		return uncancellableBlocksList(info, value.Body.List, false)
	case *ast.SwitchStmt:
		for _, clause := range value.Body.List {
			if uncancellableBlocksList(info, clause.(*ast.CaseClause).Body, false) {
				return true
			}
		}
		return uncancellableBlocksExpression(info, value.Tag)
	case *ast.TypeSwitchStmt:
		for _, clause := range value.Body.List {
			if uncancellableBlocksList(info, clause.(*ast.CaseClause).Body, false) {
				return true
			}
		}
		return false
	case *ast.SelectStmt:
		hasDefault := false
		for _, clause := range value.Body.List {
			if clause.(*ast.CommClause).Comm == nil {
				hasDefault = true
			}
		}
		if !hasDefault {
			return true
		}
		// A select with a default never waits; only its case bodies can.
		for _, clause := range value.Body.List {
			if uncancellableBlocksList(info, clause.(*ast.CommClause).Body, false) {
				return true
			}
		}
		return false
	case *ast.DeferStmt, *ast.GoStmt:
		return false
	}
	return uncancellableBlocksExpression(info, statement)
}

// uncancellableBlocksExpression reports whether a node receives from a
// channel or calls time.Sleep outside function literals.
func uncancellableBlocksExpression(info *types.Info, node ast.Node) bool {
	if node == nil {
		return false
	}
	blocks := false
	ast.Inspect(
		node,
		func(inner ast.Node) bool {
			if blocks {
				return false
			}
			switch value := inner.(type) {
			case *ast.FuncLit:
				return false
			case *ast.UnaryExpr:
				blocks = value.Op == token.ARROW
			case *ast.CallExpr:
				if selector, ok := ast.Unparen(value.Fun).(*ast.SelectorExpr); ok {
					function, _ := info.Uses[selector.Sel].(*types.Func)
					blocks = function != nil &&
						function.Pkg() != nil &&
						function.Pkg().Path() == "time" &&
						function.Name() == "Sleep"
				}
			}
			return !blocks
		},
	)
	return blocks
}

// uncancellableUsesContext reports whether a loop observes a context. A
// function literal counts only when the loop calls it directly.
func uncancellableUsesContext(
	info *types.Info,
	aware uncancellableAwareSet,
	loop *ast.ForStmt,
) bool {
	uses := false
	ast.Inspect(
		loop,
		func(node ast.Node) bool {
			if uses {
				return false
			}
			switch value := node.(type) {
			case *ast.CallExpr:
				if literal, ok := ast.Unparen(value.Fun).(*ast.FuncLit); ok {
					uses = uncancellableObserves(info, aware, literal.Body)
					for _, argument := range value.Args {
						if !uses {
							uses = uncancellableUsesExpression(
								info,
								aware,
								argument,
							)
						}
					}
					return false
				}
				uses = aware.called(info, value)
			case *ast.FuncLit:
				return false
			case *ast.Ident:
				uses = aware.done[info.Uses[value]]
			case *ast.SelectorExpr:
				if selection := info.Selections[value];
					selection != nil && selection.Kind() == types.FieldVal {
					uses = aware.done[fieldOrigin(selection.Obj())]
				}
			}
			if expression, ok := node.(ast.Expr);
				ok && uncancellableContext(info.TypeOf(expression)) {
				uses = true
			}
			return !uses
		},
	)
	return uses
}

// uncancellableUsesExpression reports whether an expression outside function
// literals observes a context.
func uncancellableUsesExpression(
	info *types.Info,
	aware uncancellableAwareSet,
	expression ast.Expr,
) bool {
	return uncancellableUsesContext(
		info,
		aware,
		&ast.ForStmt{Body: &ast.BlockStmt{List: []ast.Stmt{&ast.ExprStmt{X: expression}}}},
	)
}
