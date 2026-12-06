package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"
)

type databasePoolPerRequestRule struct{}

type databasePoolPerCallRule struct{}

// NewDatabasePoolPerRequestRule constructs the rule that reports database
// pools opened inside loops and HTTP handlers.
func NewDatabasePoolPerRequestRule() Rule {
	return databasePoolPerRequestRule{}
}

// NewDatabasePoolPerCallRule constructs the opt-in rule that reports
// functions that open and close a database pool within one call.
func NewDatabasePoolPerCallRule() Rule {
	return databasePoolPerCallRule{}
}

func (databasePoolPerRequestRule) Metadata() Metadata {
	return Metadata{
		ID: "database-pool-per-request",
		Summary: "detects database pools opened inside loops or HTTP handlers",
		Documentation: "sql.Open, sql.OpenDB, pgx's stdlib.OpenDB, sqlx's Open and Connect, and pgxpool's New and NewWithConfig each create a connection pool that opens new server connections and runs background maintenance. Creating one for every HTTP request, or opening and closing one on every loop iteration, multiplies connections by the request or iteration rate, pays a TCP, TLS and authentication handshake each time, and under load takes the database server past its connection limit. A pool belongs to the process: open it once at startup and share it. This rule reports a pool constructor called in a function or function literal that takes an http.ResponseWriter and an *http.Request, including literals nested in such a handler, and a pool constructor in a loop body whose result is a variable declared in that loop body, closed or discarded there and kept nowhere else, when no constructor argument depends on a variable the loop declares or assigns or contains a call other than a conversion, len or cap. sqlx.NewDb wraps a pool the caller already opened and is never reported. Lazy initialization inside a handler, a result that the handler keeps by storing it in a field, package variable or another variable, handing it to a goroutine or to a call that may keep it, or a literal passed to sync.Once.Do, OnceFunc, OnceValue or OnceValues, is not reported.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireControlFlow,
		RequiresEffectFacts: true,
		Categories: []Category{CategoryPerformance, CategorySuspicious},
		KnownLimitations: []string{
			"Handlers are recognized by their (http.ResponseWriter, *http.Request) parameters; message and RPC handlers with other signatures, and constructors reached through helpers, are not followed.",
			"A loop is reported only when the pool is opened and closed or discarded inside the same loop body, does not escape it, and has arguments that do not change between iterations; pools opened per tenant, per DSN, from an argument that calls a function, or in a retry loop that returns or keeps the first success are not reported.",
			"A handler that keeps the pool for later requests through a helper whose parameter summary shows a plain borrow is still reported.",
			"Dedicated connections from pgx.Connect and pgx.ConnectConfig are not reported, because a per-subscriber LISTEN connection is deliberate.",
			"An embedded database/sql driver such as SQLite opens files rather than network connections, so a pool per request is cheaper there; such calls still report.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Share the pool opened at startup",
				Incorrect: "func handle(w http.ResponseWriter, r *http.Request) {\n\tpool, err := pgxpool.New(r.Context(), dsn)\n\tif err != nil { return }\n\tdefer pool.Close()\n}",
				Correct: "func (s *server) handle(w http.ResponseWriter, r *http.Request) {\n\trows, err := s.pool.Query(r.Context(), query)\n}",
			},
		},
	}
}

func (databasePoolPerCallRule) Metadata() Metadata {
	return Metadata{
		ID: "database-pool-per-call",
		Summary: "detects functions that open and close a database pool or connection within one call",
		Documentation: "A function other than main and init that opens a database pool or dedicated connection, with sql.Open, sql.OpenDB, pgx's stdlib.OpenDB, sqlx's Open and Connect, pgxpool's New and NewWithConfig, or pgx.Connect and pgx.ConnectConfig, and closes it before returning creates one per call. When such a function runs per request or per job, every call pays the connection handshake and the process can exceed the server's connection limit. This opt-in rule reports such constructors whose result is a local variable the same function closes and does not let escape. sqlx.NewDb wraps a pool the caller already opened and is never reported. One-shot commands that open a pool for their single run are correct and report too, which is why the rule is opt-in.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireControlFlow,
		RequiresEffectFacts: true,
		Categories: []Category{CategoryPerformance},
		KnownLimitations: []string{
			"The result must be assigned to a variable declared in the function that the same function closes, directly or with defer; a pool closed by a helper or a cleanup function is not followed.",
			"A result that escapes is not reported: one that is returned or is a named result, stored into a field, map, slice, composite literal, channel or any other variable, passed to a goroutine, passed to a call that may keep it, or captured by a function literal that is returned or stored, since the caller then owns it.",
			"A call keeps the pool unless its parameter summary proves a plain borrow, a later unconditional top-level Close with no return, break, continue or goto in between ends the pool anyway, or the function defers the pool's Close; calls through interfaces, function values and library functions without a summary, such as atomic.Pointer.Store or append, count as keeping it.",
			"main.main, init functions and test files are excluded; command handlers that open a pool once per invocation are reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Accept the shared pool instead of opening one",
				Incorrect: "func count(ctx context.Context, dsn string) (int, error) {\n\tpool, err := pgxpool.New(ctx, dsn)\n\tif err != nil { return 0, err }\n\tdefer pool.Close()\n\treturn countWith(ctx, pool)\n}",
				Correct: "func count(ctx context.Context, pool *pgxpool.Pool) (int, error) {\n\treturn countWith(ctx, pool)\n}",
			},
		},
	}
}

func (databasePoolPerRequestRule) RunControlFlow(ctx *ControlFlowContext) ([]Finding, error) {
	if ctx == nil || ctx.Body() == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"database-pool-per-request requires a complete control-flow context",
		)
	}
	info := ctx.Info()
	handler := httpHandlerFunction(info, ctx.Function())
	calls := make([]*ast.CallExpr, 0)
	ast.PreorderStack(
		ctx.Body(),
		nil,
		func(node ast.Node, stack []ast.Node) bool {
			if literal, nested := node.(*ast.FuncLit); nested {
				// A literal inside a handler runs per request too, unless it
				// is a handler itself and reports on its own, or runs once
				// per process through sync.Once.
				return handler &&
					!httpHandlerFunction(info, literal) &&
					!onceLiteral(info, literal, stack)
			}
			call, _ := node.(*ast.CallExpr)
			if call == nil {
				return true
			}
			constructor, found := databaseConstructorCall(info, call)
			if !found || !constructor.pool || constructor.wraps {
				return true
			}
			local, inLiteral := literalLocalStack(stack)
			switch {
			case perIterationPool(ctx, call, local):
				// A loop inside a nested literal reports from the literal's
				// own control-flow context.
				if !inLiteral {
					calls = append(calls, call)
				}
			case handler && !handlerKeepsPool(ctx, stack[len(stack) - 1]):
				calls = append(calls, call)
			}
			return true
		},
	)
	return poolFindings(
		ctx,
		calls,
		"pool-per-request",
		func(databaseConstructor) string {
			return "database pool is opened per request or per loop iteration"
		},
		"open the pool once at startup and pass it to the code that needs it",
	)
}

func (databasePoolPerCallRule) RunControlFlow(ctx *ControlFlowContext) ([]Finding, error) {
	if ctx == nil ||
		ctx.Body() == nil ||
		ctx.Info() == nil ||
		ctx.File() == nil ||
		ctx.Package() == nil {
		return nil, fmt.Errorf(
			"database-pool-per-call requires a complete control-flow context",
		)
	}
	if strings.HasSuffix(ctx.File().Path(), "_test.go") || processEntryFunction(ctx) {
		return nil, nil
	}
	info := ctx.Info()
	body := ctx.Body()
	calls := make([]*ast.CallExpr, 0)
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if _, nested := node.(*ast.FuncLit); nested {
				return false
			}
			statement, _ := node.(ast.Stmt)
			acquisition, found := localCallAcquisitionAtStatement(statement)
			if !found || acquisition.identifiers[0] == nil {
				return true
			}
			object := info.ObjectOf(acquisition.identifiers[0])
			constructor, found := databaseConstructorCall(info, acquisition.call)
			if found &&
				!constructor.wraps &&
				declaredIn(object, body) &&
				bodyClosesObject(info, body, object) &&
				!poolEscapes(ctx, body, object) {
				calls = append(calls, acquisition.call)
			}
			return true
		},
	)
	return poolFindings(
		ctx,
		calls,
		"pool-per-call",
		func(constructor databaseConstructor) string {
			if constructor.pool {
				return "database pool is opened and closed within one call"
			}
			return "database connection is opened and closed within one call"
		},
		"open the pool once and pass it in, or accept the cost in a one-shot command",
	)
}

func poolFindings(
	ctx *ControlFlowContext,
	calls []*ast.CallExpr,
	messageKey string,
	message func(databaseConstructor) string,
	help string,
) ([]Finding, error) {
	findings := make([]Finding, 0, len(calls))
	for _, call := range calls {
		constructor, _ := databaseConstructorCall(ctx.Info(), call)
		range_, err := ctx.Range(call)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: messageKey,
				Message: message(constructor),
				Range: range_,
				Help: help,
			},
		)
	}
	return findings, nil
}

// perIterationPool reports whether call opens a pool inside a loop body
// whose result is a variable declared in that body, closed or discarded
// there and kept nowhere else, with arguments that do not change between
// iterations, so every iteration opens the same pool again.
func perIterationPool(ctx *ControlFlowContext, call *ast.CallExpr, stack []ast.Node) bool {
	info := ctx.Info()
	loop, body := innermostLoopBody(stack)
	if body == nil {
		return false
	}
	changing := loopVaryingObjects(info, loop, body)
	for _, argument := range call.Args {
		if argumentVaries(info, argument, changing) {
			return false
		}
	}
	parent := stack[len(stack) - 1]
	if _, discarded := parent.(*ast.ExprStmt); discarded {
		return true
	}
	target := constructorTarget(parent)
	if target == nil {
		return false
	}
	if target.Name == "_" {
		return true
	}
	object := info.ObjectOf(target)
	return declaredIn(object, body) &&
		bodyClosesObject(info, body, object) &&
		!poolEscapes(ctx, body, object)
}

// constructorTarget returns the single identifier a constructor result is
// assigned to or declared as, or nil for any other parent.
func constructorTarget(parent ast.Node) *ast.Ident {
	var target *ast.Ident
	switch parent := parent.(type) {
	case *ast.AssignStmt:
		if len(parent.Rhs) == 1 {
			target, _ = parent.Lhs[0].(*ast.Ident)
		}
	case *ast.ValueSpec:
		if len(parent.Values) == 1 {
			target = parent.Names[0]
		}
	}
	return target
}

// handlerKeepsPool reports whether a handler keeps the constructor result
// beyond the request: it is stored into a field or package variable
// directly, or assigned to a local that escapes the handler body, the
// lazy initialization of a pool that lives for the whole process.
func handlerKeepsPool(ctx *ControlFlowContext, parent ast.Node) bool {
	if storedOutsideFunction(ctx.Info(), parent) {
		return true
	}
	target := constructorTarget(parent)
	if target == nil || target.Name == "_" {
		return false
	}
	return poolEscapes(ctx, ctx.Body(), ctx.Info().ObjectOf(target))
}

// literalLocalStack trims stack to the nodes inside the innermost function
// literal, so loop checks stop at the literal boundary. It also reports
// whether the node is inside a nested literal at all.
func literalLocalStack(stack []ast.Node) ([]ast.Node, bool) {
	for index := len(stack) - 1; index >= 0; index-- {
		if _, literal := stack[index].(*ast.FuncLit); literal {
			return stack[index + 1:], true
		}
	}
	return stack, false
}

// argumentVaries reports whether a constructor argument can differ between
// loop iterations: it reads a variable the loop changes, or contains a call
// that is not a conversion or len or cap. Context arguments never vary the
// pool, so they are ignored.
func argumentVaries(info *types.Info, argument ast.Expr, changing map[types.Object]bool) bool {
	if namedReceiver(info.TypeOf(argument), "context", "Context") {
		return false
	}
	if expressionUsesAny(info, argument, changing) {
		return true
	}
	varies := false
	ast.Inspect(
		argument,
		func(node ast.Node) bool {
			call, _ := node.(*ast.CallExpr)
			varies = varies || call != nil && !pureCall(info, call)
			return !varies
		},
	)
	return varies
}

// pureCall reports whether call is a type conversion or the len or cap
// builtin, whose result depends only on its operands.
func pureCall(info *types.Info, call *ast.CallExpr) bool {
	if info.Types[call.Fun].IsType() {
		return true
	}
	identifier, _ := ast.Unparen(call.Fun).(*ast.Ident)
	builtin, _ := info.Uses[identifier].(*types.Builtin)
	return builtin != nil && (builtin.Name() == "len" || builtin.Name() == "cap")
}

// onceLiteral reports whether literal is passed to sync.Once.Do or to
// sync.OnceFunc, OnceValue or OnceValues, so it runs once per process.
func onceLiteral(info *types.Info, literal *ast.FuncLit, stack []ast.Node) bool {
	call, _ := stack[len(stack) - 1].(*ast.CallExpr)
	if call == nil || call.Fun == literal {
		return false
	}
	callee := ast.Unparen(call.Fun)
	switch generic := callee.(type) {
	case *ast.IndexExpr:
		callee = generic.X
	case *ast.IndexListExpr:
		callee = generic.X
	}
	var name *ast.Ident
	switch callee := callee.(type) {
	case *ast.SelectorExpr:
		name = callee.Sel
	case *ast.Ident:
		name = callee
	}
	function, _ := info.Uses[name].(*types.Func)
	if function == nil || function.Pkg() == nil || function.Pkg().Path() != "sync" {
		return false
	}
	switch function.Name() {
	case "Do", "OnceFunc", "OnceValue", "OnceValues":
		return true
	}
	return false
}

// storedOutsideFunction reports whether parent assigns a constructor result
// to a field or a package-level variable, the lazy initialization of a
// pool that lives for the whole process.
func storedOutsideFunction(info *types.Info, parent ast.Node) bool {
	assignment, _ := parent.(*ast.AssignStmt)
	if assignment == nil || len(assignment.Rhs) != 1 {
		return false
	}
	switch target := ast.Unparen(assignment.Lhs[0]).(type) {
	case *ast.SelectorExpr:
		return true
	case *ast.Ident:
		object := info.ObjectOf(target)
		return object != nil &&
			object.Pkg() != nil &&
			object.Parent() == object.Pkg().Scope()
	}
	return false
}

// innermostLoopBody returns the innermost for or range statement in stack
// whose body encloses the current node.
func innermostLoopBody(stack []ast.Node) (ast.Stmt, *ast.BlockStmt) {
	for index := len(stack) - 1; index > 0; index-- {
		switch loop := stack[index - 1].(type) {
		case *ast.ForStmt:
			if stack[index] == loop.Body {
				return loop, loop.Body
			}
		case *ast.RangeStmt:
			if stack[index] == loop.Body {
				return loop, loop.Body
			}
		}
	}
	return nil, nil
}

// loopVaryingObjects returns the variables a loop declares in its header or
// body, or assigns anywhere in it.
func loopVaryingObjects(
	info *types.Info,
	loop ast.Stmt,
	body *ast.BlockStmt,
) map[types.Object]bool {
	result := make(map[types.Object]bool)
	ast.Inspect(
		loop,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.Ident:
				if object := info.Defs[node]; object != nil {
					result[object] = true
				}
			case *ast.AssignStmt:
				for _, target := range node.Lhs {
					if root := expressionRootObject(info, target); root != nil {
						result[root] = true
					}
				}
			case *ast.IncDecStmt:
				if root := expressionRootObject(info, node.X); root != nil {
					result[root] = true
				}
			}
			return true
		},
	)
	return result
}

func expressionUsesAny(info *types.Info, expression ast.Expr, objects map[types.Object]bool) bool {
	found := false
	ast.Inspect(
		expression,
		func(node ast.Node) bool {
			identifier, _ := node.(*ast.Ident)
			found = found || identifier != nil && objects[info.Uses[identifier]]
			return !found
		},
	)
	return found
}

// declaredIn reports whether object is declared within node.
func declaredIn(object types.Object, node ast.Node) bool {
	return object != nil && node.Pos() <= object.Pos() && object.Pos() < node.End()
}

// poolEscapes reports whether object leaves scope: returned itself or as a
// method value such as pool.Close, stored into
// a field, map, slice, composite literal, channel or any other variable,
// passed to a goroutine, passed as an argument to a call that may keep it,
// or captured by a function literal that is returned or stored. A call
// keeps the pool unless its parameter effect is a proven plain borrow, a
// later unconditional Close in scope ends the pool anyway, or scope defers
// the pool's Close. A named result is not declared in the body, so the
// caller never reaches this check for one.
func poolEscapes(ctx *ControlFlowContext, scope *ast.BlockStmt, object types.Object) bool {
	info := ctx.Info()
	deferred := defersClose(info, scope, object)
	escapes := false
	ast.PreorderStack(
		scope,
		nil,
		func(node ast.Node, stack []ast.Node) bool {
			switch node := node.(type) {
			case *ast.ReturnStmt:
				// Returning the pool's Close as a method value hands its
				// lifetime to the caller as surely as returning the pool.
				for _, result := range node.Results {
					escapes = escapes ||
						directObject(info, result) == object ||
						methodValueUsesObject(info, result, object)
				}
			case *ast.SendStmt:
				escapes = escapes || directObject(info, node.Value) == object
			case *ast.CompositeLit:
				escapes = escapes || expressionUsesObject(info, node, object)
			case *ast.AssignStmt:
				for index, target := range node.Lhs {
					if index >= len(node.Rhs) ||
						directObject(info, node.Rhs[index]) != object {
						continue
					}
					identifier, _ := ast.Unparen(target).(*ast.Ident)
					escapes = escapes ||
						identifier == nil ||
						identifier.Name != "_"
				}
			case *ast.GoStmt:
				escapes = escapes || callTakesObject(info, node.Call, object) >= 0
			case *ast.CallExpr:
				escapes = escapes ||
					!deferred && argumentEscapes(ctx, scope, node, object)
			case *ast.FuncLit:
				escapes = escapes ||
					expressionUsesObject(info, node.Body, object) &&
						storedOrReturned(stack)
			}
			return !escapes
		},
	)
	return escapes
}

// defersClose reports whether scope defers Close on object, directly or
// inside a deferred function literal, so any value wrapping the pool is
// left holding a closed pool once the call returns.
func defersClose(info *types.Info, scope *ast.BlockStmt, object types.Object) bool {
	deferred := false
	ast.Inspect(
		scope,
		func(node ast.Node) bool {
			statement, _ := node.(*ast.DeferStmt)
			if statement != nil {
				literal, _ := ast.Unparen(statement.Call.Fun).(*ast.FuncLit)
				deferred = deferred ||
					closeCallUsesObject(info, statement.Call, object) ||
					literal != nil &&
						bodyClosesObject(info, literal.Body, object)
			}
			return !deferred
		},
	)
	return deferred
}

// callTakesObject returns the index of the first argument of call that is
// object itself, or -1.
func callTakesObject(info *types.Info, call *ast.CallExpr, object types.Object) int {
	for index, argument := range call.Args {
		if directObject(info, argument) == object {
			return index
		}
	}
	return -1
}

// argumentEscapes reports whether call takes object as an argument and may
// keep it: the callee's effect on that parameter is not a proven plain
// borrow, and no unconditional Close of object at the top level of scope
// follows the call without a return in between.
func argumentEscapes(
	ctx *ControlFlowContext,
	scope *ast.BlockStmt,
	call *ast.CallExpr,
	object types.Object,
) bool {
	index := callTakesObject(ctx.Info(), call, object)
	if index < 0 {
		return false
	}
	effect := ctx.ParameterEffect(call, index)
	if effect.Known && effect.Kinds == 0 {
		return false
	}
	return !closedAfter(ctx.Info(), scope, call, object)
}

// closedAfter reports whether a top-level statement of scope after call
// closes object, with no return, break, continue or goto outside nested
// function literals between the call and that Close.
func closedAfter(
	info *types.Info,
	scope *ast.BlockStmt,
	call *ast.CallExpr,
	object types.Object,
) bool {
	for _, statement := range scope.List {
		if statement.Pos() < call.End() || !closingStatement(info, statement, object) {
			continue
		}
		return !exitsBetween(scope, call.End(), statement.Pos())
	}
	return false
}

// closingStatement reports whether statement is object.Close() or an
// assignment of its result, such as _ = object.Close().
func closingStatement(info *types.Info, statement ast.Stmt, object types.Object) bool {
	var expression ast.Expr
	switch statement := statement.(type) {
	case *ast.ExprStmt:
		expression = statement.X
	case *ast.AssignStmt:
		if len(statement.Rhs) != 1 {
			return false
		}
		expression = statement.Rhs[0]
	}
	call, _ := ast.Unparen(expression).(*ast.CallExpr)
	return call != nil && closeCallUsesObject(info, call, object)
}

// exitsBetween reports whether scope has a return, break, continue or
// goto statement, outside nested function literals, that starts between
// from and to, so the Close after it may never run.
func exitsBetween(scope *ast.BlockStmt, from, to token.Pos) bool {
	found := false
	ast.Inspect(
		scope,
		func(node ast.Node) bool {
			if _, literal := node.(*ast.FuncLit); literal {
				return false
			}
			switch node.(type) {
			case *ast.ReturnStmt, *ast.BranchStmt:
				found = found || from <= node.Pos() && node.Pos() < to
			}
			return !found
		},
	)
	return found
}

// storedOrReturned reports whether the node under stack is returned or
// assigned to something other than a local variable.
func storedOrReturned(stack []ast.Node) bool {
	switch parent := stack[len(stack) - 1].(type) {
	case *ast.ReturnStmt, *ast.CompositeLit, *ast.KeyValueExpr, *ast.SendStmt:
		return true
	case *ast.AssignStmt:
		for _, target := range parent.Lhs {
			if _, local := target.(*ast.Ident); !local {
				return true
			}
		}
	}
	return false
}

// httpHandlerFunction reports whether function takes an
// http.ResponseWriter and an *http.Request.
func httpHandlerFunction(info *types.Info, function ast.Node) bool {
	var parameters *ast.FieldList
	switch function := function.(type) {
	case *ast.FuncDecl:
		parameters = function.Type.Params
	case *ast.FuncLit:
		parameters = function.Type.Params
	}
	writer, request := false, false
	for _, field := range parameters.List {
		type_ := info.TypeOf(field.Type)
		writer = writer || namedReceiver(type_, "net/http", "ResponseWriter")
		request = request || namedReceiver(type_, "net/http", "Request")
	}
	return writer && request
}

// processEntryFunction reports whether the analyzed function is main.main
// or an init function, which run once per process.
func processEntryFunction(ctx *ControlFlowContext) bool {
	declaration, _ := ctx.Function().(*ast.FuncDecl)
	return declaration != nil &&
		declaration.Recv == nil &&
		(declaration.Name.Name == "init" ||
			declaration.Name.Name == "main" && ctx.Package().Name() == "main")
}

func bodyClosesObject(info *types.Info, body *ast.BlockStmt, object types.Object) bool {
	closed := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			call, _ := node.(*ast.CallExpr)
			closed = closed || call != nil && closeCallUsesObject(info, call, object)
			return !closed
		},
	)
	return closed
}
