package rules

import (
	"fmt"
	"go/ast"
	"go/token"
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
		NodeInterests: []NodeKind{NodeFuncDecl},
		Categories: []Category{CategoryStyle, CategoryMaintainability},
		KnownLimitations: []string{
			"A parameter that the function passes on, assigns, compares, converts, asserts, or uses as a method value is not reported, because those uses may need the whole interface.",
			"An unused parameter is not reported; constant-or-unread-parameter owns that case.",
			"Interfaces with an unexported method, such as testing.TB, are not reported, because no other package can implement a narrower one that callers would satisfy, and context.Context is not reported, because callers always hold one.",
			"Function literals are not checked, because the function type they are passed or assigned to usually fixes their parameters. A function or method the package uses as a value, not only calls, such as a handler registered as s.health, is not checked for the same reason, and neither is a method that implements a method of an interface declared in its package or a directly imported one, such as ServeHTTP or Format; a function or method another package uses as a value is still reported.",
			"Type parameters and unnamed interface types are not reported.",
			"No fix is offered because the narrower interface may not exist yet and changing the signature affects every caller.",
		},
		Examples: []Example{
			{
				Title: "Accept only what the function calls",
				Incorrect: "func first(source io.ReadCloser) byte {\n\tbuffer := make([]byte, 1)\n\t_, _ = source.Read(buffer)\n\treturn buffer[0]\n}",
				Correct: "func first(source io.Reader) byte {\n\tbuffer := make([]byte, 1)\n\t_, _ = source.Read(buffer)\n\treturn buffer[0]\n}",
			},
		},
	}
}

func (broadInterfaceParameterRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("%s requires type information", broadInterfaceParameterID)
	}
	declaration, ok := node.(*ast.FuncDecl)
	if !ok {
		return nil, fmt.Errorf(
			"%s requires a function declaration",
			broadInterfaceParameterID,
		)
	}
	function, body := declaration.Type, declaration.Body
	if body == nil {
		return nil, nil
	}
	info := ctx.Info()
	type candidate struct {
		name *ast.Ident
		named *types.Named
		methods int
		called []string
	}
	candidates := make([]candidate, 0)
	for _, field := range function.Params.List {
		for _, name := range field.Names {
			object := info.Defs[name]
			named, methods := broadInterfaceMethods(object.Type())
			if named == nil {
				continue
			}
			called, only := methodCallsOnly(info, body, object)
			if only && len(called) > 0 && len(called) < methods {
				candidates = append(
					candidates,
					candidate{name, named, methods, called},
				)
			}
		}
	}
	// The package-wide checks run only for a function with a candidate.
	if len(candidates) == 0 || signatureFixedElsewhere(ctx, declaration) {
		return nil, nil
	}
	findings := make([]Finding, 0, len(candidates))
	for _, candidate := range candidates {
		name := candidate.name
		range_, err := ctx.Range(name)
		if err != nil {
			return nil, err
		}
		typeName := types.TypeString(
			candidate.named,
			func(package_ *types.Package) string {
				if package_ == ctx.Package() {
					return ""
				}
				return package_.Name()
			},
		)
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
					candidate.methods,
					joinWords(candidate.called),
				),
				Range: range_,
				Help: "accept an interface with only the methods the function calls",
			},
		)
	}
	return findings, nil
}

// signatureFixedElsewhere reports whether a function's parameter types are
// dictated by something other than the function: a method that implements
// a method of an interface declared in its package or a direct import, or a
// function or method the package uses as a value rather than only calling
// it, including a method value or method expression.
func signatureFixedElsewhere(ctx *TypesContext, declaration *ast.FuncDecl) bool {
	object := ctx.Info().Defs[declaration.Name].(*types.Func)
	if declaration.Recv != nil && implementsKnownInterfaceMethod(ctx.Package(), object) {
		return true
	}
	return functionValues(ctx)[object]
}

// implementsKnownInterfaceMethod reports whether the method's receiver type
// implements an interface, declared at the top level of the method's
// package or exported by one of its direct imports, that has a method of
// the same name. An import's unexported interfaces are not the importer's
// to satisfy, and a package loaded from export data does not have them.
func implementsKnownInterfaceMethod(package_ *types.Package, method *types.Func) bool {
	receiver := method.Signature().Recv().Type()
	if pointer, ok := receiver.(*types.Pointer); ok {
		receiver = pointer.Elem()
	}
	pointer := types.NewPointer(receiver)
	for _, scope := range append([]*types.Package{package_}, package_.Imports()...) {
		for _, name := range scope.Scope().Names() {
			if scope != package_ && !token.IsExported(name) {
				continue
			}
			typeName, ok := scope.Scope().Lookup(name).(*types.TypeName)
			if !ok {
				continue
			}
			interface_, ok := typeName.Type().Underlying().(*types.Interface)
			if !ok {
				continue
			}
			declares := false
			for candidate := range interface_.Methods() {
				declares = declares || candidate.Name() == method.Name()
			}
			if declares && types.Implements(pointer, interface_) {
				return true
			}
		}
	}
	return false
}

// functionValues returns the functions and methods that some file of the
// package refers to other than as the function of a call, such as a
// handler registered by name, a method value, or a method expression.
func functionValues(ctx *TypesContext) map[*types.Func]bool {
	info := ctx.Info()
	build := func(files []*ast.File) map[*types.Func]bool {
		called := make(map[*ast.Ident]bool)
		values := make(map[*types.Func]bool)
		for _, file := range files {
			ast.Inspect(
				file,
				func(node ast.Node) bool {
					if call, ok := node.(*ast.CallExpr); ok {
						function := ast.Unparen(call.Fun)
						for {
							switch index := function.(type) {
							case *ast.IndexExpr:
								function = ast.Unparen(index.X)
								continue
							case *ast.IndexListExpr:
								function = ast.Unparen(index.X)
								continue
							}
							break
						}
						switch callee := function.(type) {
						case *ast.Ident:
							called[callee] = true
						case *ast.SelectorExpr:
							called[callee.Sel] = true
						}
					}
					return true
				},
			)
		}
		for _, file := range files {
			ast.Inspect(
				file,
				func(node ast.Node) bool {
					identifier, ok := node.(*ast.Ident)
					if !ok || called[identifier] {
						return true
					}
					if function, ok := info.Uses[identifier].(*types.Func); ok {
						values[function.Origin()] = true
					}
					return true
				},
			)
		}
		return values
	}
	syntax := ctx.PackageSyntax()
	if syntax == nil {
		return build([]*ast.File{ctx.Syntax()})
	}
	return syntax.memoized(
		broadInterfaceParameterID + "/values",
		func() any {
			files := make([]*ast.File, 0, syntax.Len())
			for index := range syntax.Len() {
				files = append(files, syntax.At(index))
			}
			return build(files)
		},
	).(map[*types.Func]bool)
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
