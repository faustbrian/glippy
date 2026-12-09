package rules

import (
	"go/ast"
	"go/token"
	"go/types"
	"slices"
	"strings"
)

// testOutcome says what a function body can do to the test that runs it.
type testOutcome struct {
	// fails is set when the body can fail the test: a testing failure
	// method, a panic or process exit, a testing value handed to code the
	// analysis cannot see, or a subtest or in-package helper that can fail.
	fails bool
	// setupFails is set when the body calls a testing method that fails the
	// test only when the environment does, such as TempDir or Setenv.
	setupFails bool
	// skips is set when the body can skip the test.
	skips bool
}

func (o *testOutcome) merge(other testOutcome) {
	o.fails = o.fails || other.fails
	o.setupFails = o.setupFails || other.setupFails
	o.skips = o.skips || other.skips
}

// testingSetupMethods fail the test only when the environment fails, as
// TempDir does when it cannot create the directory.
var testingSetupMethods = map[string]bool{
	"ArtifactDir": true,
	"Chdir": true,
	"Setenv": true,
	"TempDir": true,
}

// testingSkipMethods end the test as skipped.
var testingSkipMethods = map[string]bool{"Skip": true, "SkipNow": true, "Skipf": true}

// testingBodyMethods run the function they receive as part of the test.
var testingBodyMethods = map[string]bool{"Cleanup": true, "Fuzz": true, "Run": true}

// testFailureAnalysis decides whether test bodies can fail. It follows
// function literals, the in-package functions a testing value is passed to,
// and the in-package methods of types that hold a testing value, and treats
// every other place a testing value goes, and every call through a function
// value declared outside the body, as able to fail. In strict mode, used for
// helpers, it also follows every in-package call and treats every call it
// cannot follow as able to fail, so a panicking callee counts.
type testFailureAnalysis struct {
	info *types.Info
	package_ *types.Package
	strict bool
	declarations map[*types.Func]*ast.FuncDecl
	outcomes map[*types.Func]testOutcome
	active map[*types.Func]bool
}

// newTestFailureAnalysis needs the package syntax, which the types tier
// always provides, to find the in-package functions it follows.
func newTestFailureAnalysis(ctx *TypesContext, strict bool) *testFailureAnalysis {
	build := func() any {
		declarations := make(map[*types.Func]*ast.FuncDecl)
		syntax := ctx.PackageSyntax()
		for index := range syntax.Len() {
			for _, declaration := range syntax.At(index).Decls {
				function, _ := declaration.(*ast.FuncDecl)
				if function == nil {
					continue
				}
				if object, ok := ctx.Info().Defs[function.Name].(*types.Func); ok {
					declarations[object] = function
				}
			}
		}
		return declarations
	}
	declarations := ctx.PackageSyntax().memoized(
		"test-failure-declarations",
		build,
	).(map[*types.Func]*ast.FuncDecl)
	return &testFailureAnalysis{
		info: ctx.Info(),
		package_: ctx.Package(),
		strict: strict,
		declarations: declarations,
		outcomes: make(map[*types.Func]testOutcome),
		active: make(map[*types.Func]bool),
	}
}

// body returns what a function body, including the function literals in
// it, can do to its test.
func (a *testFailureAnalysis) body(function *ast.FuncType, body *ast.BlockStmt) testOutcome {
	var outcome testOutcome
	var stack []ast.Node
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if node == nil {
				stack = stack[:len(stack) - 1]
				return true
			}
			stack = append(stack, node)
			switch value := node.(type) {
			case *ast.CallExpr:
				outcome.merge(a.call(value))
			case *ast.Ident, *ast.SelectorExpr:
				if a.testingValue(value.(ast.Expr)) {
					outcome.merge(a.use(stack))
				}
				if a.outsideFunctionValue(stack, body) ||
					a.capturedReach(value.(ast.Expr), function, body) {
					outcome.fails = true
				}
			}
			return true
		},
	)
	return outcome
}

// function returns what an in-package function can do to the test that
// calls it. A function without a body, from another package, or already
// being analyzed further up a recursive chain can fail.
func (a *testFailureAnalysis) function(object types.Object) testOutcome {
	function, _ := object.(*types.Func)
	if function == nil {
		return testOutcome{fails: true}
	}
	function = function.Origin()
	if outcome, found := a.outcomes[function]; found {
		return outcome
	}
	declaration := a.declarations[function]
	if declaration == nil || declaration.Body == nil || a.active[function] {
		return testOutcome{fails: true}
	}
	a.active[function] = true
	outcome := a.body(declaration.Type, declaration.Body)
	delete(a.active, function)
	a.outcomes[function] = outcome
	return outcome
}

// call classifies a call that can end the test by itself. Calls through
// function values are classified by outsideFunctionValue.
func (a *testFailureAnalysis) call(call *ast.CallExpr) testOutcome {
	if a.info.Types[call.Fun].IsType() {
		return testOutcome{}
	}
	if builtin, ok := a.info.Uses[calleeIdentifier(call.Fun)].(*types.Builtin); ok {
		return testOutcome{fails: builtin.Name() == "panic"}
	}
	function, _ := restrictionCallObject(a.info, call).(*types.Func)
	if function == nil {
		return testOutcome{}
	}
	if processExitFunction(function) || logPanicFunction(function) {
		return testOutcome{fails: true}
	}
	name, ok := testingMethod(function)
	switch {
	case !ok && function.Pkg() == a.package_ && a.strict:
		return a.function(function)
	case !ok:
		return testOutcome{fails: a.strict}
	case testingFailureMethods[name]:
		return testOutcome{fails: true}
	case testingSkipMethods[name]:
		return testOutcome{skips: true}
	case testingSetupMethods[name]:
		return testOutcome{setupFails: true}
	case testingBodyMethods[name] && len(call.Args) != 0:
		// A literal is part of the walked body; a named function is
		// followed.
		argument := ast.Unparen(call.Args[len(call.Args) - 1])
		if _, literal := argument.(*ast.FuncLit); literal {
			return testOutcome{}
		}
		return a.function(objectOfExpression(a.info, argument))
	}
	return testOutcome{}
}

// use classifies a testing value at the top of the stack by where it goes.
// A method call on it is classified by call; an argument to an in-package
// function is followed; anything else may fail.
func (a *testFailureAnalysis) use(stack []ast.Node) testOutcome {
	value := stack[len(stack) - 1]
	switch parent := stack[len(stack) - 2].(type) {
	case *ast.SelectorExpr:
		if parent.X != value {
			// The field name of a selector; the selector itself is
			// classified.
			return testOutcome{}
		}
		if call, ok := stack[len(stack) - 3].(*ast.CallExpr); ok && call.Fun == parent {
			return testOutcome{}
		}
		// A method value, such as t.Errorf passed as a reporter.
		name := parent.Sel.Name
		return testOutcome{fails: testingFailureMethods[name] || testingBodyMethods[name]}
	case *ast.CallExpr:
		// Followed only when the parameter is itself a testing type: a
		// helper that takes an interface of its own calls methods the
		// analysis cannot tell from a failure.
		// A generic function's own signature keeps its type parameters, so a
		// parameter constrained by an interface of its own is not mistaken
		// for the testing type it is instantiated with.
		parameters, variadic, ok := a.calleeParameters(parent)
		index := slices.Index(parent.Args, value.(ast.Expr))
		if !ok || index < 0 || len(parameters) == 0 {
			// A conversion, such as testing.TB(t), or a call the analysis
			// cannot type.
			return testOutcome{fails: true}
		}
		if function, _ := restrictionCallObject(a.info, parent).(*types.Func);
			function != nil && index == 0 {
			if _, testing := testingMethod(function);
				testing && a.methodExpression(parent) {
				// The receiver of a method expression such as
				// (*testing.T).Parallel(t); call classifies the method.
				return testOutcome{}
			}
		}
		last := len(parameters) - 1
		index = min(index, last)
		parameter := parameters[index]
		if variadic && index == last {
			parameter = parameter.(*types.Slice).Elem()
		}
		if testingContextType(parameter) == "" {
			return testOutcome{fails: true}
		}
		return a.function(restrictionCallObject(a.info, parent))
	}
	return testOutcome{fails: true}
}

// calleeParameters returns the parameter types a call's arguments bind to,
// with the receiver first for a method expression such as T.M(x), and
// whether the last is variadic. A generic function's own signature keeps its
// type parameters, so a parameter constrained by an interface of its own is
// not mistaken for the testing type it is instantiated with.
func (a *testFailureAnalysis) calleeParameters(call *ast.CallExpr) ([]types.Type, bool, bool) {
	callee := a.info.TypeOf(call.Fun)
	function, _ := restrictionCallObject(a.info, call).(*types.Func)
	if function != nil {
		callee = function.Origin().Type()
	}
	if callee == nil {
		return nil, false, false
	}
	signature, _ := callee.Underlying().(*types.Signature)
	if signature == nil {
		return nil, false, false
	}
	var parameters []types.Type
	if function != nil && a.methodExpression(call) {
		parameters = append(parameters, signature.Recv().Type())
	}
	for variable := range signature.Params().Variables() {
		parameters = append(parameters, variable.Type())
	}
	return parameters, signature.Variadic(), true
}

// methodExpression reports whether a call's function is a method
// expression, such as (*testing.T).FailNow.
func (a *testFailureAnalysis) methodExpression(call *ast.CallExpr) bool {
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	selection := a.info.Selections[selector]
	return selection != nil && selection.Kind() == types.MethodExpr
}

// capturedReach reports whether the expression reads a local variable
// declared outside the function, not one of its own parameters, whose type can reach a testing value, such as an
// assertion object, suite or harness a subtest captures from its parent
// test. The analysis cannot see what such a value does, so it counts as
// able to fail. Testing values are classified by use, and a variable whose
// type holds only basic values, as most table cases do, is exempt.
func (a *testFailureAnalysis) capturedReach(
	expression ast.Expr,
	function *ast.FuncType,
	body *ast.BlockStmt,
) bool {
	identifier, ok := expression.(*ast.Ident)
	if !ok {
		return false
	}
	variable, _ := a.info.Uses[identifier].(*types.Var)
	return variable != nil &&
		!variable.IsField() &&
		variable.Parent() != variable.Pkg().Scope() &&
		(variable.Pos() < function.Pos() || variable.Pos() >= body.End()) &&
		testingContextType(variable.Type()) == "" &&
		mayHoldTestingValue(variable.Type(), make(map[types.Type]bool))
}

// mayHoldTestingValue reports whether a value of the type can lead to a
// testing value: pointers, interfaces, functions, channels and maps may, and
// structs, arrays and slices may when an element or field does.
func mayHoldTestingValue(type_ types.Type, visited map[types.Type]bool) bool {
	if visited[type_] {
		return false
	}
	visited[type_] = true
	switch value := type_.Underlying().(type) {
	case *types.Struct:
		for field := range value.Fields() {
			if mayHoldTestingValue(field.Type(), visited) {
				return true
			}
		}
		return false
	case *types.Array:
		return mayHoldTestingValue(value.Elem(), visited)
	case *types.Slice:
		return mayHoldTestingValue(value.Elem(), visited)
	case *types.Basic:
		return false
	}
	return true
}

// outsideFunctionValue reports whether the expression at the top of the
// stack reads a variable or field of function type declared outside the
// body, whose function the analysis cannot see, such as a closure the parent
// test built. A struct literal's key names a field without reading it.
func (a *testFailureAnalysis) outsideFunctionValue(stack []ast.Node, body *ast.BlockStmt) bool {
	expression := stack[len(stack) - 1].(ast.Expr)
	if pair, ok := stack[len(stack) - 2].(*ast.KeyValueExpr); ok && pair.Key == expression {
		return false
	}
	var variable *types.Var
	if identifier, ok := expression.(*ast.Ident); ok {
		variable, _ = a.info.Uses[identifier].(*types.Var)
	} else if selection := a.info.Selections[expression.(*ast.SelectorExpr)];
		selection != nil && selection.Kind() == types.FieldVal {
		variable = selection.Obj().(*types.Var)
	}
	if variable == nil {
		return false
	}
	_, function := variable.Type().Underlying().(*types.Signature)
	return function && (variable.Pos() < body.Pos() || variable.Pos() >= body.End())
}

// testingValue reports whether the expression is a use of a variable or a
// field whose type is *testing.T, *testing.B, *testing.F or testing.TB.
func (a *testFailureAnalysis) testingValue(expression ast.Expr) bool {
	if identifier, ok := expression.(*ast.Ident); ok {
		variable, _ := a.info.Uses[identifier].(*types.Var)
		return variable != nil && testingContextType(variable.Type()) != ""
	}
	selection := a.info.Selections[expression.(*ast.SelectorExpr)]
	return selection != nil &&
		selection.Kind() == types.FieldVal &&
		testingContextType(selection.Type()) != ""
}

// testingMethod returns the name of a method declared by the testing
// package, as called on a test, benchmark, fuzz target or testing.TB,
// including through embedding.
func testingMethod(function *types.Func) (string, bool) {
	signature, _ := function.Type().(*types.Signature)
	if function.Pkg() == nil ||
		function.Pkg().Path() != "testing" ||
		signature == nil ||
		signature.Recv() == nil {
		return "", false
	}
	return function.Name(), true
}

// logPanicFunction reports log.Panic, log.Panicf and log.Panicln, as
// functions or *log.Logger methods.
func logPanicFunction(function *types.Func) bool {
	return function.Pkg() != nil &&
		function.Pkg().Path() == "log" &&
		strings.HasPrefix(function.Name(), "Panic")
}

func objectOfExpression(info *types.Info, expression ast.Expr) types.Object {
	switch value := expression.(type) {
	case *ast.Ident:
		return info.Uses[value]
	case *ast.SelectorExpr:
		return info.Uses[value.Sel]
	}
	return nil
}

// testFunction reports whether the declaration is a test go test runs: a
// Test function in a _test.go file with one *testing.T parameter.
func testFunction(ctx *TypesContext, declaration *ast.FuncDecl) bool {
	parameters := declaration.Type.Params.List
	return declaration.Recv == nil &&
		declaration.Body != nil &&
		declaration.Type.Results == nil &&
		strings.HasPrefix(declaration.Name.Name, "Test") &&
		testEntryPoint(declaration.Name.Name) &&
		isTestFilePath(ctx.File().Path()) &&
		len(parameters) == 1 &&
		len(parameters[0].Names) <= 1 &&
		testingContextType(ctx.Info().TypeOf(parameters[0].Type)) == "T"
}

// testingMethodCall returns the testing method a statement calls, such as
// Skip for t.Skip("flaky"), and whether it calls one.
func testingMethodCall(info *types.Info, statement ast.Stmt) (string, bool) {
	expression, _ := statement.(*ast.ExprStmt)
	if expression == nil {
		return "", false
	}
	call, _ := ast.Unparen(expression.X).(*ast.CallExpr)
	if call == nil {
		return "", false
	}
	function, _ := restrictionCallObject(info, call).(*types.Func)
	if function == nil {
		return "", false
	}
	return testingMethod(function)
}

// unconditionalSkip returns the skip call that is a body's first statement
// after any t.Parallel calls, or nil.
func unconditionalSkip(info *types.Info, body *ast.BlockStmt) *ast.CallExpr {
	for _, statement := range body.List {
		name, _ := testingMethodCall(info, statement)
		if testingSkipMethods[name] {
			return ast.Unparen(statement.(*ast.ExprStmt).X).(*ast.CallExpr)
		}
		if name != "Parallel" {
			return nil
		}
	}
	return nil
}

// compileOnlyBody reports whether a body only declares or assigns to the
// blank identifier without running anything, apart from t.Parallel, so it
// checks nothing at run time that the compiler did not already check.
func compileOnlyBody(info *types.Info, body *ast.BlockStmt) bool {
	if len(body.List) == 0 {
		return false
	}
	for _, statement := range body.List {
		switch value := statement.(type) {
		case *ast.DeclStmt:
			declaration, _ := value.Decl.(*ast.GenDecl)
			if declaration == nil ||
				declaration.Tok != token.VAR && declaration.Tok != token.CONST {
				return false
			}
			// A named zero value, such as var handler *Handler for a
			// method value, only feeds the blank assignments.
			for _, spec := range declaration.Specs {
				value := spec.(*ast.ValueSpec)
				for _, name := range value.Names {
					if name.Name != "_" && len(value.Values) != 0 {
						return false
					}
				}
			}
		case *ast.AssignStmt:
			if value.Tok != token.ASSIGN {
				return false
			}
			for _, target := range value.Lhs {
				if identifier, _ := target.(*ast.Ident);
					identifier == nil || identifier.Name != "_" {
					return false
				}
			}
		case *ast.ExprStmt:
			if name, _ := testingMethodCall(info, value); name != "Parallel" {
				return false
			}
			continue
		default:
			return false
		}
		if runsAnything(info, statement) {
			return false
		}
	}
	return true
}

// runsAnything reports whether the node does work that can fail at run
// time: a call other than a conversion, a type assertion, a channel
// receive, an index, slice or dereference of a value, a division, or a
// selector through a pointer, such as a value method of a nil pointer.
// Function literals do not run.
func runsAnything(info *types.Info, node ast.Node) bool {
	found := false
	ast.Inspect(
		node,
		func(child ast.Node) bool {
			switch value := child.(type) {
			case *ast.FuncLit:
				return false
			case *ast.CallExpr:
				found = !info.Types[value.Fun].IsType()
			case *ast.TypeAssertExpr, *ast.SliceExpr:
				found = true
			case *ast.IndexExpr:
				// Instantiating a generic function, as f[int], runs nothing.
				found = !info.Types[value].IsType() &&
					!isSignature(info.TypeOf(value.X))
			case *ast.StarExpr:
				found = !info.Types[value].IsType()
			case *ast.UnaryExpr:
				found = value.Op == token.ARROW
			case *ast.BinaryExpr:
				found = value.Op == token.QUO || value.Op == token.REM
			case *ast.SelectorExpr:
				found = indirectSelection(info.Selections[value])
			}
			return !found
		},
	)
	return found
}

// indirectSelection reports whether a selection dereferences a pointer, so
// it panics when the pointer is nil. Selection.Indirect also reports true
// for a method with a pointer receiver, which dereferences nothing
// (go.dev/issue/8353), so that case is excluded.
func indirectSelection(selection *types.Selection) bool {
	if selection == nil || !selection.Indirect() {
		return false
	}
	if selection.Kind() == types.FieldVal {
		return true
	}
	receiver := selection.Obj().Type().(*types.Signature).Recv().Type()
	_, pointer := receiver.Underlying().(*types.Pointer)
	return !pointer
}
