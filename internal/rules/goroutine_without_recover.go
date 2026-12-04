package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"path/filepath"
	"strings"
)

type goroutineWithoutRecoverRule struct{}

// NewGoroutineWithoutRecoverRule constructs the restriction rule for
// goroutines started without a panic boundary.
func NewGoroutineWithoutRecoverRule() Rule {
	return goroutineWithoutRecoverRule{}
}

func (goroutineWithoutRecoverRule) Metadata() Metadata {
	includeTestsDefault := BooleanOption(false)
	return Metadata{
		ID: "goroutine-without-recover",
		Summary: "detects goroutines started without a deferred recover",
		Documentation: "A panic that escapes a goroutine terminates the whole process, including every request and job running beside it; unlike a Rust thread, whose panic stays inside its JoinHandle, nothing outside the goroutine can catch it. This restriction rule requires every function literal, or function or method declared in the same package, that a go statement starts to defer a recover before its work begins, directly or through a helper, so a project can contain panics at goroutine boundaries and report them instead of crashing. It is enabled only by exact rule ID because crashing on a programming error is often the intended behavior.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeGoStmt},
		Categories: []Category{CategorySafety, CategorySuspicious},
		Options: []OptionMetadata{
			{
				Name: "include-tests",
				Summary: "report goroutines in files whose base name ends in _test.go",
				Kind: OptionBoolean,
				Default: &includeTestsDefault,
			},
		},
		KnownLimitations: []string{
			"Only go statements that start a function literal, or a function or method declared in the same package, are checked; goroutines started through other packages, function values, errgroup.Group.Go, or similar helpers are not.",
			"Only the leading defer statements of the goroutine body count, because a panic before a defer is registered is not contained; declarations and assignments of constants, names, function literals, composite literals, and non-pointer fields may come before them. A leading defer is a panic boundary when it defers a function literal that calls recover, calls a function whose name contains recover in any letter case, or calls a function declared in the same package whose body calls recover; defer recover() itself does nothing and does not count. Whether the recovering code re-panics or a helper actually recovers is not checked further.",
			"Test files are excluded by default; include-tests enables the same policy for tests.",
			"No fix is offered because how to report a recovered panic is a program decision.",
		},
		Examples: []Example{
			{
				Title: "Contain the panic at the goroutine boundary",
				Incorrect: "go func() {\n\tprocess(job)\n}()",
				Correct: "go func() {\n\tdefer func() {\n\t\tif recovered := recover(); recovered != nil {\n\t\t\tlogger.Error(\"job panicked\", \"panic\", recovered)\n\t\t}\n\t}()\n\tprocess(job)\n}()",
			},
		},
	}
}

func (goroutineWithoutRecoverRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	statement, ok := node.(*ast.GoStmt)
	if !ok {
		return nil, fmt.Errorf("goroutine-without-recover requires a go statement")
	}
	if ctx == nil || ctx.Info() == nil || ctx.File() == nil {
		return nil, fmt.Errorf(
			"goroutine-without-recover requires type information and a source file",
		)
	}
	includeTests, found := ctx.BooleanOption("include-tests")
	if !found {
		return nil, fmt.Errorf(
			"goroutine-without-recover requires the include-tests option",
		)
	}
	if !includeTests && strings.HasSuffix(filepath.Base(ctx.File().Path()), "_test.go") {
		return nil, nil
	}
	body := goroutineBody(ctx, statement.Call)
	if body == nil || hasRecoverDefer(ctx, body) {
		return nil, nil
	}
	end := statement.Call.Fun.End()
	if literal, ok := ast.Unparen(statement.Call.Fun).(*ast.FuncLit); ok {
		end = literal.Type.End()
	}
	range_, err := ctx.PositionRange(statement.Go, end)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "goroutine-without-recover",
			Message: "goroutine has no deferred recover, so a panic in it terminates the process",
			Range: range_,
			Help: "defer a function that recovers and reports the panic at the start of the goroutine, or suppress with the reason a crash is intended",
		},
	}, nil
}

// goroutineBody returns the body that the go statement runs when it is a
// function literal or a function or method declared in the current package,
// and nil otherwise.
func goroutineBody(ctx *TypesContext, call *ast.CallExpr) *ast.BlockStmt {
	if literal, ok := ast.Unparen(call.Fun).(*ast.FuncLit); ok {
		return literal.Body
	}
	function := staticGoroutineCallee(ctx.Info(), call.Fun)
	if function == nil {
		return nil
	}
	declaration := packageFunctionDeclaration(ctx, function)
	if declaration == nil {
		return nil
	}
	return declaration.Body
}

// packageFunctionDeclaration returns the declaration of a function or method
// of the current package.
func packageFunctionDeclaration(ctx *TypesContext, function *types.Func) *ast.FuncDecl {
	if function.Pkg() == nil || function.Pkg() != ctx.Package() {
		return nil
	}
	build := func() any {
		declarations := make(map[types.Object]*ast.FuncDecl)
		files := []*ast.File{ctx.Syntax()}
		if syntax := ctx.PackageSyntax(); syntax != nil {
			files = files[:0]
			for index := range syntax.Len() {
				files = append(files, syntax.At(index))
			}
		}
		for _, file := range files {
			if file == nil {
				continue
			}
			for _, declaration := range file.Decls {
				function_, _ := declaration.(*ast.FuncDecl)
				if function_ == nil {
					continue
				}
				if object := ctx.Info().Defs[function_.Name]; object != nil {
					declarations[object] = function_
				}
			}
		}
		return declarations
	}
	var declarations map[types.Object]*ast.FuncDecl
	if syntax := ctx.PackageSyntax(); syntax != nil {
		declarations = syntax.memoized(
			"goroutine-without-recover",
			build,
		).(map[types.Object]*ast.FuncDecl)
	} else {
		declarations = ctx.memoized(
			"goroutine-without-recover",
			build,
		).(map[types.Object]*ast.FuncDecl)
	}
	return declarations[function.Origin()]
}

// staticGoroutineCallee returns the function or method a call expression
// names, through explicit generic instantiation, or nil for function values.
func staticGoroutineCallee(info *types.Info, expression ast.Expr) *types.Func {
	expression = ast.Unparen(expression)
	switch value := expression.(type) {
	case *ast.IndexExpr:
		return staticGoroutineCallee(info, value.X)
	case *ast.IndexListExpr:
		return staticGoroutineCallee(info, value.X)
	case *ast.Ident:
		function, _ := info.Uses[value].(*types.Func)
		return function
	case *ast.SelectorExpr:
		if selection := info.Selections[value]; selection != nil {
			if selection.Kind() == types.FieldVal {
				return nil
			}
			function, _ := selection.Obj().(*types.Func)
			return function
		}
		function, _ := info.Uses[value.Sel].(*types.Func)
		return function
	default:
		return nil
	}
}

// hasRecoverDefer reports whether one of the body's leading defer statements
// defers a call that recovers. Declarations and assignments that cannot panic
// may come between them; a defer after any other statement does not count,
// because a panic before it is not contained.
func hasRecoverDefer(ctx *TypesContext, body *ast.BlockStmt) bool {
	for _, statement := range body.List {
		deferred, _ := statement.(*ast.DeferStmt)
		if deferred == nil {
			if panicFreeSetup(ctx.Info(), statement) {
				continue
			}
			return false
		}
		if isRecoverCall(ctx.Info(), deferred.Call) {
			continue
		}
		if literal, ok := ast.Unparen(deferred.Call.Fun).(*ast.FuncLit); ok {
			if callsRecover(ctx.Info(), literal.Body) {
				return true
			}
			continue
		}
		if name := calleeName(deferred.Call.Fun);
			strings.Contains(strings.ToLower(name), "recover") {
			return true
		}
		function := staticGoroutineCallee(ctx.Info(), deferred.Call.Fun)
		if function == nil {
			continue
		}
		if declaration := packageFunctionDeclaration(ctx, function);
			declaration != nil &&
				declaration.Body != nil &&
				callsRecover(ctx.Info(), declaration.Body) {
			return true
		}
	}
	return false
}

// panicFreeSetup reports whether the statement only declares or assigns local
// names from values whose evaluation cannot panic.
func panicFreeSetup(info *types.Info, statement ast.Stmt) bool {
	switch value := statement.(type) {
	case *ast.DeclStmt:
		declaration, _ := value.Decl.(*ast.GenDecl)
		if declaration == nil {
			return false
		}
		for _, spec := range declaration.Specs {
			valueSpec, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for _, initial := range valueSpec.Values {
				if !panicFreeExpression(info, initial) {
					return false
				}
			}
		}
		return true
	case *ast.AssignStmt:
		if value.Tok != token.DEFINE && value.Tok != token.ASSIGN {
			return false
		}
		for _, left := range value.Lhs {
			if _, ok := ast.Unparen(left).(*ast.Ident); !ok {
				return false
			}
		}
		for _, right := range value.Rhs {
			if !panicFreeExpression(info, right) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

// panicFreeExpression reports whether evaluating the expression cannot
// panic: constants, names, function literals, composite literals of such
// values, their addresses, and fields read without a pointer indirection.
func panicFreeExpression(info *types.Info, expression ast.Expr) bool {
	expression = ast.Unparen(expression)
	if info.Types[expression].Value != nil {
		return true
	}
	switch value := expression.(type) {
	case *ast.Ident, *ast.BasicLit, *ast.FuncLit:
		return true
	case *ast.CompositeLit:
		for _, element := range value.Elts {
			if pair, ok := element.(*ast.KeyValueExpr); ok {
				element = pair.Value
			}
			if !panicFreeExpression(info, element) {
				return false
			}
		}
		return true
	case *ast.UnaryExpr:
		return value.Op == token.AND && panicFreeExpression(info, value.X)
	case *ast.SelectorExpr:
		selection := info.Selections[value]
		if selection == nil {
			_, qualified := info.Uses[value.Sel].(*types.Var)
			return qualified
		}
		return selection.Kind() == types.FieldVal &&
			!selection.Indirect() &&
			panicFreeExpression(info, value.X)
	default:
		return false
	}
}

func calleeName(expression ast.Expr) string {
	switch value := ast.Unparen(expression).(type) {
	case *ast.Ident:
		return value.Name
	case *ast.SelectorExpr:
		return value.Sel.Name
	case *ast.IndexExpr:
		return calleeName(value.X)
	case *ast.IndexListExpr:
		return calleeName(value.X)
	default:
		return ""
	}
}

// callsRecover reports whether the body calls the builtin recover outside
// nested function literals, where recover would not stop the panic.
func callsRecover(info *types.Info, body *ast.BlockStmt) bool {
	found := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if found {
				return false
			}
			switch value := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.CallExpr:
				if isRecoverCall(info, value) {
					found = true
				}
			}
			return !found
		},
	)
	return found
}

func isRecoverCall(info *types.Info, call *ast.CallExpr) bool {
	identifier, _ := ast.Unparen(call.Fun).(*ast.Ident)
	if identifier == nil {
		return false
	}
	builtin, _ := info.Uses[identifier].(*types.Builtin)
	return builtin != nil && builtin.Name() == "recover"
}
