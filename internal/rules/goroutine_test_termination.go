package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"

	"github.com/faustbrian/glippy/internal/source"
	"golang.org/x/tools/go/ssa"
	"golang.org/x/tools/go/types/typeutil"
)

type goroutineTestTerminationRule struct{}

// NewGoroutineTestTerminationRule constructs the rule for testing methods that
// stop a test but are called from a goroutine the test started.
func NewGoroutineTestTerminationRule() Rule {
	return goroutineTestTerminationRule{}
}

func (goroutineTestTerminationRule) Metadata() Metadata {
	return Metadata{
		ID: "goroutine-test-termination",
		Summary: "detects FailNow, Fatal, Skip and testify require calls in goroutines started by any function",
		Documentation: "FailNow, Fatal, Fatalf, SkipNow, Skip, and Skipf on testing.T, testing.B, and testing.F stop only the goroutine that calls them, so calling them from a goroutine lets the test run on with invalid state. The go vet analyzer behind testing-goroutine-call only looks at goroutines started in functions that declare a *testing.T or *testing.B parameter. This rule reports the rest, as Staticcheck SA2002 does: goroutines started in helpers, methods, and fuzz targets, and calls through a receiver such as s.t.Fatal(). It also reports calls to testify's require package and require.Assertions methods in any goroutine, since they call FailNow when the assertion fails, as golangci-lint's testifylint go-require check does, together with assert's FailNow and FailNowf, a go statement that starts such a call directly, and goroutines started with sync.WaitGroup.Go.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireSSA,
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only a goroutine whose function is a function literal, a local function value, a function or method declared in the same package, or a bound method value is followed, and only calls directly in that function's body count; calls in nested function literals, further callees, and functions of other packages are not followed.",
			"A call testing-goroutine-call reports is left to it, so the two rules report each mistake once: a call x.Method() with x a variable, in a package that imports testing, in a goroutine started inside a function declaring a *testing.T or *testing.B parameter or outside any function declaration, whose function the go vet analyzer resolves from syntax. With testing-goroutine-call turned off, those calls are not reported.",
			"A go statement inside a function that a test starts with go, such as go s.run() where run starts its own goroutine, a WaitGroup.Go call inside a declared function a test starts with go, such as go helper(), and one inside a function literal passed to a function of another package that a go statement starts, such as go otherpkg.Run(func() { wg.Go(...) }), can be reported by both rules, because the go vet analyzer also reads nested goroutines and function literals of the function it follows. A WaitGroup.Go call nested in a function literal the analyzer follows is left to it, unless a testing Run lies in between, where the analyzer stops.",
			"Calls through the testing.TB interface are not reported, because the callee is not static.",
			"Any exported function of github.com/stretchr/testify/require other than New, any method of require.Assertions, including those a testify suite's Require() returns, and assert's FailNow and FailNowf, as functions or as methods of assert.Assertions, including a suite's promoted s.FailNow(), count as calling FailNow; other assertion packages are not recognized.",
			"Goroutines started with (*sync.WaitGroup).Go are followed like go statements; testifylint's check of HTTP handler functions is not ported.",
			"Each goroutine is reported once per method name, at the go statement or WaitGroup.Go call.",
		},
		Examples: []Example{
			{
				Title: "Report failures back to the test goroutine",
				Incorrect: "func (s *suite) run() {\n\tgo func() {\n\t\tif err := work(); err != nil {\n\t\t\ts.t.Fatal(err)\n\t\t}\n\t}()\n}",
				Correct: "func (s *suite) run() {\n\terrs := make(chan error, 1)\n\tgo func() { errs <- work() }()\n\tif err := <-errs; err != nil {\n\t\ts.t.Fatal(err)\n\t}\n}",
			},
		},
	}
}

func (goroutineTestTerminationRule) RunSSA(ctx *SSAContext) ([]Finding, error) {
	if ctx == nil ||
		ctx.Function() == nil ||
		ctx.Syntax() == nil ||
		ctx.Info() == nil ||
		ctx.Package() == nil ||
		ctx.SSAPackage() == nil {
		return nil, fmt.Errorf("goroutine-test-termination requires a complete SSA context")
	}
	vetScans := importsTesting(ctx.Package()) && testingGoroutineVetScans(ctx.Function())
	findings := make([]Finding, 0)
	for _, block := range ctx.Function().Blocks {
		for _, instruction := range block.Instrs {
			var syntax ast.Node
			var function *ssa.Function
			var names []string
			switch value := instruction.(type) {
			case *ssa.Go:
				statement := goStatementAt(ctx.Syntax(), value.Pos())
				if statement == nil {
					return nil, fmt.Errorf("cannot map go statement to source")
				}
				syntax = statement
				function = goroutineFunction(value.Call.Value, ctx.SSAPackage())
				// go require.NoError(t, err) starts the assertion itself.
				if name := testifyStopName(&value.Call); name != "" {
					names = append(names, name)
				}
				names = append(
					names,
					terminatingCallNames(
						ctx.Info(),
						function,
						vetScans &&
							testingGoroutineVetFollows(
								ctx.Info(),
								statement,
								function,
							),
					)...,
				)
			case *ssa.Call:
				argument := waitGroupGoArgument(value.Common())
				if argument == nil {
					continue
				}
				call := callExpressionAt(ctx.Syntax(), value.Pos())
				if call == nil {
					return nil, fmt.Errorf(
						"cannot map WaitGroup.Go call to source",
					)
				}
				syntax = call
				function = goroutineFunction(argument, ctx.SSAPackage())
				// testing-goroutine-call reads the function literals nested
				// in a goroutine it follows, so it reports this one too.
				vetFollows := false
				if outer, started := enclosingGoStatement(
					ctx.Info(),
					ctx.Function(),
				);
					outer != nil {
					vetFollows = vetScans &&
						testingGoroutineVetFollows(
							ctx.Info(),
							outer,
							started,
						)
				}
				names = terminatingCallNames(ctx.Info(), function, vetFollows)
			default:
				continue
			}
			if len(names) == 0 {
				continue
			}
			statementRange, err := ctx.Range(syntax)
			if err != nil {
				return nil, err
			}
			for _, name := range names {
				findings = append(
					findings,
					goroutineTerminationFinding(name, statementRange),
				)
			}
		}
	}
	return findings, nil
}

// goroutineTerminationFinding describes one call that stops the goroutine
// it runs in.
func goroutineTerminationFinding(name string, range_ source.Range) Finding {
	switch {
	case strings.HasPrefix(name, "require."):
		return Finding{
			MessageKey: "goroutine-test-testify",
			Message: fmt.Sprintf(
				"the goroutine calls %s, which calls T.FailNow when the assertion fails and must be called in the same goroutine as the test",
				name,
			),
			Range: range_,
			Help: "send the result back to the test goroutine and assert there; an assert call in the goroutine must be followed by a return when it fails",
		}
	case strings.HasPrefix(name, "assert."):
		return Finding{
			MessageKey: "goroutine-test-testify",
			Message: fmt.Sprintf(
				"the goroutine calls %s, which calls T.FailNow and must be called in the same goroutine as the test",
				name,
			),
			Range: range_,
			Help: "send the failure back to the test goroutine and fail there, or use Fail, which is safe in any goroutine, and return",
		}
	}
	return Finding{
		MessageKey: "goroutine-test-termination",
		Message: fmt.Sprintf(
			"the goroutine calls T.%s, which must be called in the same goroutine as the test",
			name,
		),
		Range: range_,
		Help: "send the failure back to the test goroutine and call " +
			name +
			" there, or use t.Error, which is safe in any goroutine",
	}
}

// enclosingGoStatement returns the go statement whose goroutine the go vet
// testinggoroutine analyzer follows into the function, through the plain
// function literals around it, and the function that statement starts. It
// returns nil when the walk reaches a function passed to a testing Run,
// where the analyzer stops, or a declared function.
func enclosingGoStatement(info *types.Info, function *ssa.Function) (*ast.GoStmt, *ssa.Function) {
	for ; function.Parent() != nil; function = function.Parent() {
		parent := function.Parent().Syntax()
		if testingRunArgument(info, parent, function.Syntax()) {
			return nil, nil
		}
		var found *ast.GoStmt
		ast.Inspect(
			parent,
			func(node ast.Node) bool {
				if statement, ok := node.(*ast.GoStmt);
					ok &&
						testingGoroutineVetFollows(
							info,
							statement,
							function,
						) {
					found = statement
				}
				return found == nil
			},
		)
		if found != nil {
			return found, function
		}
	}
	return nil, nil
}

// testingRunArgument reports whether a function's syntax is passed to a
// testing Run inside the parent, directly or through an identifier first
// assigned to it, as the go vet analyzer finds subtests.
func testingRunArgument(info *types.Info, parent, syntax ast.Node) bool {
	found := false
	ast.Inspect(
		parent,
		func(node ast.Node) bool {
			call, _ := node.(*ast.CallExpr)
			if call == nil || len(call.Args) != 2 {
				return !found
			}
			method, _ := typeutil.Callee(info, call).(*types.Func)
			if method == nil ||
				method.Name() != "Run" ||
				method.Pkg() == nil ||
				method.Pkg().Path() != "testing" {
				return !found
			}
			argument := ast.Unparen(call.Args[1])
			if identifier, ok := argument.(*ast.Ident); ok {
				found = found || initialFunctionLiteral(identifier) == syntax
			}
			found = found || argument == syntax
			return !found
		},
	)
	return found
}

// waitGroupGoArgument returns the function a (*sync.WaitGroup).Go call
// starts, or nil when the call is something else.
func waitGroupGoArgument(call *ssa.CallCommon) ssa.Value {
	callee := call.StaticCallee()
	if call.IsInvoke() || callee == nil || callee.Name() != "Go" || len(call.Args) != 2 {
		return nil
	}
	receiver := callee.Signature.Recv()
	if receiver == nil || !namedReceiver(receiver.Type(), "sync", "WaitGroup") {
		return nil
	}
	return call.Args[1]
}

// callExpressionAt returns the call whose opening parenthesis is at the
// position.
func callExpressionAt(syntax ast.Node, position token.Pos) *ast.CallExpr {
	var found *ast.CallExpr
	ast.Inspect(
		syntax,
		func(node ast.Node) bool {
			if call, ok := node.(*ast.CallExpr); ok && call.Lparen == position {
				found = call
			}
			return found == nil
		},
	)
	return found
}

// goroutineFunction returns the function a go statement starts, when it is a
// static function or a closure of the current package or a synthetic wrapper
// such as a bound method value. Functions of other packages are left out,
// because whether SSA built their bodies depends on which packages share the
// run.
func goroutineFunction(started ssa.Value, current *ssa.Package) *ssa.Function {
	var function *ssa.Function
	switch value := started.(type) {
	case *ssa.Function:
		function = value
	case *ssa.MakeClosure:
		function = value.Fn.(*ssa.Function)
	}
	if function == nil || function.Package() != nil && function.Package() != current {
		return nil
	}
	return function
}

// terminatingCallNames returns, in first-call order and without repeats, the
// names of the testing methods that stop the calling goroutine and are called
// directly in the function's body, leaving out calls testing-goroutine-call
// already reports.
func terminatingCallNames(info *types.Info, function *ssa.Function, vetFollows bool) []string {
	if function == nil {
		return nil
	}
	names := make([]string, 0)
	seen := make(map[string]bool)
	for _, block := range function.Blocks {
		for _, instruction := range block.Instrs {
			call, ok := instruction.(*ssa.Call)
			if !ok {
				continue
			}
			name := terminatingMethodName(call.Common())
			require := false
			if name == "" {
				name = testifyStopName(call.Common())
				require = name != ""
			}
			// testing-goroutine-call does not know testify's require.
			if name == "" ||
				seen[name] ||
				!require &&
					vetFollows &&
					plainVariableReceiver(info, function.Syntax(), call.Pos()) {
				continue
			}
			seen[name] = true
			names = append(names, name)
		}
	}
	return names
}

// terminatingMethodName returns the method name when the call statically
// calls FailNow, Fatal, Fatalf, SkipNow, Skip, or Skipf on testing.common, the
// type testing.T, testing.B, and testing.F embed.
func terminatingMethodName(call *ssa.CallCommon) string {
	callee := call.StaticCallee()
	if call.IsInvoke() || callee == nil || callee.Signature.Recv() == nil {
		return ""
	}
	pointer, ok := callee.Signature.Recv().Type().(*types.Pointer)
	if !ok {
		return ""
	}
	named, ok := pointer.Elem().(*types.Named)
	if !ok ||
		named.Obj().Pkg() == nil ||
		named.Obj().Pkg().Path() != "testing" ||
		named.Obj().Name() != "common" {
		return ""
	}
	switch callee.Name() {
	case "FailNow", "Fatal", "Fatalf", "SkipNow", "Skip", "Skipf":
		return callee.Name()
	}
	return ""
}

// testifyStopName returns "require.Name" when the call statically calls a
// function of testify's require package other than New or a method of its
// Assertions, which call FailNow when the assertion fails, and
// "assert.FailNow" or "assert.FailNowf" for those functions and methods of
// testify's assert package, including through testify's suite.
func testifyStopName(call *ssa.CallCommon) string {
	callee := call.StaticCallee()
	if call.IsInvoke() || callee == nil {
		return ""
	}
	if origin := callee.Origin(); origin != nil {
		callee = origin
	}
	object := callee.Object()
	if object == nil || object.Pkg() == nil || !object.Exported() {
		return ""
	}
	switch object.Pkg().Path() {
	case testifyRequirePath:
		if object.Name() != "New" {
			return "require." + object.Name()
		}
	case testifyAssertPath:
		if object.Name() == "FailNow" || object.Name() == "FailNowf" {
			return "assert." + object.Name()
		}
	}
	return ""
}

// testingGoroutineVetScans reports whether the go vet testinggoroutine
// analyzer behind testing-goroutine-call looks at go statements in the
// function: those outside any function declaration, and those in a function
// declaration with a parameter written as *testing.T or *testing.B.
func testingGoroutineVetScans(function *ssa.Function) bool {
	for function.Parent() != nil {
		function = function.Parent()
	}
	declaration, ok := function.Syntax().(*ast.FuncDecl)
	if !ok {
		return true
	}
	for _, parameter := range declaration.Type.Params.List {
		star, ok := parameter.Type.(*ast.StarExpr)
		if !ok {
			continue
		}
		selector, ok := star.X.(*ast.SelectorExpr)
		if !ok {
			continue
		}
		qualifier, ok := selector.X.(*ast.Ident)
		if ok &&
			qualifier.Name == "testing" &&
			(selector.Sel.Name == "T" || selector.Sel.Name == "B") {
			return true
		}
	}
	return false
}

// importsTesting reports whether the package imports testing directly; the
// go vet testinggoroutine analyzer does nothing in other packages.
func importsTesting(current *types.Package) bool {
	for _, imported := range current.Imports() {
		if imported.Path() == "testing" {
			return true
		}
	}
	return false
}

// testingGoroutineVetFollows reports whether the go vet testinggoroutine
// analyzer reads the body of the function the go statement starts: a
// function literal written in the statement, an identifier first assigned a
// function literal as found through its syntax object, or a static call of a
// function declared in the package.
func testingGoroutineVetFollows(
	info *types.Info,
	statement *ast.GoStmt,
	function *ssa.Function,
) bool {
	if function == nil || function.Syntax() == nil {
		return false
	}
	callee := ast.Unparen(statement.Call.Fun)
	if callee == function.Syntax() {
		return true
	}
	if identifier, ok := callee.(*ast.Ident);
		ok && initialFunctionLiteral(identifier) == function.Syntax() {
		return true
	}
	declaration, ok := function.Syntax().(*ast.FuncDecl)
	return ok && typeutil.StaticCallee(info, statement.Call) == info.Defs[declaration.Name]
}

// initialFunctionLiteral returns the function literal an identifier is first
// assigned, as the go vet testinggoroutine analyzer finds it through the
// identifier's syntax object.
func initialFunctionLiteral(identifier *ast.Ident) ast.Node {
	if identifier.Obj == nil {
		return nil
	}
	var value ast.Expr
	switch declaration := identifier.Obj.Decl.(type) {
	case *ast.AssignStmt:
		for index, target := range declaration.Lhs {
			name, ok := target.(*ast.Ident)
			if ok && name.Name == identifier.Name && index < len(declaration.Rhs) {
				value = declaration.Rhs[index]
			}
		}
	case *ast.ValueSpec:
		for index, name := range declaration.Names {
			if name.Name == identifier.Name && index < len(declaration.Values) {
				value = declaration.Values[index]
			}
		}
	}
	literal, ok := value.(*ast.FuncLit)
	if !ok {
		return nil
	}
	return literal
}

// plainVariableReceiver reports whether the call at the position, in the
// function's syntax, has the form x.Method() with x a variable, the only form
// the go vet testinggoroutine analyzer reports.
func plainVariableReceiver(info *types.Info, syntax ast.Node, position token.Pos) bool {
	plain := false
	ast.Inspect(
		syntax,
		func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok || call.Lparen != position {
				return true
			}
			if selector, isSelector := ast.Unparen(call.Fun).(*ast.SelectorExpr);
				isSelector {
				if identifier, isIdentifier := ast.Unparen(selector.X).(*ast.Ident);
					isIdentifier {
					_, plain = info.Uses[identifier].(*types.Var)
				}
			}
			return false
		},
	)
	return plain
}

func goStatementAt(syntax ast.Node, position token.Pos) *ast.GoStmt {
	var found *ast.GoStmt
	ast.Inspect(
		syntax,
		func(node ast.Node) bool {
			if statement, ok := node.(*ast.GoStmt); ok && statement.Go == position {
				found = statement
			}
			return found == nil
		},
	)
	return found
}
