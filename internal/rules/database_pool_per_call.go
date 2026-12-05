package rules

import (
	"fmt"
	"go/ast"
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
		Documentation: "sql.Open, sql.OpenDB, pgx's stdlib.OpenDB, sqlx's Open and Connect, and pgxpool's New and NewWithConfig each create a connection pool that opens new server connections and runs background maintenance. Creating one for every HTTP request, or opening and closing one on every loop iteration, multiplies connections by the request or iteration rate, pays a TCP, TLS and authentication handshake each time, and under load takes the database server past its connection limit. A pool belongs to the process: open it once at startup and share it. This rule reports a pool constructor called in a function or function literal that takes an http.ResponseWriter and an *http.Request, including literals nested in such a handler, and a pool constructor in a loop body whose result is a variable declared in that loop body and closed or discarded there, when no constructor argument depends on a variable the loop declares or assigns.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireControlFlow,
		Categories: []Category{CategoryPerformance, CategorySuspicious},
		KnownLimitations: []string{
			"Handlers are recognized by their (http.ResponseWriter, *http.Request) parameters; message and RPC handlers with other signatures, and constructors reached through helpers, are not followed.",
			"A loop is reported only when the pool is opened and closed or discarded inside the same loop body with arguments that do not change between iterations; pools opened per tenant, per DSN, or in a retry loop that keeps the first success are not reported.",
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
		Documentation: "A function other than main and init that opens a database pool or dedicated connection, with sql.Open, sql.OpenDB, pgx's stdlib.OpenDB, sqlx's Open and Connect, pgxpool's New and NewWithConfig, or pgx.Connect and pgx.ConnectConfig, and closes it before returning creates one per call. When such a function runs per request or per job, every call pays the connection handshake and the process can exceed the server's connection limit. This opt-in rule reports such constructors whose result is a local variable the same function closes and does not let escape. One-shot commands that open a pool for their single run are correct and report too, which is why the rule is opt-in.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireControlFlow,
		Categories: []Category{CategoryPerformance},
		KnownLimitations: []string{
			"The result must be assigned to a variable declared in the function that the same function closes, directly or with defer; a pool closed by a helper or a cleanup function is not followed.",
			"A result that escapes is not reported: one that is returned or is a named result, stored into a field, map, slice, composite literal or channel, or captured by a function literal that is returned or stored, since the caller then owns it.",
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
				// is a handler itself and reports on its own.
				return handler && !httpHandlerFunction(info, literal)
			}
			call, _ := node.(*ast.CallExpr)
			if call == nil {
				return true
			}
			constructor, found := databaseConstructorCall(info, call)
			if found &&
				constructor.pool &&
				(handler || perIterationPool(info, call, stack)) {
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
			_, constructor := databaseConstructorCall(info, acquisition.call)
			if constructor &&
				declaredIn(object, body) &&
				bodyClosesObject(info, body, object) &&
				!poolEscapes(info, body, object) {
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
// whose result is a variable declared in that body and closed or
// discarded there, with arguments that do not depend on anything the loop
// declares or assigns, so every iteration opens the same pool again.
func perIterationPool(info *types.Info, call *ast.CallExpr, stack []ast.Node) bool {
	loop, body := innermostLoopBody(stack)
	if body == nil {
		return false
	}
	changing := loopVaryingObjects(info, loop, body)
	for _, argument := range call.Args {
		if expressionUsesAny(info, argument, changing) {
			return false
		}
	}
	parent := stack[len(stack) - 1]
	if _, discarded := parent.(*ast.ExprStmt); discarded {
		return true
	}
	assignment, _ := parent.(*ast.AssignStmt)
	if assignment == nil || len(assignment.Rhs) != 1 {
		return false
	}
	target, _ := assignment.Lhs[0].(*ast.Ident)
	if target == nil {
		return false
	}
	if target.Name == "_" {
		return true
	}
	object := info.ObjectOf(target)
	return declaredIn(object, body) && bodyClosesObject(info, body, object)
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

// poolEscapes reports whether object leaves the function: returned, stored
// into a field, map, slice, composite literal or channel, or captured by a
// function literal that is returned or stored. A named result is not
// declared in the body, so the caller never reaches this check for one.
func poolEscapes(info *types.Info, body *ast.BlockStmt, object types.Object) bool {
	escapes := false
	ast.PreorderStack(
		body,
		nil,
		func(node ast.Node, stack []ast.Node) bool {
			switch node := node.(type) {
			case *ast.ReturnStmt:
				for _, result := range node.Results {
					escapes = escapes || directObject(info, result) == object
				}
			case *ast.SendStmt:
				escapes = escapes || directObject(info, node.Value) == object
			case *ast.CompositeLit:
				escapes = escapes || expressionUsesObject(info, node, object)
			case *ast.AssignStmt:
				for index, target := range node.Lhs {
					if _, local := target.(*ast.Ident);
						local || index >= len(node.Rhs) {
						continue
					}
					escapes = escapes ||
						directObject(info, node.Rhs[index]) == object
				}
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
