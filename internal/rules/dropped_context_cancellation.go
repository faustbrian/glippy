package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"strings"
)

type droppedContextCancellationRule struct{}

// NewDroppedContextCancellationRule constructs the rule for returns of a new
// error on a path where the context is known to be done.
func NewDroppedContextCancellationRule() Rule {
	return droppedContextCancellationRule{}
}

func (droppedContextCancellationRule) Metadata() Metadata {
	return Metadata{
		ID: "dropped-context-cancellation",
		Summary: "detects new errors returned where the context is known to be done, dropping ctx.Err()",
		Documentation: "After <-ctx.Done(), or inside if ctx.Err() != nil or if errors.Is(ctx.Err(), context.Canceled), the operation failed because its caller gave up or its deadline passed. Returning errors.New(\"stopped\") or a package sentinel there drops that fact: errors.Is(err, context.Canceled) is false up the stack, so a client hang-up is logged, counted and alerted on as a server failure, and retry logic cannot tell a deadline from a real fault. Return ctx.Err() or context.Cause(ctx), or wrap it with fmt.Errorf(\"...: %w\", ctx.Err()).",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl, NodeFuncLit},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only the operation's context counts: a context.Context parameter of the function, the Context of an *http.Request parameter the function neither reassigns nor overwrites through *X of type http.Request or a Request field, or a variable declared in the function and assigned once from one of those, from an alias of one, or from context.WithCancel, WithCancelCause or WithValue applied to one, so c := ctx, ctx := r.Context() and chains of such aliases count. A parameter the function reassigns counts only when every reassignment that may run before the read derives it with one of those functions from itself or another operation context, as in ctx = context.WithValue(ctx, k, v); one reassigned to anything else, such as context.Background() when it is nil or a WithTimeout budget, does not. A reassignment may run before a read when it comes earlier in the function, when a for or range loop encloses both, or when the function uses goto, so a check before ctx, span := startSpan(ctx) still counts. A callee that overwrites *r is out of reach, so such a request still counts. A captured or package-level variable does not count, because it may be read before the function assigns it. A variable assigned more than once or whose address is taken does not count, even when every value it holds is the operation's, and neither does an alias whose chain passes through such a variable. A context with its own deadline from WithTimeout, WithDeadline, WithTimeoutCause or WithDeadlineCause does not count, nor does an alias of one: when it is done, either its own budget ran out or the caller gave up, its Err() cannot tell which, and a function may rightly report the expiry of its own budget as its own timeout; a condition that also checks the operation's context, as in budget.Err() != nil && ctx.Err() != nil, tells them apart and counts. Neither does a then branch whose condition has X.Err() == nil for any context.Context X as an operand of its && chain, as in ctx.Err() != nil && budget.Err() == nil. A context from WithCancel counts even when the function cancels it itself, so a function that stops its own work that way and returns a package error is reported. A component's own lifetime context, such as a struct field or the result of a method other than (*http.Request).Context, does not, because when it is done the component is closed and returning a package error such as ErrClosed is right.",
			"A path counts as cancelled only inside the body of a select case that receives from the Done method of context.Context, or inside the then branch of an if whose condition, or one operand of && in it, is v != nil, a comparison of v with context.Canceled or context.DeadlineExceeded, or errors.Is with v as the error and one of them as the target, where v is the operation context's Err() or context.Cause, a variable the if's init statement assigns from one of them, or a variable the function declares and assigns only once, from one of them. Any other error, such as one a call returned, may come from the function's own WithTimeout budget or from a budget inside the callee, so errors.Is(err, context.DeadlineExceeded) or err == context.Canceled alone does not count, whatever the function passed to the call, even when the callee's error does reflect the caller's cancellation; a condition that also checks ctx.Err() != nil counts, and so does such a check nested inside a cancelled branch. A variable assigned from ctx.Err() more than once, captured by a closure or whose address is taken is not followed, so a check of it is missed. Code after such a statement, and branches of || conditions, are not treated as cancelled.",
			"Only the last result of a return in a function whose last result is error is checked, and only when it is a new error: a call to errors.New, a call to fmt.Errorf that wraps nothing with %w, or a package-level error variable other than context.Canceled and context.DeadlineExceeded. nil, local variables, other calls and composite literals are not reported, because they may carry the cause.",
			"Test files are not checked, because fakes there return made-up errors on purpose.",
			"Public boundaries that map every failure to a package-owned error, such as an HTTP handler returning ErrUnavailable, drop the cause on purpose; that is why the rule is opt-in, and such a boundary is worth a suppression that says so.",
			"Function literals are checked as functions of their own; a return inside one is not on the enclosing function's cancelled path, and the context a closure captures from the enclosing function, or an alias of it taken inside the closure, is not its operation's context.",
			"No fix is offered: whether to return ctx.Err(), context.Cause(ctx) or a wrapped error is a design decision.",
		},
		Examples: []Example{
			{
				Title: "Return the context's error",
				Incorrect: "select {\ncase <-ctx.Done():\n\treturn errors.New(\"worker stopped\")\ncase job := <-jobs:\n\treturn run(job)\n}",
				Correct: "select {\ncase <-ctx.Done():\n\treturn fmt.Errorf(\"worker stopped: %w\", ctx.Err())\ncase job := <-jobs:\n\treturn run(job)\n}",
			},
		},
	}
}

func (droppedContextCancellationRule) RunTypes(
	ctx *TypesContext,
	node ast.Node,
) ([]Finding, error) {
	declaration, isDeclaration := node.(*ast.FuncDecl)
	literal, isLiteral := node.(*ast.FuncLit)
	if ctx == nil || ctx.Info() == nil || !isDeclaration && !isLiteral {
		return nil, fmt.Errorf(
			"dropped-context-cancellation requires a function and type information",
		)
	}
	var body *ast.BlockStmt
	var functionType types.Type
	if isDeclaration {
		body = declaration.Body
		if object := ctx.Info().Defs[declaration.Name]; object != nil {
			functionType = object.Type()
		}
	} else {
		body, functionType = literal.Body, ctx.Info().TypeOf(literal)
	}
	if strings.HasSuffix(ctx.File().Path(), "_test.go") {
		return nil, nil
	}
	info := ctx.Info()
	signature, _ := functionType.(*types.Signature)
	if body == nil ||
		signature == nil ||
		signature.Results().Len() == 0 ||
		!types.Identical(
			signature.Results().At(signature.Results().Len() - 1).Type(),
			types.Universe.Lookup("error").Type(),
		) {
		return nil, nil
	}
	walker := cancellationWalker{
		ctx: ctx,
		info: info,
		body: body,
		parameters: make(map[types.Object]bool),
		findings: make([]Finding, 0),
	}
	for index := range signature.Params().Len() {
		walker.parameters[signature.Params().At(index)] = true
	}
	walker.walk(body, false)
	if walker.failure != nil {
		return nil, walker.failure
	}
	return walker.findings, nil
}

type cancellationWalker struct {
	ctx *TypesContext
	info *types.Info
	body *ast.BlockStmt
	// parameters holds the function's parameters; only the context the
	// caller passed in, or one derived from it, carries the caller's
	// cancellation.
	parameters map[types.Object]bool
	findings []Finding
	failure error
}

// walk visits a node, knowing whether the context is done on every path to
// it.
func (w *cancellationWalker) walk(node ast.Node, cancelled bool) {
	if node == nil || w.failure != nil {
		return
	}
	switch node := node.(type) {
	case *ast.FuncLit:
		return
	case *ast.SelectStmt:
		for _, statement := range node.Body.List {
			// A select body holds only communication clauses.
			clause, _ := statement.(*ast.CommClause)
			w.walk(clause.Comm, cancelled)
			inner := cancelled || w.receivesDone(clause.Comm)
			for _, statement := range clause.Body {
				w.walk(statement, inner)
			}
		}
		return
	case *ast.IfStmt:
		w.walk(node.Init, cancelled)
		w.walk(node.Cond, cancelled)
		w.walk(node.Body, cancelled || w.cancelledCondition(node.Init, node.Cond))
		w.walk(node.Else, cancelled)
		return
	case *ast.ReturnStmt:
		if cancelled && len(node.Results) > 0 {
			w.check(node.Results[len(node.Results) - 1])
		}
	}
	ast.Inspect(
		node,
		func(child ast.Node) bool {
			if child == node {
				return true
			}
			if child != nil {
				w.walk(child, cancelled)
			}
			return false
		},
	)
}

// check reports a returned error that is new on a cancelled path.
func (w *cancellationWalker) check(result ast.Expr) {
	kind := w.newError(ast.Unparen(result))
	if kind == "" {
		return
	}
	range_, err := w.ctx.Range(result)
	if err != nil {
		w.failure = err
		return
	}
	w.findings = append(
		w.findings,
		Finding{
			MessageKey: "dropped-cancellation",
			Message: fmt.Sprintf(
				"the context is done here, but %s drops ctx.Err()",
				kind,
			),
			Range: range_,
			Help: "return ctx.Err() or context.Cause(ctx), or wrap it with %w",
		},
	)
}

// newError describes a returned expression that cannot carry the context's
// error, or returns "" when it may.
func (w *cancellationWalker) newError(result ast.Expr) string {
	switch result := result.(type) {
	case *ast.CallExpr:
		switch {
		case isStandardFunction(w.info, result.Fun, "errors", "New"):
			return "errors.New"
		case isStandardFunction(w.info, result.Fun, "fmt", "Errorf") &&
			!w.wrapsAnError(result):
			return "fmt.Errorf without %w"
		}
	case *ast.Ident, *ast.SelectorExpr:
		variable := sentinelVariable(w.info, result)
		if variable != nil && !isContextSentinel(variable) {
			return variable.Name()
		}
	}
	return ""
}

// wrapsAnError reports whether a fmt.Errorf call may wrap an error with %w:
// its format is not constant, cannot be parsed, or has a %w directive.
func (w *cancellationWalker) wrapsAnError(call *ast.CallExpr) bool {
	if len(call.Args) == 0 || call.Ellipsis.IsValid() {
		return true
	}
	value := w.info.Types[call.Args[0]].Value
	if value == nil || value.Kind() != constant.String {
		return true
	}
	directives, ok := formatDirectives(constant.StringVal(value))
	if !ok {
		return true
	}
	for _, directive := range directives {
		if directive.verb == 'w' {
			return true
		}
	}
	return false
}

// receivesDone reports whether a select case receives from the Done
// channel of a context.Context.
func (w *cancellationWalker) receivesDone(comm ast.Stmt) bool {
	var expression ast.Expr
	switch comm := comm.(type) {
	case *ast.ExprStmt:
		expression = comm.X
	case *ast.AssignStmt:
		// A receive case assigns from exactly one receive expression.
		expression = comm.Rhs[0]
	}
	receive, ok := ast.Unparen(expression).(*ast.UnaryExpr)
	if !ok || receive.Op != token.ARROW {
		return false
	}
	return w.isContextMethodCall(receive.X, "Done")
}

// cancelledCondition reports whether an if's then branch runs only when the
// context is done or an error is a context cancellation.
func (w *cancellationWalker) cancelledCondition(init ast.Stmt, condition ast.Expr) bool {
	switch condition := ast.Unparen(condition).(type) {
	case *ast.BinaryExpr:
		switch condition.Op {
		case token.LAND:
			// A conjunct anywhere in the chain that the operation's context
			// is not done, as in errors.Is(waitCtx.Err(),
			// context.DeadlineExceeded) && ctx.Err() == nil, means an inner
			// budget ran out, not the caller's.
			conjuncts := andOperands(condition)
			for _, conjunct := range conjuncts {
				if w.contextLive(conjunct) {
					return false
				}
			}
			for _, conjunct := range conjuncts {
				if w.cancelledCondition(init, conjunct) {
					return true
				}
			}
			return false
		case token.EQL:
			return w.isContextSentinelExpression(condition.X) &&
				w.operationErr(init, condition.Y) ||
				w.isContextSentinelExpression(condition.Y) &&
					w.operationErr(init, condition.X)
		case token.NEQ:
			for _, pair := range
				[][2]ast.Expr{
					{condition.X, condition.Y},
					{condition.Y, condition.X},
				} {
				if !isNilIdentifier(w.info, pair[1]) {
					continue
				}
				if w.operationErr(init, pair[0]) {
					return true
				}
			}
		}
	case *ast.CallExpr:
		return isStandardFunction(w.info, condition.Fun, "errors", "Is") &&
			len(condition.Args) == 2 &&
			w.isContextSentinelExpression(condition.Args[1]) &&
			w.operationErr(init, condition.Args[0])
	}
	return false
}

// operationErr reports whether an error is non-nil only once the
// operation's context is done: X.Err() or context.Cause(X) for the
// operation's context X, a variable the if's init statement assigns from
// one of them, or a variable the function declares and assigns only once,
// from one of them. Any other error, such as one a call returned, may come
// from a timeout budget of the function or of a callee, so matching a
// context sentinel does not show that the operation's context is done.
func (w *cancellationWalker) operationErr(init ast.Stmt, expression ast.Expr) bool {
	return w.doneValue(expression) ||
		w.assignedFromContextErr(init, expression) ||
		w.assignedOnceFromDoneValue(expression)
}

// doneValue reports whether an expression is X.Err() or context.Cause(X)
// for the operation's context X; both are nil until X is done.
func (w *cancellationWalker) doneValue(expression ast.Expr) bool {
	call, ok := ast.Unparen(expression).(*ast.CallExpr)
	return w.isContextMethodCall(expression, "Err") ||
		ok &&
			isStandardFunction(w.info, call.Fun, "context", "Cause") &&
			len(call.Args) == 1 &&
			w.isOperationContext(call.Args[0], 0)
}

// assignedOnceFromDoneValue reports whether an identifier names a
// variable the function declares and assigns only once, from X.Err() or
// context.Cause(X) of the operation's context. Its one assignment is its
// declaration, which runs before every read in its scope, and goto cannot
// jump over it, so a non-nil value shows that the context was done when
// it was assigned. A captured variable, one assigned again or one whose
// address is taken does not count.
func (w *cancellationWalker) assignedOnceFromDoneValue(expression ast.Expr) bool {
	identifier, ok := ast.Unparen(expression).(*ast.Ident)
	if !ok {
		return false
	}
	variable, _ := w.info.Uses[identifier].(*types.Var)
	assignments, unaliased := assignedValues(w.info, w.body, variable)
	return unaliased &&
		variable != nil &&
		w.body.Pos() <= variable.Pos() &&
		variable.Pos() < w.body.End() &&
		len(assignments) == 1 &&
		w.doneValue(assignments[0].value)
}

// isContextErr reports whether an expression is X.Err() for any
// context.Context X.
func (w *cancellationWalker) isContextErr(expression ast.Expr) bool {
	call, ok := ast.Unparen(expression).(*ast.CallExpr)
	if !ok || len(call.Args) != 0 {
		return false
	}
	selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok {
		return false
	}
	method, ok := w.info.Uses[selector.Sel].(*types.Func)
	return ok &&
		method.Pkg() != nil &&
		method.Pkg().Path() == "context" &&
		method.Name() == "Err"
}

// contextLive reports whether a condition is X.Err() == nil for any
// context.Context X. A live budget or reassigned parameter means the
// operation's own cancellation did not end this path either.
func (w *cancellationWalker) contextLive(condition ast.Expr) bool {
	comparison, ok := ast.Unparen(condition).(*ast.BinaryExpr)
	if !ok || comparison.Op != token.EQL {
		return false
	}
	return isNilIdentifier(w.info, comparison.Y) && w.isContextErr(comparison.X) ||
		isNilIdentifier(w.info, comparison.X) && w.isContextErr(comparison.Y)
}

// assignedFromContextErr reports whether an if's init statement assigns the
// identifier from X.Err() of a context.Context.
func (w *cancellationWalker) assignedFromContextErr(init ast.Stmt, expression ast.Expr) bool {
	identifier, ok := ast.Unparen(expression).(*ast.Ident)
	assign, isAssign := init.(*ast.AssignStmt)
	if !ok || !isAssign || len(assign.Lhs) != len(assign.Rhs) {
		return false
	}
	object := w.info.ObjectOf(identifier)
	for index, name := range assign.Lhs {
		target, ok := name.(*ast.Ident)
		if ok && object != nil && w.info.ObjectOf(target) == object {
			return w.doneValue(assign.Rhs[index])
		}
	}
	return false
}

// isContextMethodCall reports whether an expression calls the named method
// of context.Context.
func (w *cancellationWalker) isContextMethodCall(expression ast.Expr, name string) bool {
	call, ok := ast.Unparen(expression).(*ast.CallExpr)
	if !ok || len(call.Args) != 0 {
		return false
	}
	selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok {
		return false
	}
	method, ok := w.info.Uses[selector.Sel].(*types.Func)
	return ok &&
		method.Pkg() != nil &&
		method.Pkg().Path() == "context" &&
		method.Name() == name &&
		w.isOperationContext(selector.X, 0)
}

// derivesCancellation lists the context functions whose result is done
// exactly when its parent is, unless cancelled itself. WithTimeout and
// WithDeadline add a budget of their own, whose expiry a function may
// rightly report as its own timeout, and WithoutCancel drops the parent's
// cancellation.
var derivesCancellation = map[string]bool{
	"WithCancel": true,
	"WithCancelCause": true,
	"WithValue": true,
}

// isOperationContext reports whether an expression is the context of the
// operation: a parameter of the function, the Context of an *http.Request
// parameter, or a local variable whose only assignment is one of those, an
// alias of one, or derived from one with a context.With function that
// keeps its parent's cancellation. A parameter the function reassigns
// counts only when every reassignment derives it that way from itself or
// another such context. A component's own lifetime context, such as a
// struct field, is not: when it is done, the component is closed, and
// returning a package error such as ErrClosed is right.
func (w *cancellationWalker) isOperationContext(expression ast.Expr, depth int) bool {
	if depth > 8 {
		return false
	}
	switch expression := ast.Unparen(expression).(type) {
	case *ast.Ident:
		// A context.Context identifier is a parameter or a variable; its
		// assignments in the body decide whether it holds the operation's
		// context.
		variable, _ := w.info.Uses[expression].(*types.Var)
		assignments, ok := assignedValues(w.info, w.body, variable)
		if !ok {
			return false
		}
		if w.parameters[variable] {
			// A reassignment that cannot run before this read leaves the
			// parameter as the caller passed it here.
			for _, assignment := range assignments {
				if w.mayRunBefore(assignment.at, expression.Pos()) &&
					!w.carriesOperation(assignment.value, variable, depth + 1) {
					return false
				}
			}
			return true
		}
		// A captured or package-level variable may be read before its one
		// assignment in this body runs.
		return variable != nil &&
			w.body.Pos() <= variable.Pos() &&
			variable.Pos() < w.body.End() &&
			len(assignments) == 1 &&
			w.carriesOperation(assignments[0].value, nil, depth + 1)
	case *ast.CallExpr:
		selector, ok := ast.Unparen(expression.Fun).(*ast.SelectorExpr)
		if !ok || len(expression.Args) != 0 || selector.Sel.Name != "Context" {
			return false
		}
		identifier, isIdentifier := ast.Unparen(selector.X).(*ast.Ident)
		if !isIdentifier || !isRequestPointer(w.info.TypeOf(identifier)) {
			return false
		}
		// A request the function reassigns, or overwrites through a
		// pointer or a Request field, may carry another context.
		request, _ := w.info.Uses[identifier].(*types.Var)
		assignments, unaliased := assignedValues(w.info, w.body, request)
		return w.parameters[request] &&
			unaliased &&
			len(assignments) == 0 &&
			!w.overwritesRequest()
	}
	return false
}

// isRequestPointer reports whether a type is exactly *http.Request.
func isRequestPointer(typ types.Type) bool {
	pointer, ok := types.Unalias(typ).(*types.Pointer)
	return ok && isRequest(pointer.Elem())
}

func isRequest(typ types.Type) bool {
	named, ok := types.Unalias(typ).(*types.Named)
	return ok &&
		named.Obj().Pkg() != nil &&
		named.Obj().Pkg().Path() == "net/http" &&
		named.Obj().Name() == "Request"
}

// overwritesRequest reports whether the body assigns to *X of type
// http.Request or to a Request field, in an assignment or as a range
// key or value, either of which may replace the context a request
// parameter carries.
func (w *cancellationWalker) overwritesRequest() bool {
	overwrites := false
	check := func(targets ...ast.Expr) {
		for _, target := range targets {
			switch target := ast.Unparen(target).(type) {
			case *ast.StarExpr:
				overwrites = overwrites || isRequest(w.info.TypeOf(target))
			case *ast.SelectorExpr:
				overwrites = overwrites || target.Sel.Name == "Request"
			}
		}
	}
	ast.Inspect(
		w.body,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.AssignStmt:
				check(node.Lhs...)
			case *ast.RangeStmt:
				check(node.Key, node.Value)
			}
			return !overwrites
		},
	)
	return overwrites
}

// carriesOperation reports whether a value assigned to a context variable
// is the operation's context, an alias of it, or derived from it with a
// context.With function that keeps its parent's cancellation. A reference
// to self, the parameter being reassigned, counts as the operation's.
func (w *cancellationWalker) carriesOperation(value ast.Expr, self *types.Var, depth int) bool {
	value = ast.Unparen(value)
	if identifier, ok := value.(*ast.Ident);
		ok && self != nil && w.info.Uses[identifier] == self {
		return true
	}
	call, ok := value.(*ast.CallExpr)
	if !ok {
		return w.isOperationContext(value, depth)
	}
	function, ok := referencedObject(w.info, call.Fun).(*types.Func)
	if !ok || function.Pkg() == nil || function.Pkg().Path() != "context" {
		return w.isOperationContext(call, depth)
	}
	return derivesCancellation[function.Name()] &&
		len(call.Args) > 0 &&
		w.carriesOperation(call.Args[0], self, depth + 1)
}

func (w *cancellationWalker) isContextSentinelExpression(expression ast.Expr) bool {
	variable := sentinelVariable(w.info, expression)
	return variable != nil && isContextSentinel(variable)
}

// sentinelVariable returns the package-level variable of an error type an
// expression names.
func sentinelVariable(info *types.Info, expression ast.Expr) *types.Var {
	var identifier *ast.Ident
	switch expression := ast.Unparen(expression).(type) {
	case *ast.Ident:
		identifier = expression
	case *ast.SelectorExpr:
		identifier = expression.Sel
	default:
		return nil
	}
	variable, ok := info.Uses[identifier].(*types.Var)
	if !ok ||
		variable.Pkg() == nil ||
		variable.Parent() != variable.Pkg().Scope() ||
		!isErrorType(variable.Type()) {
		return nil
	}
	return variable
}

func isContextSentinel(variable *types.Var) bool {
	return variable.Pkg().Path() == "context" &&
		(variable.Name() == "Canceled" || variable.Name() == "DeadlineExceeded")
}

// assignment is one value a variable is given, at the position of the
// name it is assigned through.
type assignment struct {
	at token.Pos
	value ast.Expr
}

// mayRunBefore reports whether an assignment may run before a read at use:
// it comes earlier in the function, a for or range loop encloses both, or
// the function jumps with goto.
func (w *cancellationWalker) mayRunBefore(at token.Pos, use token.Pos) bool {
	if at < use {
		return true
	}
	repeats := false
	ast.Inspect(
		w.body,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.ForStmt, *ast.RangeStmt:
				repeats = repeats || node.Pos() <= use && at < node.End()
			case *ast.BranchStmt:
				repeats = repeats || node.Tok == token.GOTO
			}
			return !repeats
		},
	)
	return repeats
}

// assignedValues returns the expressions that assignments and
// declarations in the body give a variable, taking the single call of a
// multi-value assignment such as ctx, cancel := context.WithCancel(parent)
// and nil for a declaration without a value or a range variable. It
// reports false when the body takes the variable's address, since writes
// through the pointer are not visible.
func assignedValues(
	info *types.Info,
	body *ast.BlockStmt,
	variable *types.Var,
) ([]assignment, bool) {
	values := make([]assignment, 0, 1)
	addressed := false
	record := func(names []ast.Expr, sources []ast.Expr) {
		for index, name := range names {
			identifier, ok := ast.Unparen(name).(*ast.Ident)
			if !ok || info.ObjectOf(identifier) != variable {
				continue
			}
			var source ast.Expr
			switch {
			case len(sources) == len(names):
				source = sources[index]
			case len(sources) == 1:
				source = sources[0]
			}
			values = append(values, assignment{at: identifier.Pos(), value: source})
		}
	}
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.AssignStmt:
				record(node.Lhs, node.Rhs)
			case *ast.ValueSpec:
				names := make([]ast.Expr, len(node.Names))
				for index, name := range node.Names {
					names[index] = name
				}
				record(names, node.Values)
			case *ast.RangeStmt:
				record([]ast.Expr{node.Key, node.Value}, nil)
			case *ast.UnaryExpr:
				identifier, ok := ast.Unparen(node.X).(*ast.Ident)
				if ok &&
					node.Op == token.AND &&
					info.ObjectOf(identifier) == variable {
					addressed = true
				}
			}
			return true
		},
	)
	return values, !addressed
}
