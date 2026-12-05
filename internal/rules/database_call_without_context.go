package rules

import (
	"fmt"
	"go/ast"
	"go/types"
	"strings"
)

type databaseCallWithoutContextRule struct{}

const (
	databaseCallWithoutContextID = "database-call-without-context"
	pgxPackagePathPrefix = "github.com/jackc/pgx/v5"
	sqlxPackagePath = "github.com/jmoiron/sqlx"
	useContextVariantFix = "use-context-variant"
	passScopeContextFix = "pass-scope-context"
)

// NewDatabaseCallWithoutContextRule constructs the rule for database calls
// that run without the caller's context.
func NewDatabaseCallWithoutContextRule() Rule {
	return databaseCallWithoutContextRule{}
}

func (databaseCallWithoutContextRule) Metadata() Metadata {
	return Metadata{
		ID: databaseCallWithoutContextID,
		Summary: "detects database calls that run without the caller's context",
		Documentation: "A database call that does not carry the caller's context keeps running after the request is canceled or its deadline passes, and holds its pooled connection the whole time; under load, abandoned queries drain the pool. pgx v5 takes a context on every call, so the rule reports a pgx call whose context argument is context.Background() or context.TODO() written directly while the enclosing function has a context.Context parameter. The same applies to the Context methods of database/sql and sqlx. database/sql and sqlx also keep methods such as Query, Exec, QueryRow, Prepare, Begin, Ping, Get and Select that run with context.Background internally; the rule reports every call to one of these that has a Context variant on the same receiver.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategorySuspicious, CategoryPerformance},
		Fixes: []FixMetadata{
			{
				Name: useContextVariantFix,
				Description: "call the Context variant with the enclosing function's context",
				Safety: FixSuggestion,
			},
			{
				Name: passScopeContextFix,
				Description: "pass the enclosing function's context instead of a root context",
				Safety: FixSuggestion,
			},
		},
		KnownLimitations: []string{
			"A root context is reported only when it is written directly as the call's context argument; a root context stored in a variable first, or returned by a helper, is not followed.",
			"The context in scope is the nearest enclosing function's context.Context parameter, including one captured by a function literal. A function whose context parameter is blank, and request contexts reachable only through *http.Request, are not treated as a context in scope.",
			"A context-free database/sql or sqlx call is reported even when no context is in scope, because the call still cannot be canceled; the fix is offered only when a context is in scope.",
			"Method values such as f := db.Query, and calls through interfaces declared outside database/sql, sqlx and pgx, are not reported.",
			"Test files, generated files and packages with type errors are excluded. Tests commonly run setup queries with a root context, and a canceled test context there would only make cleanup fail.",
			"Both fixes are suggestions because a query that inherits the caller's context stops when the caller is canceled, which is the intent but changes behavior for work that must finish.",
		},
		Examples: []Example{
			{
				Title: "Pass the caller's context to pgx",
				Incorrect: "func Load(ctx context.Context, pool *pgxpool.Pool) error {\n\t_, err := pool.Exec(context.Background(), query)\n\treturn err\n}",
				Correct: "func Load(ctx context.Context, pool *pgxpool.Pool) error {\n\t_, err := pool.Exec(ctx, query)\n\treturn err\n}",
			},
			{
				Title: "Use the database/sql Context variant",
				Incorrect: "func Load(ctx context.Context, db *sql.DB) error {\n\t_, err := db.Exec(query)\n\treturn err\n}",
				Correct: "func Load(ctx context.Context, db *sql.DB) error {\n\t_, err := db.ExecContext(ctx, query)\n\treturn err\n}",
			},
		},
	}
}

func (databaseCallWithoutContextRule) RunTypes(
	ctx *TypesContext,
	node ast.Node,
) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("%s requires type information", databaseCallWithoutContextID)
	}
	file, _ := node.(*ast.File)
	if file == nil {
		return nil, fmt.Errorf("%s requires a file", databaseCallWithoutContextID)
	}
	if strings.HasSuffix(ctx.File().Path(), "_test.go") {
		return nil, nil
	}
	info := ctx.Info()
	findings := make([]Finding, 0)
	var stack []ast.Node
	var failure error
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			if failure != nil {
				return false
			}
			if node == nil {
				stack = stack[:len(stack) - 1]
				return true
			}
			stack = append(stack, node)
			call, _ := node.(*ast.CallExpr)
			if call == nil {
				return true
			}
			var finding *Finding
			finding, failure = databaseCallFinding(ctx, info, call, stack)
			if finding != nil {
				findings = append(findings, *finding)
			}
			return failure == nil
		},
	)
	if failure != nil {
		return nil, failure
	}
	return findings, nil
}

func databaseCallFinding(
	ctx *TypesContext,
	info *types.Info,
	call *ast.CallExpr,
	stack []ast.Node,
) (*Finding, error) {
	function, receiver := databaseCallee(info, call)
	if function == nil {
		return nil, nil
	}
	if variant, extra := contextFreeVariant(function, receiver); variant != "" {
		return contextFreeFinding(ctx, call, function, receiver, variant, extra, stack)
	}
	if !databaseContextFunction(function) || len(call.Args) == 0 {
		return nil, nil
	}
	root, _ := ast.Unparen(call.Args[0]).(*ast.CallExpr)
	if root == nil {
		return nil, nil
	}
	rootName := rootContextFunction(info, root)
	scope := enclosingContextParameter(info, stack, call)
	if rootName == "" || scope == "" {
		return nil, nil
	}
	range_, err := ctx.Range(root)
	if err != nil {
		return nil, err
	}
	name := databaseCallName(function, receiver)
	return &Finding{
		MessageKey: "database-call-root-context",
		Message: fmt.Sprintf(
			"%s gets context.%s() although %s is in scope",
			name,
			rootName,
			scope,
		),
		Range: range_,
		Help: fmt.Sprintf("pass %s so the query stops when the caller is canceled", scope),
		Fixes: []Fix{
			{
				Name: passScopeContextFix,
				Safety: FixSuggestion,
				Edits: []Edit{{Range: range_, NewText: scope}},
			},
		},
	}, nil
}

func contextFreeFinding(
	ctx *TypesContext,
	call *ast.CallExpr,
	function *types.Func,
	receiver types.Type,
	variant string,
	extra string,
	stack []ast.Node,
) (*Finding, error) {
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil {
		return nil, nil
	}
	range_, err := ctx.Range(call)
	if err != nil {
		return nil, err
	}
	name := databaseCallName(function, receiver)
	finding := &Finding{
		MessageKey: "database-call-without-context",
		Message: fmt.Sprintf("%s runs with context.Background; use %s", name, variant),
		Range: range_,
		Help: fmt.Sprintf("accept a context.Context and pass it to %s", variant),
	}
	scope := enclosingContextParameter(ctx.Info(), stack, call)
	if scope == "" {
		return finding, nil
	}
	finding.Help = fmt.Sprintf("pass %s to %s", scope, variant)
	method, err := ctx.Range(selector.Sel)
	if err != nil {
		return nil, err
	}
	arguments := scope + extra
	if len(call.Args) > 0 {
		arguments += ", "
	}
	insertion, err := ctx.PositionRange(call.Lparen + 1, call.Lparen + 1)
	if err != nil {
		return nil, err
	}
	finding.Fixes = []Fix{
		{
			Name: useContextVariantFix,
			Safety: FixSuggestion,
			Edits: []Edit{
				{Range: method, NewText: variant},
				{Range: insertion, NewText: arguments},
			},
		},
	}
	return finding, nil
}

// databaseCallee returns the statically called function when it belongs to
// database/sql, sqlx or pgx v5, and the receiver type for a method call.
func databaseCallee(info *types.Info, call *ast.CallExpr) (*types.Func, types.Type) {
	var function *types.Func
	var receiver types.Type
	switch callee := ast.Unparen(call.Fun).(type) {
	case *ast.SelectorExpr:
		if selection := info.Selections[callee]; selection != nil {
			if selection.Kind() != types.MethodVal {
				return nil, nil
			}
			function, _ = selection.Obj().(*types.Func)
			receiver = selection.Recv()
		} else {
			function, _ = info.Uses[callee.Sel].(*types.Func)
		}
	case *ast.Ident:
		function, _ = info.Uses[callee].(*types.Func)
	}
	if function == nil || function.Pkg() == nil || !databasePackage(function.Pkg().Path()) {
		return nil, nil
	}
	return function, receiver
}

func databasePackage(path string) bool {
	return path == databaseSQLPackagePath ||
		path == sqlxPackagePath ||
		path == pgxPackagePathPrefix ||
		strings.HasPrefix(path, pgxPackagePathPrefix + "/")
}

// contextFreeVariant returns the name of the Context variant of a
// database/sql or sqlx function that runs without a context, and any
// argument the variant needs after the context, or an empty name.
func contextFreeVariant(function *types.Func, receiver types.Type) (string, string) {
	path := function.Pkg().Path()
	if path != databaseSQLPackagePath && path != sqlxPackagePath {
		return "", ""
	}
	signature, _ := function.Type().(*types.Signature)
	if signature == nil || firstParameterIsContext(signature) {
		return "", ""
	}
	name := function.Name()
	variant, extra := name + "Context", ""
	switch name {
	case "Begin":
		variant, extra = "BeginTx", ", nil"
	case "Beginx":
		variant, extra = "BeginTxx", ", nil"
	case "MustBegin":
		variant, extra = "MustBeginTx", ", nil"
	}
	var candidate types.Object
	if receiver != nil {
		candidate, _, _ = types.LookupFieldOrMethod(receiver, true, nil, variant)
	} else if signature.Recv() == nil {
		candidate = function.Pkg().Scope().Lookup(variant)
	}
	variantFunction, _ := candidate.(*types.Func)
	if variantFunction == nil {
		return "", ""
	}
	variantSignature, _ := variantFunction.Type().(*types.Signature)
	if variantSignature == nil || !firstParameterIsContext(variantSignature) {
		return "", ""
	}
	return variant, extra
}

// databaseContextFunction reports whether a database function takes a
// context.Context as its first parameter.
func databaseContextFunction(function *types.Func) bool {
	signature, _ := function.Type().(*types.Signature)
	return signature != nil && firstParameterIsContext(signature)
}

func firstParameterIsContext(signature *types.Signature) bool {
	return signature.Params().Len() > 0 && isStandardContext(signature.Params().At(0).Type())
}

// databaseCallName names the called function as package.Type.Method or
// package.Function.
func databaseCallName(function *types.Func, receiver types.Type) string {
	if receiver != nil {
		type_ := types.Unalias(receiver)
		if pointer, ok := type_.(*types.Pointer); ok {
			type_ = types.Unalias(pointer.Elem())
		}
		if named, ok := type_.(*types.Named); ok && named.Obj().Pkg() != nil {
			return named.Obj().Pkg().Name() +
				"." +
				named.Obj().Name() +
				"." +
				function.Name()
		}
	}
	return function.Pkg().Name() + "." + function.Name()
}

// enclosingContextParameter returns the name of the context.Context
// parameter of the nearest enclosing function that declares one, or an
// empty string when that parameter is blank, when no function declares one,
// or when a declaration of the same name that is not a context hides it
// at the call.
func enclosingContextParameter(info *types.Info, stack []ast.Node, call *ast.CallExpr) string {
	for index := len(stack) - 1; index >= 0; index-- {
		var function *ast.FuncType
		switch value := stack[index].(type) {
		case *ast.FuncDecl:
			function = value.Type
		case *ast.FuncLit:
			function = value.Type
		default:
			continue
		}
		if function.Params == nil {
			continue
		}
		for _, field := range function.Params.List {
			if !isStandardContext(info.TypeOf(field.Type)) {
				continue
			}
			if len(field.Names) == 0 || field.Names[0].Name == "_" {
				return ""
			}
			name := field.Names[0]
			scope := info.Scopes[function]
			if scope == nil {
				return ""
			}
			_, visible := scope.Innermost(call.Pos()).LookupParent(
				name.Name,
				call.Pos(),
			)
			if visible == nil || !isStandardContext(visible.Type()) {
				return ""
			}
			return name.Name
		}
	}
	return ""
}
