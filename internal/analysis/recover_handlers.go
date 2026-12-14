package analysis

import (
	"go/ast"
	"go/token"
	"go/types"
	"slices"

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

// certainRecovererFactory reports whether every return of function
// gives such a function, as returnsRecoverer decides with certain.
func (f *nativeEffectFacts) certainRecovererFactory(function *types.Func) bool {
	if f == nil {
		return false
	}
	_, found := f.certainRecovererFactories[stableFunctionIdentity(function)]
	return found
}

// recoverDefinition is a function declaration of a well-typed package.
type recoverDefinition struct {
	declaration *ast.FuncDecl
	info *types.Info
	identity string
}

// addRecoverHandlers records the functions of well-typed packages that
// call the built-in recover directly, and then the functions that may or
// certainly return such a function. Any definition counts, build-variant
// ones included, since the facts only withhold return states and
// cleanup-managed results.
func (f *nativeEffectFacts) addRecoverHandlers(packages_ []*packages.Package) {
	var definitions []recoverDefinition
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
					recoverDefinition{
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
	f.addRecovererFactories(definitions, f.recovererFactories, false)
	f.addRecovererFactories(definitions, f.certainRecovererFactories, true)
}

// addRecovererFactories adds to factories the definitions that return a
// recoverer, as returnsRecoverer decides with certain. A factory may
// return another factory's result, declared later or in a cycle, so the
// set grows until a pass adds nothing: the least fixed point, in which a
// cycle that gives no recoverer by itself has no fact.
func (f *nativeEffectFacts) addRecovererFactories(
	definitions []recoverDefinition,
	factories map[string]struct{},
	certain bool,
) {
	known := func(function *types.Func) bool {
		_, found := factories[stableFunctionIdentity(function)]
		return found
	}
	for changed := true; changed; {
		changed = false
		for _, current := range definitions {
			_, found := factories[current.identity]
			if !found &&
				returnsRecoverer(
					current.declaration,
					current.info,
					f.recoverer,
					known,
					certain,
				) {
				factories[current.identity] = struct{}{}
				changed = true
			}
		}
	}
}

// returnsRecoverer reports whether the returns of declaration itself
// give a function that recoverValues finds recovering with certain:
// some return, or with certain every return and at least one. Only a
// declaration with one result of function type counts, since only such
// a result can be deferred as factory()().
func returnsRecoverer(
	declaration *ast.FuncDecl,
	info *types.Info,
	recovers func(*types.Func) bool,
	factories func(*types.Func) bool,
	certain bool,
) bool {
	results := info.Defs[declaration.Name].Type().(*types.Signature).Results()
	if results.Len() != 1 {
		return false
	}
	if _, function := results.At(0).Type().Underlying().(*types.Signature); !function {
		return false
	}
	values := &recoverValues{
		info: info,
		body: declaration.Body,
		recovers: recovers,
		factories: factories,
		certain: certain,
	}
	returns := explicitFunctionReturns(declaration.Body)
	for _, statement := range returns {
		// A recovering return settles a may question, and any other
		// return settles a certain one.
		recovering := len(statement.Results) == 1 && values.recovering(statement.Results[0])
		if recovering != certain {
			return recovering
		}
	}
	return certain && len(returns) > 0
}

// recoverValues decides which expressions of one function body give a
// function that calls the built-in recover directly (DEVELOP-7526).
type recoverValues struct {
	info *types.Info
	// body is the whole function body, which declares the locals.
	body *ast.BlockStmt
	recovers func(*types.Func) bool
	factories func(*types.Func) bool
	// certain counts only a local bound once. Otherwise a variable that
	// is rebound, bound without a value, address-taken or declared
	// outside body counts when it may hold a recoverer: always once
	// address-taken, and otherwise when one of its bindings gives one.
	certain bool
	visiting map[*types.Var]bool
}

// recovering reports whether expression gives a function literal that
// calls recover directly, a name of a function or method that recovers
// directly, the result of a static call of a recoverer factory, or a
// variable that holds such a value.
func (v *recoverValues) recovering(expression ast.Expr) bool {
	expression = ast.Unparen(expression)
	switch value := expression.(type) {
	case *ast.FuncLit:
		return callsRecoverDirectly(value.Body, v.info)
	case *ast.CallExpr:
		// A dynamic factory call gives nil, which no fact names.
		return v.factories(typeutil.StaticCallee(v.info, value))
	}
	if variable := v.local(expression); variable != nil {
		return v.localRecovering(variable)
	}
	function := namedFunctionValue(expression, v.info)
	return function != nil && v.recovers(function)
}

// local returns the variable expression names, or nil.
func (v *recoverValues) local(expression ast.Expr) *types.Var {
	identifier, _ := expression.(*ast.Ident)
	variable, _ := v.info.Uses[identifier].(*types.Var)
	return variable
}

// localRecovering reports whether variable holds a recoverer, as the
// certain field describes. A cycle of locals bound to each other holds
// none.
func (v *recoverValues) localRecovering(variable *types.Var) bool {
	if v.visiting[variable] {
		return false
	}
	if v.visiting == nil {
		v.visiting = make(map[*types.Var]bool)
	}
	v.visiting[variable] = true
	defer delete(v.visiting, variable)
	// A nil value recovers nothing.
	values, addressed := v.bindings(variable)
	if len(values) == 1 && !addressed {
		return v.recovering(values[0])
	}
	if v.certain {
		return false
	}
	return addressed || slices.ContainsFunc(values, v.recovering)
}

// bindings returns the value of each declaration and assignment of
// variable in body, nested literals included, with nil for a binding
// without its own value, as a zero-value declaration, a range clause or
// one result of a multi-value call gives, and whether code takes its address, directly
// or through a pointer-receiver method. A parameter, result or package
// variable declared outside body also holds a value body cannot see.
func (v *recoverValues) bindings(variable *types.Var) ([]ast.Expr, bool) {
	var values []ast.Expr
	if variable.Pos() < v.body.Pos() || variable.Pos() >= v.body.End() {
		values = append(values, nil)
	}
	addressed := false
	bind := func(names []ast.Expr, assigned []ast.Expr) {
		for index, name := range names {
			if v.info.ObjectOf(identifierOf(name)) != variable {
				continue
			}
			if len(assigned) != len(names) {
				values = append(values, nil)
				continue
			}
			values = append(values, assigned[index])
		}
	}
	ast.Inspect(
		v.body,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.AssignStmt:
				bind(node.Lhs, node.Rhs)
			case *ast.RangeStmt:
				for _, side := range []ast.Expr{node.Key, node.Value} {
					if v.info.ObjectOf(identifierOf(side)) == variable {
						values = append(values, nil)
					}
				}
			case *ast.ValueSpec:
				names := make([]ast.Expr, len(node.Names))
				for index, name := range node.Names {
					names[index] = name
				}
				bind(names, node.Values)
			case *ast.UnaryExpr:
				addressed = addressed ||
					node.Op == token.AND &&
						v.local(ast.Unparen(node.X)) == variable
			case *ast.SelectorExpr:
				addressed = addressed ||
					v.local(ast.Unparen(node.X)) == variable &&
						methodTakesOperandAddress(node, v.info)
			}
			return true
		},
	)
	return values, addressed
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
// belongs to: a static call of a function that recovers directly, a call
// of the function a recoverer factory returns, or a call of a local that
// holds a recoverer, as recoverValues decides with certain.
func deferredRecoverHandler(
	body *ast.BlockStmt,
	info *types.Info,
	recovers func(*types.Func) bool,
	returnsRecoverer func(*types.Func) bool,
	certain bool,
) bool {
	values := &recoverValues{
		info: info,
		body: body,
		recovers: recovers,
		factories: returnsRecoverer,
		certain: certain,
	}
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
				callee := ast.Unparen(node.Call.Fun)
				if variable := values.local(callee); variable != nil {
					found = values.localRecovering(variable)
				} else if factory, ok := callee.(*ast.CallExpr); ok {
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
