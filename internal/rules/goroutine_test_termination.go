package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/ssa"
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
		Summary: "detects FailNow, Fatal, and Skip calls in goroutines started by any function",
		Documentation: "FailNow, Fatal, Fatalf, SkipNow, Skip, and Skipf on testing.T, testing.B, and testing.F stop only the goroutine that calls them, so calling them from a goroutine lets the test run on with invalid state. The go vet analyzer behind testing-goroutine-call only looks at goroutines started in functions that declare a *testing.T or *testing.B parameter. This rule reports the rest, as Staticcheck SA2002 does: goroutines started in helpers, methods, and fuzz targets, and calls through a receiver such as s.t.Fatal().",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireSSA,
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only a goroutine whose function is a function literal, a local function value, or a function or method declared in the same package is followed, and only calls directly in that function's body count; calls in nested function literals or further callees are not followed.",
			"A call that testing-goroutine-call already reports is left to it: one whose receiver is a plain variable, in a goroutine started inside a function declaring a *testing.T or *testing.B parameter or outside any function declaration.",
			"Calls through the testing.TB interface are not reported, because the callee is not static.",
			"Each goroutine is reported once per method name, at the go statement.",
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
	if ctx == nil || ctx.Function() == nil || ctx.Syntax() == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("goroutine-test-termination requires a complete SSA context")
	}
	vetScans := testingGoroutineVetScans(ctx.Function())
	findings := make([]Finding, 0)
	for _, block := range ctx.Function().Blocks {
		for _, instruction := range block.Instrs {
			statement, ok := instruction.(*ssa.Go)
			if !ok {
				continue
			}
			names := terminatingCallNames(
				ctx.Info(),
				goroutineFunction(statement),
				vetScans,
			)
			if len(names) == 0 {
				continue
			}
			syntax := goStatementAt(ctx.Syntax(), statement.Pos())
			if syntax == nil {
				return nil, fmt.Errorf("cannot map go statement to source")
			}
			statementRange, err := ctx.Range(syntax)
			if err != nil {
				return nil, err
			}
			for _, name := range names {
				findings = append(
					findings,
					Finding{
						MessageKey: "goroutine-test-termination",
						Message: fmt.Sprintf(
							"the goroutine calls T.%s, which must be called in the same goroutine as the test",
							name,
						),
						Range: statementRange,
						Help: "send the failure back to the test goroutine and call " +
							name +
							" there, or use t.Error, which is safe in any goroutine",
					},
				)
			}
		}
	}
	return findings, nil
}

// goroutineFunction returns the function a go statement starts, when it is a
// static function or a closure.
func goroutineFunction(statement *ssa.Go) *ssa.Function {
	switch value := statement.Call.Value.(type) {
	case *ssa.Function:
		return value
	case *ssa.MakeClosure:
		return value.Fn.(*ssa.Function)
	}
	return nil
}

// terminatingCallNames returns, in first-call order and without repeats, the
// names of the testing methods that stop the calling goroutine and are called
// directly in the function's body, leaving out calls testing-goroutine-call
// already reports.
func terminatingCallNames(info *types.Info, function *ssa.Function, vetScans bool) []string {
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
			if name == "" ||
				seen[name] ||
				vetScans &&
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

// plainVariableReceiver reports whether the call at the position, in the
// function's syntax, has the form x.Method() with x a variable, the only form
// the go vet testinggoroutine analyzer reports.
func plainVariableReceiver(info *types.Info, syntax ast.Node, position token.Pos) bool {
	if syntax == nil {
		return false
	}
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
