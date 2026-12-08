package rules

import (
	"fmt"
	"go/ast"
	"go/types"
	"strings"

	"golang.org/x/tools/go/types/typeutil"
)

type exportedFunctionPanicsRule struct{}

// NewExportedFunctionPanicsRule constructs the rule for exported functions
// and methods that can reach a panic call within their package.
func NewExportedFunctionPanicsRule() Rule {
	return exportedFunctionPanicsRule{}
}

func (exportedFunctionPanicsRule) Metadata() Metadata {
	return Metadata{
		ID: "exported-function-panics",
		Summary: "detects exported functions and methods that can reach a panic call in their package without recovering",
		Documentation: "Code Review Comments, Effective Go and the Uber and Google style guides agree that a library reports failures as errors, and that a panic used inside a package must not escape it: a caller in another package cannot see from the signature that it has to recover, so a panic there crashes a program that followed the API. This restriction rule reports an exported function, or an exported method of an exported type, in a package other than main that calls panic directly or through functions and methods of the same package it calls statically, unless a function on that path defers a function literal, or a function of the package, that calls recover. Functions whose name starts with Must panic by convention and are not reported, but a call to one still counts. The restriction rule direct-panic reports every panic call wherever it is; this rule reports only the panics that reach a package's exported API.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		Categories: []Category{CategorySafety, CategoryMaintainability},
		KnownLimitations: []string{
			"Only calls the type checker resolves statically to a function or concrete method of the same package are followed; calls through interfaces, function values and other packages, including the standard library, are not.",
			"Function literals, including goroutines and callbacks, are not followed, and neither are functions started with a go statement.",
			"A panic that cannot happen, such as an unreachable default case, is reported; that is why this is a restriction rule. Runtime panics such as a nil dereference or an index out of range are not.",
			"A deferred function literal that calls recover, or a deferred call of a package function whose own body calls recover, counts as recovering every panic on the path, even when it re-panics. A recover deferred after the panic, or only on some paths, still counts.",
			"Test files and main packages are not checked.",
			"No fix is offered because the right way to report the failure is an API decision.",
		},
		Examples: []Example{
			{
				Title: "Return an error from the exported API",
				Incorrect: "func Parse(text string) Config {\n\tconfig, err := parse(text)\n\tif err != nil {\n\t\tpanic(err)\n\t}\n\treturn config\n}",
				Correct: "func Parse(text string) (Config, error) {\n\treturn parse(text)\n}",
			},
		},
	}
}

type panicPath struct {
	site *ast.CallExpr
	via *types.Func
}

type panicFunction struct {
	declaration *ast.FuncDecl
	file PackageFile
	recovers bool
	deferred []*types.Func
	direct *ast.CallExpr
	callees []*types.Func
}

func (exportedFunctionPanicsRule) RunPackage(ctx *PackageContext) ([]PackageFinding, error) {
	if ctx == nil || ctx.Info() == nil || ctx.Package() == nil {
		return nil, fmt.Errorf("exported-function-panics requires type information")
	}
	if ctx.Package().Name() == "main" {
		return []PackageFinding{}, nil
	}
	info := ctx.Info()
	functions := make(map[*types.Func]*panicFunction)
	order := make([]*types.Func, 0)
	for _, file := range ctx.Files() {
		if file.Syntax() == nil ||
			file.Source() == nil ||
			strings.HasSuffix(file.Source().Path(), "_test.go") {
			continue
		}
		for _, declaration := range file.Syntax().Decls {
			function, _ := declaration.(*ast.FuncDecl)
			if function == nil || function.Body == nil {
				continue
			}
			if object, ok := info.Defs[function.Name].(*types.Func); ok {
				functions[object] = scanPanicFunction(
					info,
					ctx.Package(),
					file,
					function,
				)
				order = append(order, object)
			}
		}
	}
	// A deferred call of a package function that calls recover itself
	// recovers too.
	for _, function := range functions {
		for _, deferred := range function.deferred {
			if handler, found := functions[deferred];
				found && callsBuiltin(info, handler.declaration.Body, "recover") {
				function.recovers = true
			}
		}
	}
	paths := make(map[*types.Func]panicPath)
	for object, function := range functions {
		if function.direct != nil && !function.recovers {
			paths[object] = panicPath{site: function.direct}
		}
	}
	for changed := true; changed; {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		changed = false
		for _, object := range order {
			function := functions[object]
			if _, known := paths[object]; known || function.recovers {
				continue
			}
			for _, callee := range function.callees {
				if path, panics := paths[callee]; panics {
					paths[object] = panicPath{site: path.site, via: callee}
					changed = true
					break
				}
			}
		}
	}
	findings := make([]PackageFinding, 0)
	for _, object := range order {
		path, panics := paths[object]
		function := functions[object]
		if !panics ||
			!function.file.Target() ||
			!exportedAPIFunction(object) ||
			strings.HasPrefix(object.Name(), "Must") {
			continue
		}
		finding, err := exportedPanicFinding(ctx, function, object, path)
		if err != nil {
			return nil, err
		}
		findings = append(findings, PackageFinding{File: function.file, Finding: finding})
	}
	return findings, nil
}

func exportedPanicFinding(
	ctx *PackageContext,
	function *panicFunction,
	object *types.Func,
	path panicPath,
) (Finding, error) {
	name, err := function.file.Range(function.declaration.Name)
	if err != nil {
		return Finding{}, err
	}
	kind := "function"
	if function.declaration.Recv != nil {
		kind = "method"
	}
	message := fmt.Sprintf("exported %s %s can panic", kind, object.Name())
	if path.via != nil {
		message += " through " + path.via.Name()
	}
	finding := Finding{
		MessageKey: "exported-function-panics",
		Message: message,
		Range: name,
		Help: "return an error, recover before returning, or name the function Must" +
			object.Name(),
	}
	if ctx.FileSet().PositionFor(path.site.Pos(), false).Filename ==
		function.file.Source().Path() {
		site, err := function.file.Range(path.site)
		if err != nil {
			return Finding{}, err
		}
		finding.Related = []Related{
			{Range: site, Message: "panics here", Label: "panics here"},
		}
	}
	return finding, nil
}

// scanPanicFunction records a function's first direct panic call, whether it
// defers a recovering function literal, the functions and methods of the
// package it defers by name, and those it calls statically, outside function
// literals and go statements.
func scanPanicFunction(
	info *types.Info,
	package_ *types.Package,
	file PackageFile,
	declaration *ast.FuncDecl,
) *panicFunction {
	function := &panicFunction{declaration: declaration, file: file}
	ast.Inspect(
		declaration.Body,
		func(node ast.Node) bool {
			switch value := node.(type) {
			case *ast.FuncLit, *ast.GoStmt:
				return false
			case *ast.DeferStmt:
				if literal, ok := ast.Unparen(value.Call.Fun).(*ast.FuncLit); ok {
					function.recovers = function.recovers ||
						callsBuiltin(info, literal.Body, "recover")
				} else if callee := typeutil.StaticCallee(info, value.Call);
					callee != nil && callee.Pkg() == package_ {
					function.deferred = append(
						function.deferred,
						callee.Origin(),
					)
				}
			case *ast.CallExpr:
				if builtinCall(info, value, "panic") {
					if function.direct == nil {
						function.direct = value
					}
					return true
				}
				callee := typeutil.StaticCallee(info, value)
				if callee != nil && callee.Pkg() == package_ {
					function.callees = append(function.callees, callee.Origin())
				}
			}
			return true
		},
	)
	return function
}

// callsBuiltin reports whether a block calls the named builtin outside nested
// function literals.
func callsBuiltin(info *types.Info, body *ast.BlockStmt, name string) bool {
	found := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if _, literal := node.(*ast.FuncLit); literal || found {
				return false
			}
			if call, ok := node.(*ast.CallExpr); ok && builtinCall(info, call, name) {
				found = true
			}
			return !found
		},
	)
	return found
}
