package rules

import (
	"fmt"
	"go/ast"
	"go/types"
)

const testHelperShapeID = "test-helper-shape"

// testingParameterNames are the names thelper expects for each testing
// parameter type.
var testingParameterNames = map[string]string{"T": "t", "B": "b", "F": "f", "TB": "tb"}

type testHelperShapeRule struct{}

// NewTestHelperShapeRule constructs the restriction rule for test helpers
// whose Helper call or testing parameter is out of place.
func NewTestHelperShapeRule() Rule {
	return testHelperShapeRule{}
}

func (testHelperShapeRule) Metadata() Metadata {
	return Metadata{
		ID: testHelperShapeID,
		Summary: "detects test helpers whose Helper call is not first or whose testing parameter is out of place or misnamed",
		Documentation: "golangci-lint's thelper asks a test helper to call Helper as its first statement, so a failure in any statement names the caller's line, to take its testing parameter first or right after a context.Context, and to name it t, b, f or tb for *testing.T, *testing.B, *testing.F and testing.TB. This restriction rule ports those three checks for the helpers missing-test-helper-call considers: functions and methods with a testing parameter that are not test entry points or named subtest bodies. It reports a helper that calls Helper on the parameter but not as its first statement, whose testing parameter is not first or second after a context.Context, or whose named testing parameter has another name.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl},
		Categories: []Category{CategoryStyle},
		KnownLimitations: []string{
			"Unlike thelper, which reports any helper that does not start with Helper, a helper that never calls Helper outside its function literals is left to missing-test-helper-call, which reports it when it fails the test.",
			"Unlike thelper, which checks the first parameter of each testing type, only the first testing parameter of any type is checked, and Helper must be called on that parameter, not on another testing value.",
			"Unlike thelper, which counts fields, parameters are counted one by one, so in func(a, b context.Context, t *testing.T) the testing parameter is third and reported.",
			"Unlike thelper, which skips functions, methods and literals named with a Test, Benchmark or Fuzz prefix, only test entry points that go test runs and named subtest bodies are skipped, as missing-test-helper-call skips them; function literals are not checked.",
			"As in thelper, an unnamed or blank testing parameter is checked only for its position, and a variadic testing parameter is not checked.",
		},
		Examples: []Example{
			{
				Title: "Call Helper first",
				Incorrect: "func assertEqual(got, want int, t *testing.T) {\n\tif got != want {\n\t\tt.Helper()\n\t\tt.Fatalf(\"got %d, want %d\", got, want)\n\t}\n}",
				Correct: "func assertEqual(t *testing.T, got, want int) {\n\tt.Helper()\n\tif got != want {\n\t\tt.Fatalf(\"got %d, want %d\", got, want)\n\t}\n}",
			},
		},
	}
}

func (testHelperShapeRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	declaration, _ := node.(*ast.FuncDecl)
	if declaration == nil || ctx == nil || ctx.Info() == nil || ctx.PackageSyntax() == nil {
		return nil, fmt.Errorf(
			"%s requires a function declaration, type information and package syntax",
			testHelperShapeID,
		)
	}
	if declaration.Body == nil ||
		testEntryPointDeclaration(ctx, declaration) ||
		namedSubtestBody(ctx, declaration) {
		return nil, nil
	}
	info := ctx.Info()
	fields := declaration.Type.Params.List
	// position counts parameters, not fields, so a, b context.Context
	// counts as two.
	position := 0
	for _, field := range fields {
		kind := testingContextType(info.TypeOf(field.Type))
		if kind == "" {
			position += max(len(field.Names), 1)
			continue
		}
		var messages []string
		var keys []string
		if position > 1 || position == 1 && !contextParameter(info.TypeOf(fields[0].Type)) {
			keys = append(keys, "testing-parameter-not-first")
			messages = append(
				messages,
				fmt.Sprintf(
					"the %s parameter of %s is not its first parameter, or second after a context.Context",
					testingTypeName(kind),
					declaration.Name.Name,
				),
			)
		}
		if len(field.Names) > 0 && field.Names[0].Name != "_" {
			name := field.Names[0].Name
			if want := testingParameterNames[kind]; name != want {
				keys = append(keys, "testing-parameter-name")
				messages = append(
					messages,
					fmt.Sprintf(
						"the %s parameter of %s is named %s instead of %s",
						testingTypeName(kind),
						declaration.Name.Name,
						name,
						want,
					),
				)
			}
			helped := callsHelperDirectly(
				info,
				declaration.Body,
				info.Defs[field.Names[0]],
			)
			if helped &&
				!startsWithHelper(
					info,
					declaration.Body,
					info.Defs[field.Names[0]],
				) {
				keys = append(keys, "helper-call-not-first")
				messages = append(
					messages,
					fmt.Sprintf(
						"%s calls %s.Helper() after other statements, so a failure before it names this function's line",
						declaration.Name.Name,
						name,
					),
				)
			}
		}
		range_, err := ctx.Range(declaration.Name)
		if err != nil {
			return nil, err
		}
		findings := make([]Finding, 0, len(keys))
		for index, key := range keys {
			findings = append(
				findings,
				Finding{
					MessageKey: key,
					Message: messages[index],
					Range: range_,
					Help: testHelperShapeHelp[key],
				},
			)
		}
		return findings, nil
	}
	return nil, nil
}

var testHelperShapeHelp = map[string]string{
	"testing-parameter-not-first": "move the testing parameter to the front, after a context.Context if there is one",
	"testing-parameter-name": "rename the testing parameter to the name thelper expects",
	"helper-call-not-first": "call Helper as the first statement of the helper",
}

// testingTypeName spells a testing type kind as Go source writes it.
func testingTypeName(kind string) string {
	if kind == "TB" {
		return "testing.TB"
	}
	return "*testing." + kind
}

// startsWithHelper reports whether the body's first statement calls Helper
// on the parameter. The body is not empty, since it calls Helper.
func startsWithHelper(info *types.Info, body *ast.BlockStmt, parameter types.Object) bool {
	statement, _ := body.List[0].(*ast.ExprStmt)
	if statement == nil {
		return false
	}
	call, _ := ast.Unparen(statement.X).(*ast.CallExpr)
	if call == nil {
		return false
	}
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil || selector.Sel.Name != "Helper" {
		return false
	}
	receiver, _ := ast.Unparen(selector.X).(*ast.Ident)
	return receiver != nil && info.Uses[receiver] == parameter
}

// contextParameter reports whether a parameter's type is context.Context
// itself, or an alias of it, and not a pointer to it.
func contextParameter(type_ types.Type) bool {
	named, ok := types.Unalias(type_).(*types.Named)
	return ok &&
		named.Obj().Pkg() != nil &&
		named.Obj().Pkg().Path() == "context" &&
		named.Obj().Name() == "Context"
}

// callsHelperDirectly reports whether the body, outside function literals,
// calls Helper on the parameter; a literal that calls it is a helper of
// its own.
func callsHelperDirectly(info *types.Info, body *ast.BlockStmt, parameter types.Object) bool {
	called := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if _, literal := node.(*ast.FuncLit); literal || called {
				return false
			}
			call, _ := node.(*ast.CallExpr)
			if call == nil {
				return true
			}
			selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
			if selector != nil && selector.Sel.Name == "Helper" {
				receiver, _ := ast.Unparen(selector.X).(*ast.Ident)
				called = receiver != nil && info.Uses[receiver] == parameter
			}
			return !called
		},
	)
	return called
}
