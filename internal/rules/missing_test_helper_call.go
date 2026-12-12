package rules

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/types"
	"strings"
	"unicode"
	"unicode/utf8"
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
		Summary: "detects assertion helpers that report test failures without calling t.Helper",
		Documentation: "A test failure is reported at the line that called Error, Fatal or Fail. Inside a helper that line is the same for every caller, so the failure message points at the helper instead of the test case that failed. Calling t.Helper() marks the function as a helper, and the testing package then reports the caller's line. go-skills' testing reference asks helpers to call it, as the thelper linter does. This restriction rule reports, as thelper does, a function or method that takes a *testing.T, *testing.B, *testing.F or testing.TB parameter, is not a Test, Benchmark, Fuzz or Example function, reports a failure through the parameter, and never calls Helper on it. With prefixed-names-only it uses the narrow form the expert guidance survey measured: only names that start with assert, require, must, check, expect or verify, followed by an upper-case letter or nothing.",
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
			"Test, Benchmark, Fuzz and Example functions are never helpers. Function literals are not checked.",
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
	if declaration == nil || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"%s requires a function declaration and type information",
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
		declaration.Recv == nil && testEntryPoint(declaration.Name.Name) ||
		prefixedOnly && !testHelperName(declaration.Name.Name) {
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
