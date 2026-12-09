package rules

import (
	"go/ast"
	"go/token"
	"go/types"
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
// function literals and the in-package functions a testing value is passed
// to, and treats every other place a testing value goes as able to fail.
type testFailureAnalysis struct {
	info *types.Info
	declarations map[*types.Func]*ast.FuncDecl
	outcomes map[*types.Func]testOutcome
	active map[*types.Func]bool
}

// newTestFailureAnalysis needs the package syntax, which the types tier
// always provides, to find the in-package functions it follows.
func newTestFailureAnalysis(ctx *TypesContext) *testFailureAnalysis {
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
		declarations: declarations,
		outcomes: make(map[*types.Func]testOutcome),
		active: make(map[*types.Func]bool),
	}
}

// body returns what a function body, including the function literals in
// it, can do to its test.
func (a *testFailureAnalysis) body(body *ast.BlockStmt) testOutcome {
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
	outcome := a.body(declaration.Body)
	delete(a.active, function)
	a.outcomes[function] = outcome
	return outcome
}

// call classifies a call that can end the test by itself.
func (a *testFailureAnalysis) call(call *ast.CallExpr) testOutcome {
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
	case !ok:
		return testOutcome{}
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
		return a.function(restrictionCallObject(a.info, parent))
	}
	return testOutcome{fails: true}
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
// blank identifier without calling anything, apart from t.Parallel, so it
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
		if callsAnything(info, statement) {
			return false
		}
	}
	return true
}

// callsAnything reports whether the node calls a function, not counting
// conversions or calls inside function literals, which do not run.
func callsAnything(info *types.Info, node ast.Node) bool {
	found := false
	ast.Inspect(
		node,
		func(child ast.Node) bool {
			if _, literal := child.(*ast.FuncLit); literal {
				return false
			}
			call, _ := child.(*ast.CallExpr)
			if call != nil && !info.Types[call.Fun].IsType() {
				found = true
			}
			return !found
		},
	)
	return found
}
