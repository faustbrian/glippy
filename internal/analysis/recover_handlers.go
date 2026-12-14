package analysis

import (
	"go/ast"
	"go/types"

	"golang.org/x/tools/go/packages"
	"golang.org/x/tools/go/types/typeutil"
)

// recoverer reports whether function, or the origin of an instance,
// calls the built-in recover in its own body, so deferring a call to it
// can stop a panic.
func (f *nativeEffectFacts) recoverer(function *types.Func) bool {
	if f == nil {
		return false
	}
	_, found := f.recoverers[stableFunctionIdentity(function.Origin())]
	return found
}

// recovererFactory reports whether function returns, on some path, a
// function that calls the built-in recover directly, or the result of
// another such factory, so deferring a call of its result can stop a
// panic.
func (f *nativeEffectFacts) recovererFactory(function *types.Func) bool {
	if f == nil {
		return false
	}
	_, found := f.recovererFactories[stableFunctionIdentity(function)]
	return found
}

// addRecoverHandlers records the functions of well-typed packages that
// call the built-in recover directly, and then the functions that return
// such a function. Any definition counts, build-variant ones included,
// since the facts only withhold return states.
func (f *nativeEffectFacts) addRecoverHandlers(packages_ []*packages.Package) {
	type definition struct {
		declaration *ast.FuncDecl
		info *types.Info
		identity string
	}
	var definitions []definition
	for _, pkg := range packages_ {
		if pkg == nil || pkg.TypesInfo == nil || pkg.IllTyped {
			continue
		}
		for _, file := range pkg.Syntax {
			for _, declaration := range file.Decls {
				function, _ := declaration.(*ast.FuncDecl)
				if function == nil || function.Body == nil {
					continue
				}
				object, _ := pkg.TypesInfo.Defs[function.Name].(*types.Func)
				definitions = append(
					definitions,
					definition{
						function,
						pkg.TypesInfo,
						stableFunctionIdentity(object),
					},
				)
			}
		}
	}
	for _, current := range definitions {
		if callsRecoverDirectly(current.declaration.Body, current.info) {
			f.recoverers[current.identity] = struct{}{}
		}
	}
	// A factory may return another factory's result, declared later or
	// in a cycle, so the set grows until a pass adds nothing: the least
	// fixed point, in which a cycle without a recoverer has no fact.
	for changed := true; changed; {
		changed = false
		for _, current := range definitions {
			_, found := f.recovererFactories[current.identity]
			if !found &&
				returnsRecoverer(
					current.declaration,
					current.info,
					f.recoverer,
					f.recovererFactory,
				) {
				f.recovererFactories[current.identity] = struct{}{}
				changed = true
			}
		}
	}
}

// returnsRecoverer reports whether some return statement of declaration
// itself gives one result, a function literal that calls recover
// directly, a name of a function or method that recovers directly, or a
// static call of a factory (DEVELOP-7526). Only a function result can be
// called, so no other result type needs ruling out.
func returnsRecoverer(
	declaration *ast.FuncDecl,
	info *types.Info,
	recovers func(*types.Func) bool,
	factories func(*types.Func) bool,
) bool {
	found := false
	for _, statement := range explicitFunctionReturns(declaration.Body) {
		if found || len(statement.Results) != 1 {
			continue
		}
		switch result := ast.Unparen(statement.Results[0]).(type) {
		case *ast.FuncLit:
			found = callsRecoverDirectly(result.Body, info)
		case *ast.CallExpr:
			// A dynamic factory call gives nil, which no fact names.
			found = factories(typeutil.StaticCallee(info, result))
		default:
			function := namedFunctionValue(result, info)
			found = function != nil && recovers(function)
		}
	}
	return found
}

// namedFunctionValue returns the function or method that expression
// names as a value, as in handler, pkg.Recover, reporter.Recover or
// Generic[int], or nil for any other expression.
func namedFunctionValue(expression ast.Expr, info *types.Info) *types.Func {
	switch value := expression.(type) {
	case *ast.IndexExpr:
		expression = value.X
	case *ast.IndexListExpr:
		expression = value.X
	}
	if selector, ok := expression.(*ast.SelectorExpr); ok {
		expression = selector.Sel
	}
	identifier, _ := expression.(*ast.Ident)
	function, _ := info.Uses[identifier].(*types.Func)
	return function
}

// deferredRecoverHandler reports whether body defers, outside nested
// function literals, a call that can stop a panic of the function body
// belongs to: a static call of a function that recovers directly, or a
// call of the function a recoverer factory returns.
func deferredRecoverHandler(
	body *ast.BlockStmt,
	info *types.Info,
	recovers func(*types.Func) bool,
	returnsRecoverer func(*types.Func) bool,
) bool {
	found := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if found {
				return false
			}
			switch node := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.DeferStmt:
				if factory, ok := ast.Unparen(node.Call.Fun).(*ast.CallExpr); ok {
					// A dynamic factory call gives nil, which no fact names.
					function := typeutil.StaticCallee(info, factory)
					found = returnsRecoverer(function)
				} else {
					function := typeutil.StaticCallee(info, node.Call)
					found = function != nil && recovers(function)
				}
			}
			return !found
		},
	)
	return found
}
