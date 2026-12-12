package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"
)

type subtestStopsParentRule struct{}

type subtestUsesParentTestRule struct{}

// NewSubtestStopsParentRule constructs the rule for a subtest that calls
// FailNow, Fatal, or Skip on its parent test.
func NewSubtestStopsParentRule() Rule {
	return subtestStopsParentRule{}
}

// NewSubtestUsesParentTestRule constructs the opt-in rule for any other use
// of the parent test's value inside a subtest.
func NewSubtestUsesParentTestRule() Rule {
	return subtestUsesParentTestRule{}
}

func (subtestStopsParentRule) Metadata() Metadata {
	return Metadata{
		ID: "subtest-stops-parent",
		Summary: "detects a subtest that calls FailNow, Fatal, or Skip on its parent test",
		Documentation: "testing.T.Run and testing.B.Run run the function literal in a new goroutine, and FailNow, Fatal, Fatalf, SkipNow, Skip, and Skipf must be called from the goroutine running the test they belong to. When a subtest calls one of them on the enclosing test's value instead of its own parameter, the message is logged on the parent and runtime.Goexit ends the subtest's goroutine. The testing package then fails the subtest with \"test executed panic(nil) or runtime.Goexit: subtest may have called FailNow on a parent test\" and Run ends the parent too, so a Skip on the parent becomes a failure; when the subtest is parallel, the test binary panics instead. The require package of testify calls FailNow on the value it is given, so require functions given the parent, and require.New assertions built outside the subtest, fail the same way.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only _test.go files are checked, and only function literals passed directly as the second argument of testing.T.Run or testing.B.Run; a named function or a function value is not followed.",
			"The parent is a local variable or parameter of type *testing.T, *testing.B, or testing.TB declared outside the literal; a testing value reached through a struct field, such as a suite's s.t, is not reported.",
			"Calls inside a function literal started by a go statement or passed directly to WaitGroup.Go are left to goroutine-test-termination, which reports them for any test value.",
			"Helpers that receive the parent and call FailNow are not followed, except testify's require package functions with the parent as their first argument, and methods of *require.Assertions values declared outside the subtest and not assigned inside it, which always do.",
			"Function literals passed to the parent's Cleanup run on the parent's goroutine at its end and are not walked.",
			"No fix is offered, because the subtest's own parameter may be blank or named differently.",
		},
		Examples: []Example{
			{
				Title: "Stop the subtest, not its parent",
				Incorrect: "t.Run(name, func(st *testing.T) {\n\tif err != nil {\n\t\tt.Fatal(err)\n\t}\n})",
				Correct: "t.Run(name, func(st *testing.T) {\n\tif err != nil {\n\t\tst.Fatal(err)\n\t}\n})",
			},
		},
	}
}

func (subtestUsesParentTestRule) Metadata() Metadata {
	return Metadata{
		ID: "subtest-uses-parent-test",
		Summary: "detects a subtest that reports, logs, or registers work on its parent test",
		Documentation: "Inside a function literal passed to testing.T.Run or testing.B.Run, the subtest's own parameter is the value to report through. Error, Errorf, Fail, Log, Logf, Cleanup, Setenv, and similar calls on the enclosing test's value attribute the failure or output to the parent, run the cleanup only when the parent ends, or change the parent's timers, and passing the parent to an assertion helper does the same. A failure still fails the run, but go test -run Parent/sub reports it against the wrong test and the subtest passes. The rule is opt-in because some suites log or register cleanup on the parent on purpose.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryMaintainability, CategorySuspicious},
		KnownLimitations: []string{
			"Only _test.go files are checked, and only function literals passed directly as the second argument of testing.T.Run or testing.B.Run.",
			"The read-only methods Name, Failed, Skipped, Deadline, and Context are not reported, nor are the calls subtest-stops-parent reports. Helper, TempDir, ArtifactDir, and Output are reported: they mark the parent's frames, tie a directory to the parent's lifetime, or write to the parent's output.",
			"Any call that takes the parent as an argument is reported, including a helper that only reads its name; other uses, such as storing the parent in a variable, are not.",
			"Uses inside a function literal started by a go statement or WaitGroup.Go, or passed to the parent's Cleanup, are not reported.",
			"No fix is offered.",
		},
		Examples: []Example{
			{
				Title: "Report through the subtest",
				Incorrect: "t.Run(name, func(st *testing.T) {\n\tt.Errorf(\"got %v\", got)\n})",
				Correct: "t.Run(name, func(st *testing.T) {\n\tst.Errorf(\"got %v\", got)\n})",
			},
		},
	}
}

func (subtestStopsParentRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	return runSubtestParentRule(ctx, node, "subtest-stops-parent", true)
}

func (subtestUsesParentTestRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	return runSubtestParentRule(ctx, node, "subtest-uses-parent-test", false)
}

// subtestParentUse is one use of a testing value from outside a subtest
// literal: the expression to report, what the use does, and whether it
// stops a test other than the subtest.
type subtestParentUse struct {
	node ast.Node
	what string
	stops bool
}

func runSubtestParentRule(
	ctx *TypesContext,
	node ast.Node,
	key string,
	stops bool,
) ([]Finding, error) {
	file, _ := node.(*ast.File)
	if ctx == nil || ctx.Info() == nil || file == nil {
		return nil, fmt.Errorf("%s requires type information and a file", key)
	}
	if !strings.HasSuffix(ctx.File().Path(), "_test.go") {
		return nil, nil
	}
	findings := make([]Finding, 0)
	for _, use := range subtestParentUses(ctx.Info(), file) {
		if use.stops != stops {
			continue
		}
		range_, err := ctx.Range(use.node)
		if err != nil {
			return nil, err
		}
		message := "subtest " + use.what
		help := "use the subtest's own testing parameter"
		if stops {
			message += "; the subtest fails as having called FailNow on a parent test, and in a parallel subtest the test binary panics"
			help += "; FailNow and Skip must run on the goroutine of the test they stop"
		}
		findings = append(
			findings,
			Finding{MessageKey: key, Message: message, Range: range_, Help: help},
		)
	}
	return findings, nil
}

// subtestParentUses returns each use of an enclosing testing value inside a
// function literal passed to Run, once, in source order.
func subtestParentUses(info *types.Info, file *ast.File) []subtestParentUse {
	var uses []subtestParentUse
	seen := make(map[token.Pos]bool)
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			call, _ := node.(*ast.CallExpr)
			literal := testingRunLiteral(info, call)
			if literal == nil {
				return true
			}
			own := functionTestingParameter(info, literal.Type)
			for _, use := range parentUsesIn(info, literal, own) {
				if !seen[use.node.Pos()] {
					seen[use.node.Pos()] = true
					uses = append(uses, use)
				}
			}
			return true
		},
	)
	return uses
}

// parentUsesIn walks a subtest literal, skipping function literals started
// by a go statement or sync.WaitGroup.Go and those registered with the parent's Cleanup, which
// run on the parent's goroutine, and classifies every call that uses a
// testing value or require assertions declared outside the literal.
func parentUsesIn(info *types.Info, literal *ast.FuncLit, own types.Object) []subtestParentUse {
	var uses []subtestParentUse
	outside := func(expression ast.Expr) *types.Var {
		identifier, _ := ast.Unparen(expression).(*ast.Ident)
		if identifier == nil {
			return nil
		}
		variable, _ := info.Uses[identifier].(*types.Var)
		if variable == nil ||
			variable == own ||
			variable.Parent() == nil ||
			variable.Parent() == variable.Pkg().Scope() ||
			variable.Pos() >= literal.Pos() && variable.Pos() < literal.End() {
			return nil
		}
		return variable
	}
	testing := func(expression ast.Expr) *types.Var {
		variable := outside(expression)
		if variable == nil {
			return nil
		}
		switch testingContextType(variable.Type()) {
		case "T", "B", "TB":
			return variable
		}
		return nil
	}
	started := make(map[*ast.FuncLit]bool)
	ast.Inspect(
		literal.Body,
		func(node ast.Node) bool {
			switch typed := node.(type) {
			case *ast.GoStmt:
				if _, isLiteral := ast.Unparen(typed.Call.Fun).(*ast.FuncLit);
					isLiteral {
					return false
				}
			case *ast.FuncLit:
				// A function literal wg.Go starts runs in its own goroutine,
				// which goroutine-test-termination checks.
				if started[typed] {
					return false
				}
			case *ast.CallExpr:
				if waitGroupGoSyntax(info, typed) {
					for _, argument := range typed.Args {
						if literal, ok := ast.Unparen(
							argument,
						).(*ast.FuncLit);
							ok {
							started[literal] = true
						}
					}
				}
				if selector, _ := ast.Unparen(typed.Fun).(*ast.SelectorExpr);
					selector != nil {
					if parent := testing(selector.X); parent != nil {
						if use, found := parentMethodUse(selector, parent);
							found {
							uses = append(uses, use)
						}
						if selector.Sel.Name == "Cleanup" {
							return false
						}
					} else if assertions := outside(selector.X);
						assertions != nil &&
							requireAssertions(assertions.Type()) &&
							!assignedIn(
								info,
								literal.Body,
								assertions,
							) {
						uses = append(
							uses,
							subtestParentUse{
								node: selector,
								what: fmt.Sprintf(
									"calls %s on %s, require assertions built for another test",
									selector.Sel.Name,
									assertions.Name(),
								),
								stops: true,
							},
						)
					}
				}
				for index, argument := range typed.Args {
					if parent := testing(argument); parent != nil {
						uses = append(
							uses,
							parentArgumentUse(
								info,
								typed,
								index,
								argument,
								parent,
							),
						)
						break
					}
				}
			}
			return true
		},
	)
	return uses
}

var subtestParentStopMethods = map[string]bool{
	"FailNow": true,
	"Fatal": true,
	"Fatalf": true,
	"SkipNow": true,
	"Skip": true,
	"Skipf": true,
}

var subtestParentReadMethods = map[string]bool{
	"Context": true,
	"Deadline": true,
	"Failed": true,
	"Name": true,
	"Skipped": true,
}

func parentMethodUse(selector *ast.SelectorExpr, parent types.Object) (subtestParentUse, bool) {
	name := selector.Sel.Name
	if subtestParentReadMethods[name] {
		return subtestParentUse{}, false
	}
	return subtestParentUse{
		node: selector,
		what: "calls " + name + " on the parent test " + parent.Name(),
		stops: subtestParentStopMethods[name],
	}, true
}

// parentArgumentUse classifies the parent passed as an argument: as the
// first argument of a testify require function, which calls FailNow on it,
// it stops the parent.
func parentArgumentUse(
	info *types.Info,
	call *ast.CallExpr,
	index int,
	argument ast.Expr,
	parent types.Object,
) subtestParentUse {
	function, _ := restrictionCallObject(info, call).(*types.Func)
	if index == 0 &&
		function != nil &&
		function.Pkg() != nil &&
		function.Pkg().Path() == testifyRequirePath &&
		function.Type().(*types.Signature).Recv() == nil {
		return subtestParentUse{
			node: argument,
			what: "passes the parent test " +
				parent.Name() +
				" to require." +
				function.Name(),
			stops: true,
		}
	}
	return subtestParentUse{
		node: argument,
		what: "passes the parent test " + parent.Name() + " to a call",
	}
}

// assignedIn reports whether a body assigns the variable, as a subtest that
// rebuilds outer require assertions for itself does.
func assignedIn(info *types.Info, body *ast.BlockStmt, variable *types.Var) bool {
	assigned := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if statement, ok := node.(*ast.AssignStmt); ok {
				for _, target := range statement.Lhs {
					if identifier, ok := target.(*ast.Ident);
						ok && info.Uses[identifier] == variable {
						assigned = true
					}
				}
			}
			return !assigned
		},
	)
	return assigned
}

const testifyRequirePath = "github.com/stretchr/testify/require"

// requireAssertions reports whether a type is testify's *require.Assertions,
// whose methods call FailNow on the test it was built for.
func requireAssertions(type_ types.Type) bool {
	pointer, _ := types.Unalias(type_).(*types.Pointer)
	if pointer == nil {
		return false
	}
	named, _ := types.Unalias(pointer.Elem()).(*types.Named)
	return named != nil &&
		named.Obj().Pkg() != nil &&
		named.Obj().Pkg().Path() == testifyRequirePath &&
		named.Obj().Name() == "Assertions"
}

// testingRunLiteral returns the function literal passed as the second
// argument of testing.T.Run or testing.B.Run.
func testingRunLiteral(info *types.Info, call *ast.CallExpr) *ast.FuncLit {
	if call == nil || len(call.Args) != 2 {
		return nil
	}
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil || selector.Sel.Name != "Run" {
		return nil
	}
	method, _ := info.Uses[selector.Sel].(*types.Func)
	if method == nil || method.Pkg() == nil || method.Pkg().Path() != "testing" {
		return nil
	}
	literal, _ := ast.Unparen(call.Args[1]).(*ast.FuncLit)
	return literal
}

// waitGroupGoSyntax reports whether a call is a static call of
// (*sync.WaitGroup).Go.
func waitGroupGoSyntax(info *types.Info, call *ast.CallExpr) bool {
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil || selector.Sel.Name != "Go" {
		return false
	}
	method, _ := info.Uses[selector.Sel].(*types.Func)
	if method == nil {
		return false
	}
	receiver := method.Signature().Recv()
	return receiver != nil && namedReceiver(receiver.Type(), "sync", "WaitGroup")
}

// functionTestingParameter returns the object of the first parameter of
// type *testing.T, *testing.B, or testing.TB, or nil when there is none or it
// is blank or unnamed.
func functionTestingParameter(info *types.Info, function *ast.FuncType) types.Object {
	for _, field := range function.Params.List {
		switch testingContextType(info.TypeOf(field.Type)) {
		case "T", "B", "TB":
			if len(field.Names) == 0 {
				return nil
			}
			return info.Defs[field.Names[0]]
		}
	}
	return nil
}
