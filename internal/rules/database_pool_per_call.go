package rules

import (
	"fmt"
	"go/ast"
	"go/types"
	"strings"

	"golang.org/x/tools/go/types/typeutil"
)

type databasePoolPerRequestRule struct{}

type databasePoolPerCallRule struct{}

// poolConstructors lists the functions that open a database connection
// pool or a dedicated connection.
var poolConstructors = map[string]bool{
	databaseSQLPackagePath + ".Open": true,
	databaseSQLPackagePath + ".OpenDB": true,
	pgxpoolPackagePath + ".New": true,
	pgxpoolPackagePath + ".NewWithConfig": true,
	pgxPackagePath + ".Connect": true,
	pgxPackagePath + ".ConnectConfig": true,
}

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
		Documentation: "sql.Open, sql.OpenDB, pgxpool.New, pgxpool.NewWithConfig, pgx.Connect and pgx.ConnectConfig each open new server connections and, for pools, start background maintenance. Calling one inside a loop or for every HTTP request multiplies connections by the request rate, pays a TCP, TLS and authentication handshake on every call, and under load takes Postgres past max_connections. A pool belongs to the process: open it once at startup and share it. This rule reports those constructors when they are called inside a for or range loop body, or inside a function or function literal that takes an http.ResponseWriter and an *http.Request.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireControlFlow,
		Categories: []Category{CategoryPerformance, CategorySuspicious},
		KnownLimitations: []string{
			"Handlers are recognized by their (http.ResponseWriter, *http.Request) parameters; message and RPC handlers with other signatures, and constructors reached through helpers, are not followed.",
			"A loop is the enclosing for or range statement in the same function; a constructor in a function literal that runs inside a loop is checked against the literal's own body only.",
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
		Summary: "detects functions that open and close a database pool within one call",
		Documentation: "A function other than main that opens a database pool or connection with sql.Open, sql.OpenDB, pgxpool.New, pgxpool.NewWithConfig, pgx.Connect or pgx.ConnectConfig and closes it before returning creates a pool per call. When such a function runs per request or per job, every call pays the connection handshake and the process can exceed the server's connection limit. This opt-in rule reports such constructors whose result is closed in the same function. One-shot commands that open a pool for their single run are correct and report too, which is why the rule is opt-in.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireControlFlow,
		Categories: []Category{CategoryPerformance},
		KnownLimitations: []string{
			"The pool must be assigned to a local variable that the same function closes, directly or with defer; a pool closed by a helper or a cleanup function is not followed.",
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
			if _, nested := node.(*ast.FuncLit); nested {
				return false
			}
			call, _ := node.(*ast.CallExpr)
			if call != nil &&
				poolConstructorCall(info, call) &&
				(handler || insideLoopBody(stack)) {
				calls = append(calls, call)
			}
			return true
		},
	)
	return poolFindings(
		ctx,
		calls,
		"pool-per-request",
		"database pool is opened inside a loop or request handler",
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
			if found &&
				poolConstructorCall(info, acquisition.call) &&
				acquisition.identifiers[0] != nil &&
				bodyClosesObject(
					info,
					body,
					info.ObjectOf(acquisition.identifiers[0]),
				) {
				calls = append(calls, acquisition.call)
			}
			return true
		},
	)
	return poolFindings(
		ctx,
		calls,
		"pool-per-call",
		"database pool is opened and closed within one call",
		"open the pool once and pass it in, or accept the cost in a one-shot command",
	)
}

func poolFindings(
	ctx *ControlFlowContext,
	calls []*ast.CallExpr,
	messageKey string,
	message string,
	help string,
) ([]Finding, error) {
	findings := make([]Finding, 0, len(calls))
	for _, call := range calls {
		range_, err := ctx.Range(call)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: messageKey,
				Message: message,
				Range: range_,
				Help: help,
			},
		)
	}
	return findings, nil
}

func poolConstructorCall(info *types.Info, call *ast.CallExpr) bool {
	function, _ := typeutil.Callee(info, call).(*types.Func)
	return function != nil &&
		function.Pkg() != nil &&
		function.Signature().Recv() == nil &&
		poolConstructors[function.Pkg().Path() + "." + function.Name()]
}

// insideLoopBody reports whether the innermost enclosing loop statement in
// stack contains the current node in its body rather than its header.
func insideLoopBody(stack []ast.Node) bool {
	for index := len(stack) - 1; index > 0; index-- {
		var body *ast.BlockStmt
		switch loop := stack[index - 1].(type) {
		case *ast.ForStmt:
			body = loop.Body
		case *ast.RangeStmt:
			body = loop.Body
		default:
			continue
		}
		if stack[index] == body {
			return true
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
