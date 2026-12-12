package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
)

type shutdownWithDoneContextRule struct{}

// NewShutdownWithDoneContextRule constructs the rule for Shutdown calls that
// receive a context already known to be canceled.
func NewShutdownWithDoneContextRule() Rule {
	return shutdownWithDoneContextRule{}
}

func (shutdownWithDoneContextRule) Metadata() Metadata {
	return Metadata{
		ID: "shutdown-with-done-context",
		Summary: "detects Shutdown calls that receive an already canceled context",
		Documentation: "Graceful shutdown usually starts when a signal context is canceled. Passing that same context, or one derived from it with context.WithTimeout, WithDeadline, WithCancel, their Cause forms, or WithValue, to a Shutdown method hands it a context that is already done, so http.Server.Shutdown and similar methods return context.Canceled at once instead of draining in-flight work. Build the shutdown context from context.Background or context.WithoutCancel with its own timeout.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetCorrectness, PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Functions containing goto are skipped, and a function literal only inherits contexts the enclosing function never reassigns, because the literal may run later.",
			"A context counts as done only inside a select case that receives from its Done channel, after a statement that receives from its Done channel in an enclosing block, or when it is derived from such a context; other proofs of cancellation, such as an Err check, are not followed.",
			"Only local variables and parameters are tracked, and not those whose address is taken or that a function literal assigns; contexts stored in fields or package variables, or passed through helper functions, are not followed.",
			"Any method or function named Shutdown whose first parameter is a context.Context is checked.",
			"No fix is offered because the shutdown timeout is a program decision.",
		},
		Examples: []Example{
			{
				Title: "Give Shutdown a fresh context",
				Incorrect: "<-ctx.Done()\nreturn server.Shutdown(ctx)",
				Correct: "<-ctx.Done()\nshutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)\ndefer cancel()\nreturn server.Shutdown(shutdownCtx)",
			},
		},
	}
}

func (shutdownWithDoneContextRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("shutdown-with-done-context requires type information")
	}
	file, ok := node.(*ast.File)
	if !ok {
		return nil, fmt.Errorf("shutdown-with-done-context requires a file")
	}
	walker := &doneContextWalker{context: ctx, info: ctx.Info(), findings: make([]Finding, 0)}
	for _, declaration := range file.Decls {
		switch value := declaration.(type) {
		case *ast.FuncDecl:
			if value.Body != nil {
				walker.function(value.Body)
			}
		case *ast.GenDecl:
			ast.Inspect(
				value,
				func(current ast.Node) bool {
					if literal, _ := current.(*ast.FuncLit); literal != nil {
						walker.function(literal.Body)
						return false
					}
					return true
				},
			)
		}
		if walker.err != nil {
			return nil, walker.err
		}
	}
	return walker.findings, nil
}

// doneContexts holds the context variables known to be canceled at one
// point. Cancellation is permanent, so a variable leaves the set only when
// it is assigned again.
type doneContexts map[types.Object]bool

func (d doneContexts) clone() doneContexts {
	copied := make(doneContexts, len(d))
	for object := range d {
		copied[object] = true
	}
	return copied
}

type doneContextWalker struct {
	context *TypesContext
	info *types.Info
	findings []Finding
	err error
	// assigned holds every variable the current function assigns anywhere,
	// including inside its function literals.
	assigned map[types.Object]bool
	// unstable holds variables that may change outside straight-line
	// statements: those assigned inside a function literal or whose address
	// is taken.
	unstable map[types.Object]bool
}

// function walks one top-level function body. A body containing goto is
// skipped, because a jump can bypass the receive that proves cancellation.
func (w *doneContextWalker) function(body *ast.BlockStmt) {
	w.assigned = make(map[types.Object]bool)
	w.unstable = make(map[types.Object]bool)
	hasGoto := false
	var visit func(node ast.Node, inLiteral bool)
	visit = func(node ast.Node, inLiteral bool) {
		ast.Inspect(
			node,
			func(current ast.Node) bool {
				switch value := current.(type) {
				case *ast.FuncLit:
					if current != node {
						visit(value.Body, true)
						return false
					}
				case *ast.BranchStmt:
					if value.Tok == token.GOTO {
						hasGoto = true
					}
				case *ast.UnaryExpr:
					if value.Op == token.AND {
						if object := w.identifierObject(value.X);
							object != nil {
							w.unstable[object] = true
						}
					}
				}
				for _, object := range w.assignedObjects(current) {
					w.assigned[object] = true
					if inLiteral {
						w.unstable[object] = true
					}
				}
				return true
			},
		)
	}
	visit(body, false)
	if hasGoto {
		return
	}
	w.block(body.List, doneContexts{})
}

func (w *doneContextWalker) identifierObject(expression ast.Expr) types.Object {
	identifier, _ := ast.Unparen(expression).(*ast.Ident)
	if identifier == nil {
		return nil
	}
	return w.info.Uses[identifier]
}

// assignedObjects returns the existing variables the node itself assigns
// with = or op=, or through a range clause written with =. Variables a :=
// redeclares count too, because they are recorded as uses.
func (w *doneContextWalker) assignedObjects(node ast.Node) []types.Object {
	var targets []ast.Expr
	switch value := node.(type) {
	case *ast.AssignStmt:
		targets = value.Lhs
	case *ast.RangeStmt:
		if value.Tok == token.ASSIGN {
			targets = []ast.Expr{value.Key, value.Value}
		}
	}
	objects := make([]types.Object, 0, len(targets))
	for _, target := range targets {
		if target == nil {
			continue
		}
		if object := w.identifierObject(target); object != nil {
			objects = append(objects, object)
		}
	}
	return objects
}

// trackable reports whether a context variable can be followed through
// straight-line statements: a local variable or parameter that is never
// assigned from a function literal and whose address is never taken.
func (w *doneContextWalker) trackable(object types.Object) bool {
	variable, _ := object.(*types.Var)
	return variable != nil &&
		!variable.IsField() &&
		variable.Pkg() != nil &&
		variable.Parent() != variable.Pkg().Scope() &&
		!w.unstable[variable]
}

func (w *doneContextWalker) block(statements []ast.Stmt, done doneContexts) {
	local := done.clone()
	for _, statement := range statements {
		w.statement(statement, local)
		w.advance(statement, local)
	}
}

// advance updates the done set for the effects of one completed statement:
// a context derived from a done parent is done, a reassigned context is no
// longer known to be done, and a received Done channel makes its context
// done.
func (w *doneContextWalker) advance(statement ast.Stmt, done doneContexts) {
	derived := w.derivedDone(statement, done)
	w.forgetAssigned(statement, done)
	for _, object := range derived {
		done[object] = true
	}
	if object := w.doneReceive(statement); object != nil {
		done[object] = true
	}
}

func (w *doneContextWalker) statement(statement ast.Stmt, done doneContexts) {
	switch value := statement.(type) {
	case *ast.BlockStmt:
		w.block(value.List, done)
	case *ast.LabeledStmt:
		w.statement(value.Stmt, done)
	case *ast.IfStmt:
		inner := done.clone()
		if value.Init != nil {
			w.statement(value.Init, inner)
			w.advance(value.Init, inner)
		}
		w.expression(value.Cond, inner)
		w.block(value.Body.List, inner)
		if value.Else != nil {
			w.statement(value.Else, inner)
		}
	case *ast.ForStmt:
		inner := done.clone()
		if value.Init != nil {
			w.statement(value.Init, inner)
			w.advance(value.Init, inner)
		}
		w.forgetAssigned(value.Body, inner)
		if value.Post != nil {
			// The post statement runs before every later iteration, so what it
			// assigns is no longer proven done inside the loop.
			w.forgetAssigned(value.Post, inner)
		}
		w.expression(value.Cond, inner)
		w.block(value.Body.List, inner)
		if value.Post != nil {
			w.statement(value.Post, inner)
		}
	case *ast.RangeStmt:
		inner := done.clone()
		w.forgetAssigned(value, inner)
		w.expression(value.X, inner)
		w.block(value.Body.List, inner)
	case *ast.SwitchStmt:
		inner := done.clone()
		if value.Init != nil {
			w.statement(value.Init, inner)
			w.advance(value.Init, inner)
		}
		w.expression(value.Tag, inner)
		for _, clause := range value.Body.List {
			caseClause := clause.(*ast.CaseClause)
			for _, expression := range caseClause.List {
				w.expression(expression, inner)
			}
			w.block(caseClause.Body, inner)
		}
	case *ast.TypeSwitchStmt:
		inner := done.clone()
		if value.Init != nil {
			w.statement(value.Init, inner)
			w.advance(value.Init, inner)
		}
		w.statement(value.Assign, inner)
		for _, clause := range value.Body.List {
			w.block(clause.(*ast.CaseClause).Body, inner)
		}
	case *ast.SelectStmt:
		for _, clause := range value.Body.List {
			commClause := clause.(*ast.CommClause)
			inner := done.clone()
			if commClause.Comm != nil {
				w.statement(commClause.Comm, inner)
				w.advance(commClause.Comm, inner)
			}
			w.block(commClause.Body, inner)
		}
	default:
		w.expression(statement, done)
	}
}

// expression checks Shutdown calls in a node that contains no statements
// other than those inside function literals, which are walked with the
// contexts known to be done where the literal appears.
func (w *doneContextWalker) expression(node ast.Node, done doneContexts) {
	if node == nil {
		return
	}
	ast.Inspect(
		node,
		func(current ast.Node) bool {
			if w.err != nil {
				return false
			}
			switch value := current.(type) {
			case *ast.FuncLit:
				// The literal may run after later statements, so only
				// contexts the function never assigns stay known done.
				captured := doneContexts{}
				for object := range done {
					if !w.assigned[object] {
						captured[object] = true
					}
				}
				w.block(value.Body.List, captured)
				return false
			case *ast.CallExpr:
				w.checkShutdown(value, done)
			}
			return true
		},
	)
}

func (w *doneContextWalker) checkShutdown(call *ast.CallExpr, done doneContexts) {
	if len(call.Args) == 0 || !isContextShutdown(w.info, call) {
		return
	}
	argument, _ := ast.Unparen(call.Args[0]).(*ast.Ident)
	if argument == nil || !done[w.info.Uses[argument]] {
		return
	}
	range_, err := w.context.Range(argument)
	if err != nil {
		w.err = err
		return
	}
	w.findings = append(
		w.findings,
		Finding{
			MessageKey: "shutdown-with-done-context",
			Message: fmt.Sprintf(
				"%s is already canceled here, so Shutdown returns before draining",
				argument.Name,
			),
			Range: range_,
			Help: "pass a fresh context, such as context.WithTimeout(context.WithoutCancel(ctx), timeout)",
		},
	)
}

// isContextShutdown reports whether the call invokes a function or method
// named Shutdown whose first parameter is a context.Context.
func isContextShutdown(info *types.Info, call *ast.CallExpr) bool {
	var name *ast.Ident
	switch function := ast.Unparen(call.Fun).(type) {
	case *ast.SelectorExpr:
		name = function.Sel
	case *ast.Ident:
		name = function
	default:
		return false
	}
	if name.Name != "Shutdown" {
		return false
	}
	signature, _ := types.Unalias(info.TypeOf(call.Fun)).(*types.Signature)
	if signature == nil || signature.Params().Len() == 0 {
		return false
	}
	return isContextType(signature.Params().At(0).Type())
}

func isContextType(type_ types.Type) bool {
	named, _ := types.Unalias(type_).(*types.Named)
	return named != nil &&
		named.Obj().Pkg() != nil &&
		named.Obj().Pkg().Path() == "context" &&
		named.Obj().Name() == "Context"
}

// doneReceive returns the context variable whose Done channel the statement
// receives from, as in <-ctx.Done() or value, ok := <-ctx.Done().
func (w *doneContextWalker) doneReceive(statement ast.Stmt) types.Object {
	var expression ast.Expr
	switch value := statement.(type) {
	case *ast.ExprStmt:
		expression = value.X
	case *ast.AssignStmt:
		if len(value.Rhs) != 1 {
			return nil
		}
		expression = value.Rhs[0]
	default:
		return nil
	}
	receive, _ := ast.Unparen(expression).(*ast.UnaryExpr)
	if receive == nil || receive.Op != token.ARROW {
		return nil
	}
	call, _ := ast.Unparen(receive.X).(*ast.CallExpr)
	if call == nil || len(call.Args) != 0 {
		return nil
	}
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil || selector.Sel.Name != "Done" {
		return nil
	}
	receiver, _ := ast.Unparen(selector.X).(*ast.Ident)
	if receiver == nil {
		return nil
	}
	object := w.info.Uses[receiver]
	if !w.trackable(object) || !isContextType(object.Type()) {
		return nil
	}
	return object
}

// forgetAssigned removes every done context that the node assigns again,
// including assignments nested in blocks and function literals.
func (w *doneContextWalker) forgetAssigned(node ast.Node, done doneContexts) {
	if node == nil || len(done) == 0 {
		return
	}
	ast.Inspect(
		node,
		func(current ast.Node) bool {
			for _, object := range w.assignedObjects(current) {
				delete(done, object)
			}
			return true
		},
	)
}

// derivedDone returns the variables assigned from context.WithTimeout,
// WithDeadline, WithCancel, their Cause forms, or WithValue over a done
// parent.
func (w *doneContextWalker) derivedDone(statement ast.Stmt, done doneContexts) []types.Object {
	switch value := statement.(type) {
	case *ast.AssignStmt:
		if object := w.derivedFrom(value.Lhs, value.Rhs, done); object != nil {
			return []types.Object{object}
		}
	case *ast.DeclStmt:
		general, _ := value.Decl.(*ast.GenDecl)
		if general == nil || general.Tok != token.VAR {
			return nil
		}
		objects := make([]types.Object, 0)
		for _, spec := range general.Specs {
			valueSpec := spec.(*ast.ValueSpec)
			left := make([]ast.Expr, 0, len(valueSpec.Names))
			for _, name := range valueSpec.Names {
				left = append(left, name)
			}
			if object := w.derivedFrom(left, valueSpec.Values, done); object != nil {
				objects = append(objects, object)
			}
		}
		return objects
	}
	return nil
}

func (w *doneContextWalker) derivedFrom(
	left []ast.Expr,
	right []ast.Expr,
	done doneContexts,
) types.Object {
	if len(right) != 1 || len(left) == 0 {
		return nil
	}
	call, _ := ast.Unparen(right[0]).(*ast.CallExpr)
	if call == nil || len(call.Args) == 0 || !derivesCancelableContext(w.info, call) {
		return nil
	}
	parent, _ := ast.Unparen(call.Args[0]).(*ast.Ident)
	if parent == nil || !done[w.info.Uses[parent]] {
		return nil
	}
	child, _ := left[0].(*ast.Ident)
	if child == nil {
		return nil
	}
	object := w.info.Defs[child]
	if object == nil {
		object = w.info.Uses[child]
	}
	if !w.trackable(object) {
		return nil
	}
	return object
}

func derivesCancelableContext(info *types.Info, call *ast.CallExpr) bool {
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil {
		return false
	}
	object := info.Uses[selector.Sel]
	for _, name := range
		[]string{
			"WithCancel",
			"WithCancelCause",
			"WithDeadline",
			"WithDeadlineCause",
			"WithTimeout",
			"WithTimeoutCause",
			"WithValue",
		} {
		if exactPackageFunction(object, "context", name) {
			return true
		}
	}
	return false
}
