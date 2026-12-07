package rules

import (
	"fmt"
	"go/ast"
	"go/types"
	"sort"
	"strings"
)

const broadInterfaceParameterID = "broad-interface-parameter"

type broadInterfaceParameterRule struct{}

// NewBroadInterfaceParameterRule constructs the restriction rule for
// interface parameters whose function calls only some of their methods.
func NewBroadInterfaceParameterRule() Rule {
	return broadInterfaceParameterRule{}
}

func (broadInterfaceParameterRule) Metadata() Metadata {
	return Metadata{
		ID: broadInterfaceParameterID,
		Summary: "detects interface parameters whose function calls only some of the interface's methods",
		Documentation: "The bigger the interface, the weaker the abstraction, says the Go Proverbs, and Code Review Comments asks consumers to define the small interface they need. A function that takes an io.ReadCloser and only calls Read asks every caller for a Close it never uses, so a caller holding only an io.Reader cannot pass it, and a test fake must implement methods nothing calls. This restriction rule reports a parameter of a named interface type with at least two methods when the function uses the parameter only to call its methods and calls fewer of them than the interface declares. Narrowing by usage alone can be the wrong call when the wider interface is part of a stable contract, which is why the rule is opt-in.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl, NodeFuncLit},
		Categories: []Category{CategoryStyle, CategoryMaintainability},
		KnownLimitations: []string{
			"A parameter that the function passes on, assigns, compares, converts, asserts, or uses as a method value is not reported, because those uses may need the whole interface.",
			"An unused parameter is not reported; constant-or-unread-parameter owns that case.",
			"Interfaces with an unexported method, such as testing.TB, are not reported, because no other package can implement a narrower one that callers would satisfy, and context.Context is not reported, because callers always hold one.",
			"A method whose signature an interface fixes, and a function literal that must match a function type, are reported like any other function.",
			"Type parameters and unnamed interface types are not reported.",
			"No fix is offered because the narrower interface may not exist yet and changing the signature affects every caller.",
		},
		Examples: []Example{
			{
				Title: "Accept only what the function calls",
				Incorrect: "func count(source io.ReadCloser) int {\n\tdata, _ := io.ReadAll(source)\n\treturn len(data)\n}",
				Correct: "func count(source io.Reader) int {\n\tdata, _ := io.ReadAll(source)\n\treturn len(data)\n}",
			},
		},
	}
}

func (broadInterfaceParameterRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("%s requires type information", broadInterfaceParameterID)
	}
	var function *ast.FuncType
	var body *ast.BlockStmt
	switch value := node.(type) {
	case *ast.FuncDecl:
		function, body = value.Type, value.Body
	case *ast.FuncLit:
		function, body = value.Type, value.Body
	default:
		return nil, fmt.Errorf(
			"%s requires a function declaration or literal",
			broadInterfaceParameterID,
		)
	}
	if body == nil {
		return nil, nil
	}
	info := ctx.Info()
	findings := make([]Finding, 0)
	for _, field := range function.Params.List {
		for _, name := range field.Names {
			object := info.Defs[name]
			named, methods := broadInterfaceMethods(object.Type())
			if named == nil {
				continue
			}
			called, only := methodCallsOnly(info, body, object)
			if !only || len(called) == 0 || len(called) >= methods {
				continue
			}
			range_, err := ctx.Range(name)
			if err != nil {
				return nil, err
			}
			typeName := types.TypeString(named, types.RelativeTo(ctx.Package()))
			article := "a"
			if strings.ContainsRune("aeiouAEIOU", rune(typeName[0])) {
				article = "an"
			}
			findings = append(
				findings,
				Finding{
					MessageKey: broadInterfaceParameterID,
					Message: fmt.Sprintf(
						"parameter %s is %s %s, which has %d methods, but the function calls only %s",
						name.Name,
						article,
						typeName,
						methods,
						joinWords(called),
					),
					Range: range_,
					Help: "accept an interface with only the methods the function calls",
				},
			)
		}
	}
	return findings, nil
}

// broadInterfaceMethods returns a named interface type with at least two
// methods, all exported, and its method count; it returns nil for every
// other type and for context.Context.
func broadInterfaceMethods(type_ types.Type) (*types.Named, int) {
	named, ok := types.Unalias(type_).(*types.Named)
	if !ok {
		return nil, 0
	}
	interface_, ok := named.Underlying().(*types.Interface)
	if !ok || interface_.NumMethods() < 2 {
		return nil, 0
	}
	object := named.Obj()
	if object.Pkg() != nil && object.Pkg().Path() == "context" && object.Name() == "Context" {
		return nil, 0
	}
	for method := range interface_.Methods() {
		if !method.Exported() {
			return nil, 0
		}
	}
	return named, interface_.NumMethods()
}

// methodCallsOnly reports the sorted names of the methods the body calls on
// the parameter, and whether calling methods is the only use of it.
func methodCallsOnly(info *types.Info, body *ast.BlockStmt, object types.Object) ([]string, bool) {
	allowed := make(map[*ast.Ident]bool)
	called := make(map[string]bool)
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
			if !ok {
				return true
			}
			receiver, ok := ast.Unparen(selector.X).(*ast.Ident)
			if ok && info.Uses[receiver] == object {
				allowed[receiver] = true
				called[selector.Sel.Name] = true
			}
			return true
		},
	)
	only := true
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			identifier, ok := node.(*ast.Ident)
			if ok && info.Uses[identifier] == object && !allowed[identifier] {
				only = false
			}
			return only
		},
	)
	names := make([]string, 0, len(called))
	for name := range called {
		names = append(names, name)
	}
	sort.Strings(names)
	return names, only
}

// joinWords joins words as "a", "a and b", or "a, b and c".
func joinWords(words []string) string {
	if len(words) == 1 {
		return words[0]
	}
	return strings.Join(words[:len(words) - 1], ", ") + " and " + words[len(words) - 1]
}
