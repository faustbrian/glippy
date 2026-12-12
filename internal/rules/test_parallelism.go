package rules

import (
	"fmt"
	"go/ast"
	"go/types"
)

const (
	parallelSubtestsWithoutParallelParentID = "parallel-subtests-without-parallel-parent"
	missingParallelTestID = "missing-parallel-test"
)

type parallelSubtestsWithoutParallelParentRule struct{}

type missingParallelTestRule struct{}

// NewParallelSubtestsWithoutParallelParentRule constructs the rule for
// tests whose parallelism differs between the test and its subtests.
func NewParallelSubtestsWithoutParallelParentRule() Rule {
	return parallelSubtestsWithoutParallelParentRule{}
}

// NewMissingParallelTestRule constructs the rule for tests and subtests
// that do not call t.Parallel.
func NewMissingParallelTestRule() Rule {
	return missingParallelTestRule{}
}

func (parallelSubtestsWithoutParallelParentRule) Metadata() Metadata {
	return Metadata{
		ID: parallelSubtestsWithoutParallelParentID,
		Summary: "detects tests whose subtests run in parallel while the test itself does not, or the reverse",
		Documentation: "Subtests that call t.Parallel pause until their parent test's function returns, and run in parallel only with each other unless the parent also calls t.Parallel, so the top-level test still runs alone among the package's tests. A parent that calls t.Parallel while none of its subtests do runs its subtests one after another. Either way the test is slower than its author meant. The rule is adapted from golangci-lint's tparallel check. It reports a Test function whose t.Run function literals call t.Parallel when the test does not and calls neither t.Setenv nor t.Chdir, and, under the message key parallel-parent-without-parallel-subtests, one that calls t.Parallel and has t.Run function literals none of which does.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl},
		Categories: []Category{CategoryPerformance, CategoryMaintainability},
		KnownLimitations: []string{
			"Only Test functions in _test.go files and the function literals they pass directly to their own t.Run are checked; a named subtest function or a helper that runs subtests is not followed.",
			"A call to t.Parallel counts anywhere in the function's own body, outside nested function literals; a call through a helper or a method value does not.",
			"A test with parallel subtests is not reported when it calls t.Setenv or t.Chdir, which make t.Parallel panic, though cryptotest.SetGlobalRandom, which does too, is not recognized, and a parallel test is not reported when any of its subtests is run by name or passes its t to a helper whose parameter has a Parallel method, which may call it.",
			"No fix is offered, because a test may stay serial on purpose.",
		},
		Examples: []Example{
			{
				Title: "Run the parent in parallel as well",
				Incorrect: "func TestParse(t *testing.T) {\n\tfor _, tt := range cases {\n\t\tt.Run(tt.name, func(t *testing.T) {\n\t\t\tt.Parallel()\n\t\t})\n\t}\n}",
				Correct: "func TestParse(t *testing.T) {\n\tt.Parallel()\n\tfor _, tt := range cases {\n\t\tt.Run(tt.name, func(t *testing.T) {\n\t\t\tt.Parallel()\n\t\t})\n\t}\n}",
			},
		},
	}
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

func (parallelSubtestsWithoutParallelParentRule) RunTypes(
	ctx *TypesContext,
	node ast.Node,
) ([]Finding, error) {
	declaration, err := parallelTestDeclaration(
		ctx,
		node,
		parallelSubtestsWithoutParallelParentID,
	)
	if err != nil || declaration == nil {
		return nil, err
	}
	info := ctx.Info()
	parent := functionTestingParameter(info, declaration.Type)
	parentParallel := callsTestingMethod(info, declaration.Body, parent, "Parallel")
	subtests := ownSubtests(info, declaration.Body, parent)
	parallelSubtests := 0
	// A subtest that hands its t to a helper, or one run by name, may call
	// t.Parallel where the rule cannot see it.
	hidden := runsNamedSubtest(info, declaration.Body, parent)
	for _, literal := range subtests {
		test := functionTestingParameter(info, literal.Type)
		if callsTestingMethod(info, literal.Body, test, "Parallel") {
			parallelSubtests++
		}
		hidden = hidden || passesTestingValue(info, literal.Body, test)
	}
	var finding Finding
	switch {
	case parallelSubtests > 0 && !mayStaySerial(info, declaration.Body, parent):
		finding = Finding{
			MessageKey: parallelSubtestsWithoutParallelParentID,
			Message: fmt.Sprintf(
				"the subtests of %s call t.Parallel but %s does not, so it still runs alone among the package's tests",
				declaration.Name.Name,
				declaration.Name.Name,
			),
			Help: "call t.Parallel at the start of the test as well",
		}
	case parentParallel && len(subtests) > 0 && parallelSubtests == 0 && !hidden:
		finding = Finding{
			MessageKey: "parallel-parent-without-parallel-subtests",
			Message: fmt.Sprintf(
				"%s calls t.Parallel but none of its subtests does, so they run one after another",
				declaration.Name.Name,
			),
			Help: "call t.Parallel at the start of each subtest that can run in parallel",
		}
	default:
		return nil, nil
	}
	range_, err := ctx.Range(declaration.Name)
	if err != nil {
		return nil, err
	}
	finding.Range = range_
	return []Finding{finding}, nil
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

// runsNamedSubtest reports whether a test body passes something other than
// a function literal to its own t.Run.
func runsNamedSubtest(info *types.Info, body *ast.BlockStmt, test types.Object) bool {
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
					selector.Sel.Name == "Run" &&
					len(value.Args) == 2 &&
					directObject(info, selector.X) == test &&
					testingRunLiteral(info, value) == nil {
					found = true
				}
			}
			return !found
		},
	)
	return found
}

// passesTestingValue reports whether a body passes its testing parameter
// to a call whose parameter has a Parallel method, such as a helper taking
// a *testing.T, outside nested function literals. An assertion library's
// TestingT interface has none, so it cannot call t.Parallel.
func passesTestingValue(info *types.Info, body *ast.BlockStmt, test types.Object) bool {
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
				var signature *types.Signature
				// A helper may be called through a named function type.
				if type_ := info.TypeOf(value.Fun); type_ != nil {
					signature, _ = type_.Underlying().(*types.Signature)
				}
				for index, argument := range value.Args {
					if signature == nil ||
						directObject(info, argument) != test {
						continue
					}
					parameter := signatureParameterType(signature, index)
					method, _, _ := types.LookupFieldOrMethod(
						parameter,
						true,
						nil,
						"Parallel",
					)
					found = found || method != nil
				}
			}
			return !found
		},
	)
	return found
}

// signatureParameterType returns the type of the parameter an argument at
// the index binds to, following a variadic parameter.
func signatureParameterType(signature *types.Signature, index int) types.Type {
	parameters := signature.Params()
	if signature.Variadic() && index >= parameters.Len() - 1 {
		return parameters.At(parameters.Len() - 1).Type().(*types.Slice).Elem()
	}
	return parameters.At(index).Type()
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
