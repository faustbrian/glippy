package rules

import (
	"fmt"
	"go/ast"
	"go/types"
	"strings"
)

type testContextNotTContextRule struct{}

// NewTestContextNotTContextRule constructs the rule for root contexts
// created in tests that have a testing value with a Context method.
func NewTestContextNotTContextRule() Rule {
	return testContextNotTContextRule{}
}

func (testContextNotTContextRule) Metadata() Metadata {
	return Metadata{
		ID: "test-context-not-t-context",
		Summary: "detects context.Background and context.TODO in tests that can use t.Context",
		Documentation: "Since Go 1.24, testing.T, testing.B, testing.F, and testing.TB provide a Context method whose context is canceled just before the test's cleanup functions run. A test that starts work with context.Background or context.TODO instead gives that work no deadline tied to the test, so goroutines and requests it starts can outlive the test and leak into the next one. The Google style guide asks tests to use the test's context.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetPedantic},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryStyle, CategoryMaintainability},
		KnownLimitations: []string{
			"Only _test.go files are checked, and only calls inside a function or function literal that can see a named *testing.T, *testing.B, *testing.F, or testing.TB parameter.",
			"Calls inside a t.Cleanup callback, and calls whose result is stored in a variable that a Cleanup callback in the same test uses, are not reported, because the test's context is canceled before cleanup runs.",
			"No fix is offered because the test's context is canceled when the test ends, which changes behavior for work that must outlive it.",
		},
		Examples: []Example{
			{
				Title: "Use the test's context",
				Incorrect: "func TestFetch(t *testing.T) { item, err := client.Fetch(context.Background(), \"id\") }",
				Correct: "func TestFetch(t *testing.T) { item, err := client.Fetch(t.Context(), \"id\") }",
			},
		},
	}
}

func (testContextNotTContextRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("test-context-not-t-context requires type information")
	}
	file, _ := node.(*ast.File)
	if file == nil {
		return nil, fmt.Errorf("test-context-not-t-context requires a file")
	}
	if !strings.HasSuffix(ctx.File().Path(), "_test.go") {
		return nil, nil
	}
	info := ctx.Info()
	findings := make([]Finding, 0)
	var stack []ast.Node
	var rangeErr error
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			if rangeErr != nil {
				return false
			}
			if node == nil {
				stack = stack[:len(stack) - 1]
				return true
			}
			stack = append(stack, node)
			call, _ := node.(*ast.CallExpr)
			if call == nil {
				return true
			}
			root := rootContextFunction(info, call)
			if root == "" {
				return true
			}
			testing, function := enclosingTestingParameter(info, stack)
			if testing == "" || cleanupUsesResult(info, stack, function) {
				return true
			}
			range_, err := ctx.Range(call)
			if err != nil {
				rangeErr = err
				return false
			}
			findings = append(
				findings,
				Finding{
					MessageKey: "test-context-not-t-context",
					Message: fmt.Sprintf(
						"test uses context.%s(); %s.Context() is canceled when the test ends",
						root,
						testing,
					),
					Range: range_,
					Help: fmt.Sprintf("use %s.Context()", testing),
				},
			)
			return true
		},
	)
	if rangeErr != nil {
		return nil, rangeErr
	}
	return findings, nil
}

func rootContextFunction(info *types.Info, call *ast.CallExpr) string {
	if len(call.Args) != 0 {
		return ""
	}
	object := restrictionCallObject(info, call)
	for _, name := range []string{"Background", "TODO"} {
		if exactPackageFunction(object, "context", name) {
			return name
		}
	}
	return ""
}

// enclosingTestingParameter returns the name of the nearest testing value
// visible from the top of the stack and the function that declares it. It
// returns an empty name inside a Cleanup callback, where the test's context
// is already canceled.
func enclosingTestingParameter(info *types.Info, stack []ast.Node) (string, ast.Node) {
	for index := len(stack) - 1; index >= 0; index-- {
		var function *ast.FuncType
		switch value := stack[index].(type) {
		case *ast.FuncDecl:
			function = value.Type
		case *ast.FuncLit:
			if testingCleanupCallback(info, stack, index) {
				return "", nil
			}
			function = value.Type
		default:
			continue
		}
		if name := testingContextParameter(info, function); name != "" {
			return name, stack[index]
		}
	}
	return "", nil
}

// testingContextParameter returns the name of the first parameter whose
// type has a Context method from the testing package.
func testingContextParameter(info *types.Info, function *ast.FuncType) string {
	if function == nil || function.Params == nil {
		return ""
	}
	for _, field := range function.Params.List {
		if !testingContextType(info.TypeOf(field.Type)) {
			continue
		}
		for _, name := range field.Names {
			if name.Name != "_" {
				return name.Name
			}
		}
	}
	return ""
}

func testingContextType(type_ types.Type) bool {
	if type_ == nil {
		return false
	}
	if pointer, isPointer := type_.(*types.Pointer); isPointer {
		type_ = pointer.Elem()
	}
	named, _ := types.Unalias(type_).(*types.Named)
	if named == nil || named.Obj().Pkg() == nil || named.Obj().Pkg().Path() != "testing" {
		return false
	}
	switch named.Obj().Name() {
	case "T", "B", "F", "TB":
		return true
	default:
		return false
	}
}

// testingCleanupCallback reports whether the function literal at the index
// is passed to a Cleanup method of a testing value.
func testingCleanupCallback(info *types.Info, stack []ast.Node, literal int) bool {
	if literal < 1 {
		return false
	}
	call, _ := stack[literal - 1].(*ast.CallExpr)
	if call == nil {
		return false
	}
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil || selector.Sel.Name != "Cleanup" {
		return false
	}
	method, _ := info.Uses[selector.Sel].(*types.Func)
	return method != nil && method.Pkg() != nil && method.Pkg().Path() == "testing"
}

// cleanupUsesResult reports whether the root context call is stored in a
// variable that a Cleanup callback inside the testing function uses.
func cleanupUsesResult(info *types.Info, stack []ast.Node, function ast.Node) bool {
	if function == nil {
		return false
	}
	stored := make(map[types.Object]bool)
	for index := len(stack) - 2; index >= 0; index-- {
		switch value := stack[index].(type) {
		case *ast.AssignStmt:
			for _, target := range value.Lhs {
				if identifier, _ := target.(*ast.Ident); identifier != nil {
					if object := info.ObjectOf(identifier); object != nil {
						stored[object] = true
					}
				}
			}
		case *ast.ValueSpec:
			for _, name := range value.Names {
				if object := info.Defs[name]; object != nil {
					stored[object] = true
				}
			}
		case ast.Stmt, *ast.FuncLit, *ast.FuncDecl:
			index = -1
		}
	}
	if len(stored) == 0 {
		return false
	}
	used := false
	var walk []ast.Node
	ast.Inspect(
		function,
		func(node ast.Node) bool {
			if used {
				return false
			}
			if node == nil {
				walk = walk[:len(walk) - 1]
				return true
			}
			walk = append(walk, node)
			literal, _ := node.(*ast.FuncLit)
			if literal == nil || !testingCleanupCallback(info, walk, len(walk) - 1) {
				return true
			}
			ast.Inspect(
				literal.Body,
				func(inner ast.Node) bool {
					identifier, _ := inner.(*ast.Ident)
					if identifier != nil && stored[info.Uses[identifier]] {
						used = true
					}
					return !used
				},
			)
			return true
		},
	)
	return used
}
