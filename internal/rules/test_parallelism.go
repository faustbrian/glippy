package rules

import (
	"fmt"
	"go/ast"
	"go/types"
)

const missingParallelTestID = "missing-parallel-test"

type missingParallelTestRule struct{}

// NewMissingParallelTestRule constructs the rule for tests and subtests
// that do not call t.Parallel.
func NewMissingParallelTestRule() Rule {
	return missingParallelTestRule{}
}

func (missingParallelTestRule) Metadata() Metadata {
	return Metadata{
		ID: missingParallelTestID,
		Summary: "detects tests and subtests that do not call t.Parallel",
		Documentation: "go test runs a package's tests one after another unless they call t.Parallel, so a large suite of independent tests takes far longer than it needs to, and tests that would race when run together are never found out. Many tests must stay serial, such as ones that change process state, so the rule is in the restriction preset. It is adapted from golangci-lint's paralleltest check. It reports a Test function that does not call t.Parallel, and, under the message key missing-parallel-subtest, a function literal it passes to its own t.Run that does not, unless that function calls t.Setenv or t.Chdir, which cannot be combined with t.Parallel.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl},
		Categories: []Category{CategoryPerformance},
		KnownLimitations: []string{
			"Only Test functions in _test.go files and the function literals they pass directly to their own t.Run are checked; a named subtest function or a helper that runs subtests is not followed.",
			"A call to t.Parallel, t.Setenv or t.Chdir counts anywhere in the function's own body, outside nested function literals; one made through a helper or a method value does not, so such a test is reported. os.Setenv, cryptotest.SetGlobalRandom and other process-state changes do not exempt a test, see parallel-test-mutates-process-state.",
			"paralleltest's ignore-missing-subtests option has no counterpart; subtest findings have their own message key for suppressions.",
			"No fix is offered, because whether a test can run in parallel is a test decision.",
		},
		Examples: []Example{
			{
				Title: "Run independent tests in parallel",
				Incorrect: "func TestParse(t *testing.T) {\n\tcheck(t, Parse(\"a\"))\n}",
				Correct: "func TestParse(t *testing.T) {\n\tt.Parallel()\n\tcheck(t, Parse(\"a\"))\n}",
			},
		},
	}
}

func (missingParallelTestRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	declaration, err := parallelTestDeclaration(ctx, node, missingParallelTestID)
	if err != nil || declaration == nil {
		return nil, err
	}
	info := ctx.Info()
	findings := make([]Finding, 0)
	parent := functionTestingParameter(info, declaration.Type)
	if !mayStaySerial(info, declaration.Body, parent) {
		range_, err := ctx.Range(declaration.Name)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: missingParallelTestID,
				Message: declaration.Name.Name +
					" does not call t.Parallel, so it runs alone among the package's tests",
				Range: range_,
				Help: "call t.Parallel at the start of the test, or suppress the finding with the reason it must run alone",
			},
		)
	}
	for _, literal := range ownSubtests(info, declaration.Body, parent) {
		if mayStaySerial(info, literal.Body, functionTestingParameter(info, literal.Type)) {
			continue
		}
		range_, err := ctx.Range(literal.Type)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "missing-parallel-subtest",
				Message: "this subtest does not call t.Parallel, so it runs one after another with its siblings",
				Range: range_,
				Help: "call t.Parallel at the start of the subtest, or suppress the finding with the reason it must run alone",
			},
		)
	}
	return findings, nil
}

// parallelTestDeclaration validates the context and returns the node as a
// Test function, or nil when it is not one.
func parallelTestDeclaration(ctx *TypesContext, node ast.Node, id string) (*ast.FuncDecl, error) {
	declaration, _ := node.(*ast.FuncDecl)
	if declaration == nil || ctx == nil || ctx.Info() == nil || ctx.File() == nil {
		return nil, fmt.Errorf(
			"%s requires a function declaration and type information",
			id,
		)
	}
	if !testFunction(ctx, declaration) {
		return nil, nil
	}
	return declaration, nil
}

// mayStaySerial reports whether a test body calls t.Parallel, or t.Setenv
// or t.Chdir, which panic in a parallel test.
func mayStaySerial(info *types.Info, body *ast.BlockStmt, test types.Object) bool {
	return callsTestingMethod(info, body, test, "Parallel") ||
		callsTestingMethod(info, body, test, "Setenv") ||
		callsTestingMethod(info, body, test, "Chdir")
}

// callsTestingMethod reports whether a body calls the named testing method
// on its own testing parameter, outside nested function literals.
func callsTestingMethod(
	info *types.Info,
	body *ast.BlockStmt,
	test types.Object,
	name string,
) bool {
	if test == nil {
		return false
	}
	found := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch value := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.CallExpr:
				selector, _ := ast.Unparen(value.Fun).(*ast.SelectorExpr)
				if selector != nil &&
					selector.Sel.Name == name &&
					directObject(info, selector.X) == test {
					found = true
				}
			}
			return !found
		},
	)
	return found
}

// ownSubtests returns the function literals a test body passes to its own
// t.Run, outside nested function literals.
func ownSubtests(info *types.Info, body *ast.BlockStmt, test types.Object) []*ast.FuncLit {
	subtests := make([]*ast.FuncLit, 0)
	if test == nil {
		return subtests
	}
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch value := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.CallExpr:
				literal := testingRunLiteral(info, value)
				selector, _ := ast.Unparen(value.Fun).(*ast.SelectorExpr)
				if literal != nil && directObject(info, selector.X) == test {
					subtests = append(subtests, literal)
				}
			}
			return true
		},
	)
	return subtests
}
