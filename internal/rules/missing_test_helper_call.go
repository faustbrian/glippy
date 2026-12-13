package rules

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/types"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/tools/go/types/typeutil"
)

const (
	missingTestHelperCallID = "missing-test-helper-call"
	addHelperCallFix = "add-helper-call"
)

// testHelperPrefixes are the name prefixes the expert guidance survey uses
// for the narrow form of thelper: functions whose names say they assert.
var testHelperPrefixes = []string{"assert", "require", "must", "check", "expect", "verify"}

// testingFailureMethods report a failure, so a helper that calls one points
// the failure at itself unless it calls Helper.
var testingFailureMethods = map[string]bool{
	"Error": true,
	"Errorf": true,
	"Fail": true,
	"FailNow": true,
	"Fatal": true,
	"Fatalf": true,
}

type missingTestHelperCallRule struct{}

// NewMissingTestHelperCallRule constructs the restriction rule for test
// helpers that report failures without calling Helper.
func NewMissingTestHelperCallRule() Rule {
	return missingTestHelperCallRule{}
}

func (missingTestHelperCallRule) Metadata() Metadata {
	prefixedOnly := BooleanOption(false)
	return Metadata{
		ID: missingTestHelperCallID,
		Summary: "detects test helpers that report test failures without calling t.Helper",
		Documentation: "A test failure is reported at the line that called Error, Fatal or Fail. Inside a helper that line is the same for every caller, so the failure message points at the helper instead of the test case that failed. Calling t.Helper() marks the function as a helper, and the testing package then reports the caller's line. go-skills' testing reference asks helpers to call it, as the thelper linter does. This restriction rule, adapted from thelper, reports a function or method that takes a *testing.T, *testing.B, *testing.F or testing.TB parameter, is not a test entry point that go test runs or a named subtest body, reports a failure through the parameter, and never calls Helper on it. With prefixed-names-only it uses the narrow form the expert guidance survey measured: only names that start with assert, require, must, check, expect or verify, followed by an upper-case letter or nothing.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl},
		Categories: []Category{CategoryMaintainability},
		Fixes: []FixMetadata{
			{
				Name: addHelperCallFix,
				Description: "call Helper on the testing parameter at the start of the function",
				Safety: FixSuggestion,
			},
		},
		Options: []OptionMetadata{
			{
				Name: "prefixed-names-only",
				Summary: "check only functions whose names start with assert, require, must, check, expect or verify",
				Kind: OptionBoolean,
				Default: &prefixedOnly,
			},
		},
		KnownLimitations: []string{
			"By default every function with a testing parameter is checked, as in thelper, including delegated test bodies such as a runCase function a table test calls, where Helper hides the line that failed inside them; prefixed-names-only leaves those alone.",
			"Top-level Test, Benchmark and Fuzz functions, and Example functions without parameters, in _test.go files are never helpers, as go test runs them; a method or a function in another file with such a name, or a name such as Testing where a lower-case letter follows, is checked, unlike thelper, which skips every Test name. A function passed by name to t.Run, b.Run, f.Fuzz or synctest.Test and never called directly is a subtest body and is not checked, as in thelper; a body passed through a variable or a struct field, such as a table field, is still reported. Function literals are not checked.",
			"Unlike thelper, a helper is reported only when it reports a failure through its testing parameter, and a Helper call anywhere in the body counts; thelper's checks that Helper comes first and of the parameter's name and position are ported as test-helper-shape.",
			"A failure counts when Error, Errorf, Fail, FailNow, Fatal or Fatalf is called on the parameter anywhere in the body, including nested function literals that use it; a failure reported through another helper the function calls is not seen.",
			"Helpers in non-test files, such as a testutil package, are checked too.",
			"The fix is a suggestion: it changes which line failure messages name, which is the point, but not what the test does.",
		},
		Examples: []Example{
			{
				Title: "Mark the helper",
				Incorrect: "func assertEqual(t *testing.T, got, want int) {\n\tif got != want {\n\t\tt.Fatalf(\"got %d, want %d\", got, want)\n\t}\n}",
				Correct: "func assertEqual(t *testing.T, got, want int) {\n\tt.Helper()\n\tif got != want {\n\t\tt.Fatalf(\"got %d, want %d\", got, want)\n\t}\n}",
			},
		},
	}
}

func (missingTestHelperCallRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	declaration, _ := node.(*ast.FuncDecl)
	if declaration == nil || ctx == nil || ctx.Info() == nil || ctx.PackageSyntax() == nil {
		return nil, fmt.Errorf(
			"%s requires a function declaration, type information and package syntax",
			missingTestHelperCallID,
		)
	}
	prefixedOnly, found := ctx.BooleanOption("prefixed-names-only")
	if !found {
		return nil, fmt.Errorf(
			"%s requires the prefixed-names-only option",
			missingTestHelperCallID,
		)
	}
	if declaration.Body == nil ||
		testEntryPointDeclaration(ctx, declaration) ||
		prefixedOnly && !testHelperName(declaration.Name.Name) ||
		namedSubtestBody(ctx, declaration) {
		return nil, nil
	}
	info := ctx.Info()
	for _, field := range declaration.Type.Params.List {
		if testingContextType(info.TypeOf(field.Type)) == "" {
			continue
		}
		for _, name := range field.Names {
			parameter := info.Defs[name]
			reports, helped := testingParameterUse(info, declaration.Body, parameter)
			if !reports || helped {
				continue
			}
			return missingHelperFinding(ctx, declaration, parameter.Name())
		}
	}
	return nil, nil
}

func missingHelperFinding(
	ctx *TypesContext,
	declaration *ast.FuncDecl,
	parameter string,
) ([]Finding, error) {
	range_, err := ctx.Range(declaration.Name)
	if err != nil {
		return nil, err
	}
	insertion, err := ctx.PositionRange(
		declaration.Body.Lbrace + 1,
		declaration.Body.Lbrace + 1,
	)
	if err != nil {
		return nil, err
	}
	// The first statement, or the closing brace of an empty body, follows
	// the inserted call; when it sits on the opening brace's line it needs
	// a newline of its own.
	next := declaration.Body.Rbrace
	if len(declaration.Body.List) != 0 {
		next = declaration.Body.List[0].Pos()
	}
	between, err := ctx.PositionRange(declaration.Body.Lbrace, next)
	if err != nil {
		return nil, err
	}
	text := "\n\t" + parameter + ".Helper()"
	if !bytes.ContainsRune(ctx.File().Bytes()[between.Start:between.End], '\n') {
		text += "\n"
	}
	return []Finding{
		{
			MessageKey: missingTestHelperCallID,
			Message: fmt.Sprintf(
				"%s reports test failures through %s but never calls %s.Helper(), so a failure points at this function instead of its caller",
				declaration.Name.Name,
				parameter,
				parameter,
			),
			Range: range_,
			Help: fmt.Sprintf("call %s.Helper() at the start of the helper", parameter),
			Fixes: []Fix{
				{
					Name: addHelperCallFix,
					Safety: FixSuggestion,
					Edits: []Edit{{Range: insertion, NewText: text}},
				},
			},
		},
	}, nil
}

// testEntryPointDeclaration reports whether go test runs the declaration: a
// top-level function in a _test.go file with a Test, Benchmark or Fuzz name,
// or an Example name and no parameters.
func testEntryPointDeclaration(ctx *TypesContext, declaration *ast.FuncDecl) bool {
	name := declaration.Name.Name
	return declaration.Recv == nil &&
		isTestFilePath(ctx.File().Path()) &&
		testEntryPoint(name) &&
		(!strings.HasPrefix(name, "Example") || len(declaration.Type.Params.List) == 0)
}

// namedSubtestBody reports whether the declared function is passed by name
// as the body of a subtest, sub-benchmark, fuzz target or synctest bubble
// in its package and never called directly, as thelper skips it: its
// failures belong to the subtest it runs.
func namedSubtestBody(ctx *TypesContext, declaration *ast.FuncDecl) bool {
	object := ctx.Info().Defs[declaration.Name]
	uses := ctx.PackageSyntax().memoized(
		"named-subtest-bodies",
		func() any {
			bodies := make(map[types.Object]bool)
			called := make(map[types.Object]bool)
			for index := range ctx.PackageSyntax().Len() {
				ast.Inspect(
					ctx.PackageSyntax().At(index),
					func(node ast.Node) bool {
						call, ok := node.(*ast.CallExpr)
						if !ok {
							return true
						}
						called[calledObject(ctx.Info(), call.Fun)] = true
						if argument := subtestBodyArgument(
							ctx.Info(),
							call,
						);
							argument != nil {
							bodies[calledObject(ctx.Info(), argument)] = true
						}
						return true
					},
				)
			}
			return [2]map[types.Object]bool{bodies, called}
		},
	).([2]map[types.Object]bool)
	return object != nil && uses[0][object] && !uses[1][object]
}

// calledObject returns the function an identifier or selector names.
func calledObject(info *types.Info, expression ast.Expr) types.Object {
	switch value := ast.Unparen(expression).(type) {
	case *ast.Ident:
		return info.Uses[value]
	case *ast.SelectorExpr:
		return info.Uses[value.Sel]
	}
	return nil
}

// subtestBodyArgument returns the body argument of t.Run, b.Run, f.Fuzz or
// synctest.Test.
func subtestBodyArgument(info *types.Info, call *ast.CallExpr) ast.Expr {
	function, ok := typeutil.Callee(info, call).(*types.Func)
	if !ok || function.Pkg() == nil {
		return nil
	}
	index := -1
	switch {
	case function.Pkg().Path() == "testing" && function.Name() == "Run":
		index = 1
	case function.Pkg().Path() == "testing" && function.Name() == "Fuzz":
		index = 0
	case function.Pkg().Path() == "testing/synctest" && function.Name() == "Test":
		index = 1
	}
	if index < 0 || index >= len(call.Args) {
		return nil
	}
	return call.Args[index]
}

// testHelperName reports whether a function name starts with one of the
// helper prefixes followed by an upper-case letter or nothing.
func testHelperName(name string) bool {
	lower := strings.ToLower(name)
	for _, prefix := range testHelperPrefixes {
		if !strings.HasPrefix(lower, prefix) {
			continue
		}
		rest := name[len(prefix):]
		next, _ := utf8.DecodeRuneInString(rest)
		return rest == "" || unicode.IsUpper(next)
	}
	return false
}

// testingParameterUse reports whether the body calls a failure method on the
// parameter and whether it calls Helper on it.
func testingParameterUse(
	info *types.Info,
	body *ast.BlockStmt,
	parameter types.Object,
) (reports bool, helped bool) {
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			call, _ := node.(*ast.CallExpr)
			if call == nil {
				return true
			}
			selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
			if selector == nil {
				return true
			}
			receiver, _ := ast.Unparen(selector.X).(*ast.Ident)
			if receiver == nil || info.Uses[receiver] != parameter {
				return true
			}
			reports = reports || testingFailureMethods[selector.Sel.Name]
			helped = helped || selector.Sel.Name == "Helper"
			return true
		},
	)
	return reports, helped
}
