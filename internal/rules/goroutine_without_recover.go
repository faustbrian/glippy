package rules

import (
	"fmt"
	"go/ast"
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
		Documentation: "A panic that escapes a goroutine terminates the whole process, including every request and job running beside it; unlike a Rust thread, whose panic stays inside its JoinHandle, nothing outside the goroutine can catch it. This restriction rule requires every function literal started with a go statement to defer a recover, directly or through a helper, so a project can contain panics at goroutine boundaries and report them instead of crashing. It is enabled only by exact rule ID because crashing on a programming error is often the intended behavior.",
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
			"A top-level defer in the goroutine body counts as a panic boundary when it defers a function literal that calls recover, or calls a function whose name contains recover in any letter case, or calls a function declared in the same package whose body calls recover; whether a helper actually recovers is not checked further.",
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
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("goroutine-without-recover requires type information")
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
	function, _ := calledFunctionObject(ctx.Info(), call).(*types.Func)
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
	return declarations[function]
}

// hasRecoverDefer reports whether a top-level statement of the body defers a
// call that recovers.
func hasRecoverDefer(ctx *TypesContext, body *ast.BlockStmt) bool {
	for _, statement := range body.List {
		deferred, _ := statement.(*ast.DeferStmt)
		if deferred == nil {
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
		function, _ := calledFunctionObject(ctx.Info(), deferred.Call).(*types.Func)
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
