package rules

import (
	"fmt"
	"go/ast"
	"go/types"
	"strings"
)

type databaseCallWithoutContextRule struct{}

type databaseCallWithoutContextVariantRule struct{}

const (
	databaseCallWithoutContextID = "database-call-without-context"
	databaseCallWithoutContextVariantID = "database-call-without-context-variant"
	pgxPackagePathPrefix = "github.com/jackc/pgx/v5"
	sqlxPackagePath = "github.com/jmoiron/sqlx"
	useContextVariantFix = "use-context-variant"
	passScopeContextFix = "pass-scope-context"
)

// NewDatabaseCallWithoutContextRule constructs the rule for database calls
// that drop a context that is in scope.
func NewDatabaseCallWithoutContextRule() Rule {
	return databaseCallWithoutContextRule{}
}

// NewDatabaseCallWithoutContextVariantRule constructs the restriction rule
// for context-free database/sql and sqlx calls where no context is in scope.
func NewDatabaseCallWithoutContextVariantRule() Rule {
	return databaseCallWithoutContextVariantRule{}
}

func (databaseCallWithoutContextRule) Metadata() Metadata {
	return Metadata{
		ID: databaseCallWithoutContextID,
		Summary: "detects database calls that drop a context that is in scope",
		Documentation: "A database call that does not carry the caller's context keeps running after the request is canceled or its deadline passes, and holds its pooled connection the whole time; under load, abandoned queries drain the pool. pgx v5 takes a context on every call, so the rule reports a pgx call whose context argument is context.Background() or context.TODO() written directly while a context is in scope. The same applies to the Context methods of database/sql and sqlx. database/sql and sqlx also keep methods such as Query, Exec, QueryRow, Prepare, Begin, Ping, Get and Select that run with context.Background internally; the rule reports a call to one of these that has a Context variant while a context is in scope. A context is in scope when a context.Context variable or an *http.Request variable is declared before the call. Calls in a defer statement, and pgx Rollback and Close calls anywhere, are not reported: pgx closes a connection whose Rollback or Close is canceled, so cleanup deliberately uses a root context.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategorySuspicious, CategoryPerformance},
		Fixes: []FixMetadata{
			{
				Name: useContextVariantFix,
				Description: "call the Context variant with the context in scope",
				Safety: FixSuggestion,
			},
			{
				Name: passScopeContextFix,
				Description: "pass the context in scope instead of a root context",
				Safety: FixSuggestion,
			},
		},
		KnownLimitations: []string{
			"A root context is reported only when it is written directly as the call's context argument; a root context stored in a variable first, or returned by a helper, is not followed.",
			"Calls in a defer statement, including inside a deferred function literal, are not reported, and neither are pgx Rollback and Close calls anywhere, such as _ = tx.Rollback(context.Background()) on an error branch, because cleanup must run even after the caller's context is canceled.",
			"The context in scope is taken from the nearest function that has one, preferring a context.Context over an *http.Request in that function. A context reached across a goroutine or callback function literal, such as one passed to t.Cleanup, http.HandleFunc or a shutdown hook, is reported without a fix and with help that names context.WithoutCancel, because that code may run after the caller returns. The fix is also withheld when more than one context of the chosen kind is visible, when one of the other kind is nearer, and when an existing argument would not fit the Context variant's parameters, as with sqlx.Get given a Queryer that is not a QueryerContext.",
			"Context-free calls made where no context is in scope, such as in main or init, are left to database-call-without-context-variant.",
			"Method values such as f := db.Query, and calls through wrappers and interfaces declared outside database/sql, sqlx and pgx, such as sqlc's DBTX, are not reported.",
			"Test files, generated files and packages with type errors are excluded. Tests commonly run setup queries with a root context.",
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

func (databaseCallWithoutContextVariantRule) Metadata() Metadata {
	return Metadata{
		ID: databaseCallWithoutContextVariantID,
		Summary: "detects context-free database/sql and sqlx calls where no context is in scope",
		Documentation: "database/sql and sqlx keep methods such as Query, Exec, QueryRow, Prepare, Begin, Ping, Get and Select that run with context.Background internally, so nothing can cancel them or give them a deadline. This restriction rule reports a call to one of these that has a Context variant on the same receiver or in the same package, made where no context is in scope, such as in main, init or a function that does not accept a context. Calls made while a context is in scope are reported by database-call-without-context instead.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryPerformance},
		KnownLimitations: []string{
			"No fix is offered, because the function first has to accept a context.",
			"Calls in a defer statement where a context is in scope are reported by neither this rule nor database-call-without-context.",
			"It is a restriction rule because a command-line tool or migration run from main may reasonably have no context to pass.",
			"Test files, generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Accept a context and use the Context variant",
				Incorrect: "func migrate(db *sql.DB) error {\n\t_, err := db.Exec(schema)\n\treturn err\n}",
				Correct: "func migrate(ctx context.Context, db *sql.DB) error {\n\t_, err := db.ExecContext(ctx, schema)\n\treturn err\n}",
			},
		},
	}
}

func (databaseCallWithoutContextRule) RunTypes(
	ctx *TypesContext,
	node ast.Node,
) ([]Finding, error) {
	return runDatabaseContextRule(ctx, node, databaseCallWithoutContextID, false)
}

func (databaseCallWithoutContextVariantRule) RunTypes(
	ctx *TypesContext,
	node ast.Node,
) ([]Finding, error) {
	return runDatabaseContextRule(ctx, node, databaseCallWithoutContextVariantID, true)
}

// runDatabaseContextRule reports the in-scope shapes, or with variantOnly the
// context-free calls made where no context is in scope.
func runDatabaseContextRule(
	ctx *TypesContext,
	node ast.Node,
	ruleID string,
	variantOnly bool,
) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil || ctx.Package() == nil {
		return nil, fmt.Errorf("%s requires type information", ruleID)
	}
	file, _ := node.(*ast.File)
	if file == nil {
		return nil, fmt.Errorf("%s requires a file", ruleID)
	}
	if strings.HasSuffix(ctx.File().Path(), "_test.go") {
		return nil, nil
	}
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
			finding, failure = databaseCallFinding(ctx, call, stack, variantOnly)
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
	call *ast.CallExpr,
	stack []ast.Node,
	variantOnly bool,
) (*Finding, error) {
	info := ctx.Info()
	function, receiver := databaseCallee(info, call)
	if function == nil {
		return nil, nil
	}
	scope := databaseContextInScope(ctx, stack, call)
	variant, variantFunction, extra := contextFreeVariant(function, receiver)
	if variantOnly {
		if variant == "" || scope.found {
			return nil, nil
		}
		range_, err := ctx.Range(call)
		if err != nil {
			return nil, err
		}
		return &Finding{
			MessageKey: databaseCallWithoutContextVariantID,
			Message: fmt.Sprintf(
				"%s runs with context.Background; use %s",
				databaseCallName(function, receiver),
				variant,
			),
			Range: range_,
			Help: fmt.Sprintf("accept a context.Context and pass it to %s", variant),
		}, nil
	}
	if scope.deferred || !scope.found {
		return nil, nil
	}
	if variant != "" {
		return contextFreeFinding(
			ctx,
			call,
			function,
			receiver,
			variant,
			variantFunction,
			extra,
			scope,
		)
	}
	if !databaseContextFunction(function) || len(call.Args) == 0 {
		return nil, nil
	}
	root, _ := ast.Unparen(call.Args[0]).(*ast.CallExpr)
	if root == nil {
		return nil, nil
	}
	rootName := rootContextFunction(info, root)
	if rootName == "" || pgxCleanupCall(function) {
		return nil, nil
	}
	range_, err := ctx.Range(root)
	if err != nil {
		return nil, err
	}
	finding := &Finding{
		MessageKey: "database-call-root-context",
		Message: fmt.Sprintf(
			"%s gets context.%s() although %s is in scope",
			databaseCallName(function, receiver),
			rootName,
			scope.name,
		),
		Range: range_,
		Help: fmt.Sprintf(
			"pass %s so the query stops when the caller is canceled",
			scope.replacement,
		),
	}
	if scope.fixable {
		finding.Fixes = []Fix{
			{
				Name: passScopeContextFix,
				Safety: FixSuggestion,
				Edits: []Edit{{Range: range_, NewText: scope.replacement}},
			},
		}
	} else if scope.crossed {
		finding.Help = "pass the caller's context, or context.WithoutCancel of it for work that must outlive the caller"
	} else {
		finding.Help = "pass the caller's context so the query stops when the caller is canceled"
	}
	return finding, nil
}

func contextFreeFinding(
	ctx *TypesContext,
	call *ast.CallExpr,
	function *types.Func,
	receiver types.Type,
	variant string,
	variantFunction *types.Func,
	extra string,
	scope databaseContextScope,
) (*Finding, error) {
	range_, err := ctx.Range(call)
	if err != nil {
		return nil, err
	}
	finding := &Finding{
		MessageKey: "database-call-without-context",
		Message: fmt.Sprintf(
			"%s runs with context.Background although %s is in scope; use %s",
			databaseCallName(function, receiver),
			scope.name,
			variant,
		),
		Range: range_,
		Help: fmt.Sprintf("pass %s to %s", scope.replacement, variant),
	}
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil ||
		!scope.fixable ||
		!variantAcceptsArguments(ctx.Info(), call, variantFunction, extra) {
		if scope.crossed {
			finding.Help = fmt.Sprintf(
				"pass the caller's context, or context.WithoutCancel of it for work that must outlive the caller, to %s",
				variant,
			)
		} else if !scope.fixable {
			finding.Help = fmt.Sprintf("pass the caller's context to %s", variant)
		}
		return finding, nil
	}
	method, err := ctx.Range(selector.Sel)
	if err != nil {
		return nil, err
	}
	arguments := scope.replacement + extra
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

// variantAcceptsArguments reports whether every existing argument of the
// call is assignable to the variant's parameter after the context and any
// inserted options argument.
func variantAcceptsArguments(
	info *types.Info,
	call *ast.CallExpr,
	variant *types.Func,
	extra string,
) bool {
	signature, _ := variant.Type().(*types.Signature)
	if signature == nil {
		return false
	}
	parameters := signature.Params()
	offset := 1
	if extra != "" {
		offset = 2
	}
	for index, argument := range call.Args {
		position := index + offset
		var parameter types.Type
		switch {
		case signature.Variadic() && position >= parameters.Len() - 1:
			parameter = parameters.At(parameters.Len() - 1).Type()
			if !(call.Ellipsis.IsValid() && index == len(call.Args) - 1) {
				slice, _ := parameter.(*types.Slice)
				if slice == nil {
					return false
				}
				parameter = slice.Elem()
			}
		case position < parameters.Len():
			parameter = parameters.At(position).Type()
		default:
			return false
		}
		argumentType := info.Types[argument].Type
		if argumentType == nil || !types.AssignableTo(argumentType, parameter) {
			return false
		}
	}
	return len(call.Args) + offset >= parameters.Len() - boolToInt(signature.Variadic())
}

func boolToInt(value bool) int {
	if value {
		return 1
	}
	return 0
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

// contextFreeVariant returns the name and function of the Context variant
// of a database/sql or sqlx function that runs without a context, and any
// argument the variant needs after the context, or an empty name.
func contextFreeVariant(function *types.Func, receiver types.Type) (string, *types.Func, string) {
	path := function.Pkg().Path()
	if path != databaseSQLPackagePath && path != sqlxPackagePath {
		return "", nil, ""
	}
	signature, _ := function.Type().(*types.Signature)
	if signature == nil || firstParameterIsContext(signature) {
		return "", nil, ""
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
		return "", nil, ""
	}
	variantSignature, _ := variantFunction.Type().(*types.Signature)
	if variantSignature == nil || !firstParameterIsContext(variantSignature) {
		return "", nil, ""
	}
	return variant, variantFunction, extra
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

type databaseContextScope struct {
	found bool
	deferred bool
	crossed bool
	name string
	replacement string
	fixable bool
}

type databaseContextCandidate struct {
	level int
	depth int
	name string
	replacement string
	request bool
	crossed bool
}

// databaseContextInScope finds the contexts a call can use: context.Context
// variables declared before the call, and *http.Request variables through
// their Context method. A call inside a defer statement or a deferred
// function literal is marked deferred. A context reached across a goroutine
// or callback function literal, or one of several visible contexts, is in
// scope but not offered as a fix.
func databaseContextInScope(
	ctx *TypesContext,
	stack []ast.Node,
	call *ast.CallExpr,
) databaseContextScope {
	info := ctx.Info()
	boundaries := make(map[*types.Scope]bool)
	functions := make(map[*types.Scope]bool)
	result := databaseContextScope{}
	for index, node := range stack {
		switch value := node.(type) {
		case *ast.DeferStmt:
			result.deferred = true
		case *ast.FuncDecl:
			if scope := info.Scopes[value.Type]; scope != nil {
				functions[scope] = true
			}
		case *ast.FuncLit:
			scope := info.Scopes[value.Type]
			if scope == nil {
				continue
			}
			functions[scope] = true
			if index > 0 && callbackLiteral(stack, index, value) {
				boundaries[scope] = true
			}
		}
	}
	packageScope := ctx.Package().Scope()
	innermost := packageScope.Innermost(call.Pos())
	candidates := make([]databaseContextCandidate, 0)
	crossed := false
	level := 0
	depth := 0
	for scope := innermost;
		scope != nil && scope != packageScope && scope != types.Universe;
		scope = scope.Parent() {
		for _, name := range scope.Names() {
			variable, _ := scope.Lookup(name).(*types.Var)
			if variable == nil || name == "_" || variable.Pos() >= call.Pos() {
				continue
			}
			if _, visible := innermost.LookupParent(name, call.Pos());
				visible != variable {
				continue
			}
			candidate := databaseContextCandidate{
				name: name,
				replacement: name,
				crossed: crossed,
				level: level,
				depth: depth,
			}
			switch {
			case isStandardContext(variable.Type()):
			case namedReceiver(variable.Type(), netHTTPPackagePath, "Request") &&
				responsePointerType(variable.Type()):
				candidate.name = name + ".Context()"
				candidate.replacement = candidate.name
				candidate.request = true
			default:
				continue
			}
			candidates = append(candidates, candidate)
		}
		if boundaries[scope] {
			crossed = true
		}
		if functions[scope] {
			level++
		}
		depth++
	}
	if len(candidates) == 0 {
		return result
	}
	nearest := candidates[0].level
	for _, candidate := range candidates {
		nearest = min(nearest, candidate.level)
	}
	chosen := -1
	for index, candidate := range candidates {
		if candidate.level == nearest && !candidate.request {
			chosen = index
			break
		}
	}
	if chosen < 0 {
		for index, candidate := range candidates {
			if candidate.level == nearest {
				chosen = index
				break
			}
		}
	}
	picked := candidates[chosen]
	result.found = true
	result.name = picked.name
	result.replacement = picked.replacement
	result.crossed = picked.crossed
	result.fixable = !picked.crossed
	for index, candidate := range candidates {
		if index == chosen {
			continue
		}
		if candidate.request == picked.request || candidate.depth < picked.depth {
			// Another visible context of the same kind, or a nearer one of the
			// other kind, makes the choice ambiguous.
			result.fixable = false
		}
	}
	return result
}

// callbackLiteral reports whether the function literal at stack[index] runs
// later than the code around it: launched with go, or passed as an argument
// to a call, such as t.Cleanup or a shutdown hook.
func callbackLiteral(stack []ast.Node, index int, literal *ast.FuncLit) bool {
	call, _ := stack[index - 1].(*ast.CallExpr)
	if call == nil {
		return false
	}
	for _, argument := range call.Args {
		if ast.Unparen(argument) == literal {
			return true
		}
	}
	if ast.Unparen(call.Fun) == literal && index > 1 {
		_, launched := stack[index - 2].(*ast.GoStmt)
		return launched
	}
	return false
}

func responsePointerType(type_ types.Type) bool {
	_, pointer := types.Unalias(type_).(*types.Pointer)
	return pointer
}

// pgxCleanupCall reports whether a function is a pgx Rollback or Close,
// which must run with a context that is not canceled: pgx closes the
// connection instead of returning it to the pool when cleanup is canceled.
func pgxCleanupCall(function *types.Func) bool {
	signature, _ := function.Type().(*types.Signature)
	return signature != nil &&
		signature.Recv() != nil &&
		function.Pkg() != nil &&
		strings.HasPrefix(function.Pkg().Path() + "/", pgxPackagePathPrefix + "/") &&
		(function.Name() == "Rollback" || function.Name() == "Close")
}
