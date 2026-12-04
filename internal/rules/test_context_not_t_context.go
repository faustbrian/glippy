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
		Documentation: "Since Go 1.24, testing.T, testing.B, testing.F, and testing.TB provide a Context method whose context is canceled just before the test's cleanup functions run. A test that starts work with context.Background or context.TODO instead gives that work no cancellation tied to the test, so goroutines and requests it starts can outlive the test and leak into the next one. The Google style guide asks tests to use the test's context.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetPedantic},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryStyle, CategoryMaintainability},
		KnownLimitations: []string{
			"Only _test.go files are checked, and only calls inside a function or function literal that can see a named *testing.T, *testing.B, *testing.F, or testing.TB parameter.",
			"Calls inside a cleanup callback, a function literal passed to a testing Cleanup method directly or through a local variable, are not reported, nor are calls whose result is stored in a context variable, or a context derived from it, that such a callback in the same test uses, because the test's context is canceled before cleanup runs.",
			"Code that runs during cleanup but is not recognized as such is still reported: a helper called from a cleanup callback, a teardown closure returned by another function, and a context stored in a struct field or passed into a client that cleanup uses. The help says to use the test's context unless the code runs during cleanup.",
			"Past a function whose testing parameter is blank or unnamed, and for a *testing.F seen from inside a function literal, where F.Context panics in the fuzz target, nothing is reported.",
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
	callbackCache := make(map[ast.Node]map[*ast.FuncLit]bool)
	callbacks := func(function ast.Node) map[*ast.FuncLit]bool {
		if cached, found := callbackCache[function]; found {
			return cached
		}
		computed := cleanupCallbacks(info, function)
		callbackCache[function] = computed
		return computed
	}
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
			testing, function := enclosingTestingParameter(info, stack, callbacks)
			if testing == "" ||
				cleanupUsesResult(info, stack, function, callbacks(function)) {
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
					Help: fmt.Sprintf(
						"use %s.Context() unless this code runs during cleanup",
						testing,
					),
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
// whose Context the call can use, and the function that declares it. It
// returns an empty name inside a cleanup callback, where the test's context
// is already canceled, past a function whose testing parameter is blank or
// unnamed, and for a *testing.F seen from inside a nested function literal,
// because F.Context panics inside the fuzz target.
func enclosingTestingParameter(
	info *types.Info,
	stack []ast.Node,
	callbacks func(ast.Node) map[*ast.FuncLit]bool,
) (string, ast.Node) {
	crossed := false
	for index := len(stack) - 1; index >= 0; index-- {
		var function *ast.FuncType
		switch value := stack[index].(type) {
		case *ast.FuncDecl:
			function = value.Type
		case *ast.FuncLit:
			function = value.Type
		default:
			continue
		}
		for outer := index - 1; outer >= 0; outer-- {
			if _, ok := stack[index].(*ast.FuncLit); !ok {
				break
			}
			switch stack[outer].(type) {
			case *ast.FuncDecl, *ast.FuncLit:
				if callbacks(stack[outer])[stack[index].(*ast.FuncLit)] {
					return "", nil
				}
				outer = -1
			}
		}
		name, kind, found := testingContextParameter(info, function)
		if found {
			if name == "" || kind == "F" && crossed {
				return "", nil
			}
			return name, stack[index]
		}
		crossed = true
	}
	return "", nil
}

// testingContextParameter returns the first parameter whose type has a
// Context method from the testing package: its name, empty when blank or
// unnamed, the testing type's name, and whether one was found.
func testingContextParameter(info *types.Info, function *ast.FuncType) (string, string, bool) {
	if function == nil || function.Params == nil {
		return "", "", false
	}
	for _, field := range function.Params.List {
		kind := testingContextType(info.TypeOf(field.Type))
		if kind == "" {
			continue
		}
		if len(field.Names) == 0 || field.Names[0].Name == "_" {
			return "", kind, true
		}
		return field.Names[0].Name, kind, true
	}
	return "", "", false
}

// testingContextType returns "T", "B", "F", or "TB" for *testing.T,
// *testing.B, *testing.F, and testing.TB, and an empty string otherwise.
func testingContextType(type_ types.Type) string {
	if type_ == nil {
		return ""
	}
	type_ = types.Unalias(type_)
	pointer := false
	if element, isPointer := type_.(*types.Pointer); isPointer {
		type_ = types.Unalias(element.Elem())
		pointer = true
	}
	named, _ := type_.(*types.Named)
	if named == nil || named.Obj().Pkg() == nil || named.Obj().Pkg().Path() != "testing" {
		return ""
	}
	switch name := named.Obj().Name(); name {
	case "T", "B", "F":
		if pointer {
			return name
		}
	case "TB":
		if !pointer {
			return name
		}
	}
	return ""
}

// testingCleanupCall reports whether the call is a Cleanup method of a
// testing value.
func testingCleanupCall(info *types.Info, call *ast.CallExpr) bool {
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil || selector.Sel.Name != "Cleanup" || len(call.Args) != 1 {
		return false
	}
	method, _ := info.Uses[selector.Sel].(*types.Func)
	return method != nil && method.Pkg() != nil && method.Pkg().Path() == "testing"
}

// cleanupCallbacks returns the function literals in the function that run
// as cleanup: literals passed directly to a testing Cleanup method, and
// literals bound to a local variable that is passed to one.
func cleanupCallbacks(info *types.Info, function ast.Node) map[*ast.FuncLit]bool {
	callbacks := make(map[*ast.FuncLit]bool)
	bound := make(map[types.Object]*ast.FuncLit)
	var registered []types.Object
	ast.Inspect(
		function,
		func(node ast.Node) bool {
			switch value := node.(type) {
			case *ast.CallExpr:
				if !testingCleanupCall(info, value) {
					return true
				}
				switch argument := ast.Unparen(value.Args[0]).(type) {
				case *ast.FuncLit:
					callbacks[argument] = true
				case *ast.Ident:
					if object := info.Uses[argument]; object != nil {
						registered = append(registered, object)
					}
				}
			case *ast.AssignStmt:
				if len(value.Lhs) != len(value.Rhs) {
					return true
				}
				for index, target := range value.Lhs {
					identifier, _ := target.(*ast.Ident)
					literal, _ := ast.Unparen(value.Rhs[index]).(*ast.FuncLit)
					if identifier != nil && literal != nil {
						if object := info.ObjectOf(identifier);
							object != nil {
							bound[object] = literal
						}
					}
				}
			case *ast.ValueSpec:
				if len(value.Names) != len(value.Values) {
					return true
				}
				for index, name := range value.Names {
					if literal, _ := ast.Unparen(
						value.Values[index],
					).(*ast.FuncLit);
						literal != nil {
						if object := info.Defs[name]; object != nil {
							bound[object] = literal
						}
					}
				}
			}
			return true
		},
	)
	for _, object := range registered {
		if literal := bound[object]; literal != nil {
			callbacks[literal] = true
		}
	}
	return callbacks
}

// cleanupUsesResult reports whether the root context call is stored in a
// context variable, or a context derived from it, that a cleanup callback in
// the testing function uses.
func cleanupUsesResult(
	info *types.Info,
	stack []ast.Node,
	function ast.Node,
	callbacks map[*ast.FuncLit]bool,
) bool {
	if function == nil || len(callbacks) == 0 {
		return false
	}
	stored := make(map[types.Object]bool)
	storeTargets := func(targets []*ast.Ident) {
		for _, identifier := range targets {
			if object := info.ObjectOf(identifier);
				object != nil && isStandardContext(object.Type()) {
				stored[object] = true
			}
		}
	}
	identifiers := func(expressions []ast.Expr) []*ast.Ident {
		var result []*ast.Ident
		for _, expression := range expressions {
			if identifier, _ := expression.(*ast.Ident); identifier != nil {
				result = append(result, identifier)
			}
		}
		return result
	}
	for index := len(stack) - 2; index >= 0; index-- {
		switch value := stack[index].(type) {
		case *ast.AssignStmt:
			storeTargets(identifiers(value.Lhs))
		case *ast.ValueSpec:
			storeTargets(value.Names)
		case ast.Stmt, *ast.FuncLit, *ast.FuncDecl:
			index = -1
		}
	}
	if len(stored) == 0 {
		return false
	}
	mentions := func(expressions []ast.Expr) bool {
		found := false
		for _, expression := range expressions {
			ast.Inspect(
				expression,
				func(node ast.Node) bool {
					identifier, _ := node.(*ast.Ident)
					found = found ||
						identifier != nil && stored[info.Uses[identifier]]
					return !found
				},
			)
		}
		return found
	}
	for changed := true; changed; {
		before := len(stored)
		ast.Inspect(
			function,
			func(node ast.Node) bool {
				switch value := node.(type) {
				case *ast.AssignStmt:
					if mentions(value.Rhs) {
						storeTargets(identifiers(value.Lhs))
					}
				case *ast.ValueSpec:
					if mentions(value.Values) {
						storeTargets(value.Names)
					}
				}
				return true
			},
		)
		changed = len(stored) != before
	}
	used := false
	for literal := range callbacks {
		ast.Inspect(
			literal.Body,
			func(node ast.Node) bool {
				identifier, _ := node.(*ast.Ident)
				used = used || identifier != nil && stored[info.Uses[identifier]]
				return !used
			},
		)
	}
	return used
}
