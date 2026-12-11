package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
)

const stringPointerParameterID = "string-pointer-parameter"

type stringPointerParameterRule struct{}

// NewStringPointerParameterRule constructs the rule for *string parameters
// the function only reads through.
func NewStringPointerParameterRule() Rule {
	return stringPointerParameterRule{}
}

func (stringPointerParameterRule) Metadata() Metadata {
	return Metadata{
		ID: stringPointerParameterID,
		Summary: "detects *string parameters that the function never assigns through",
		Documentation: "A Go string is a small, immutable header, so passing a pointer to one saves nothing and adds a nil case every caller and the callee must handle. Code Review Comments and the Google style guide say not to pass pointers to strings to save bytes. A *string parameter is still a common way to say that a value is optional, which is why this is a restriction rule rather than a style rule: a codebase that wants optional values spelled differently, with a separate presence flag or a dedicated option type, enables it. The rule reports a parameter of type *string in a function or method declaration when the body never assigns through it, as `*name = value` or `*name += value` would for an out-parameter.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl},
		Categories: []Category{CategoryStyle},
		KnownLimitations: []string{
			"Only the predeclared string type is checked; a pointer to a named string type, a double pointer and pointers to other basic types are not reported.",
			"Parameters of function literals are not checked, because their signature is usually fixed by the callback they implement.",
			"A pointer the callee passes on to code that writes through it is reported; such an out-parameter needs a reasoned suppression.",
			"A method whose receiver type implements an interface, from its package or a package it imports, that declares a method of the same name is not reported, because the interface fixes the signature.",
			"No fix is offered because every caller must change too.",
		},
		Examples: []Example{
			{
				Title: "Pass the string by value",
				Incorrect: "func greet(name *string) string {\n\treturn \"hello \" + *name\n}",
				Correct: "func greet(name string) string {\n\treturn \"hello \" + name\n}",
			},
		},
	}
}

func (stringPointerParameterRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	declaration, ok := node.(*ast.FuncDecl)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"%s requires a function declaration and type information",
			stringPointerParameterID,
		)
	}
	findings := make([]Finding, 0)
	if declaration.Recv != nil && methodDeclaredByInterface(ctx, declaration) {
		return findings, nil
	}
	written := writtenThroughParameters(ctx.Info(), declaration.Body)
	for _, field := range declaration.Type.Params.List {
		if !isStringPointer(ctx.Info().TypeOf(field.Type)) {
			continue
		}
		for _, name := range field.Names {
			if name.Name == "_" || written[ctx.Info().Defs[name]] {
				continue
			}
			range_, err := ctx.Range(name)
			if err != nil {
				return nil, err
			}
			findings = append(
				findings,
				Finding{
					MessageKey: stringPointerParameterID,
					Message: fmt.Sprintf(
						"parameter %s is a *string; pass the string by value",
						name.Name,
					),
					Range: range_,
					Help: "take a string, and model an optional value with a presence flag or an option type",
				},
			)
		}
	}
	return findings, nil
}

// isStringPointer reports whether a type is exactly *string.
func isStringPointer(type_ types.Type) bool {
	pointer, ok := types.Unalias(type_).(*types.Pointer)
	if !ok {
		return false
	}
	basic, ok := types.Unalias(pointer.Elem()).(*types.Basic)
	return ok && basic.Kind() == types.String
}

// writtenThroughParameters returns the variables a body assigns through, as
// in *name = value.
func writtenThroughParameters(info *types.Info, body *ast.BlockStmt) map[types.Object]bool {
	written := make(map[types.Object]bool)
	if body == nil {
		return written
	}
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			assignment, ok := node.(*ast.AssignStmt)
			if !ok || assignment.Tok == token.DEFINE {
				return true
			}
			for _, target := range assignment.Lhs {
				star, ok := ast.Unparen(target).(*ast.StarExpr)
				if !ok {
					continue
				}
				if identifier, ok := ast.Unparen(star.X).(*ast.Ident); ok {
					written[info.Uses[identifier]] = true
				}
			}
			return true
		},
	)
	return written
}

// methodDeclaredByInterface reports whether the method's receiver type, or a
// pointer to it, implements an interface of its package or of a package it
// imports that declares a method of the same name, so the interface fixes
// the method's signature.
func methodDeclaredByInterface(ctx *TypesContext, method *ast.FuncDecl) bool {
	// A method name always defines a function.
	function := ctx.Info().Defs[method.Name].(*types.Func)
	receiver := function.Signature().Recv().Type()
	if _, pointer := receiver.(*types.Pointer); !pointer {
		receiver = types.NewPointer(receiver)
	}
	scopes := []*types.Scope{ctx.Package().Scope()}
	for _, imported := range ctx.Package().Imports() {
		scopes = append(scopes, imported.Scope())
	}
	for index, scope := range scopes {
		for _, name := range scope.Names() {
			// An import's unexported interfaces are not the importer's to
			// satisfy, and a package loaded from export data lacks them.
			if index > 0 && !token.IsExported(name) {
				continue
			}
			typeName, ok := scope.Lookup(name).(*types.TypeName)
			if !ok {
				continue
			}
			candidate, ok := typeName.Type().Underlying().(*types.Interface)
			if !ok {
				continue
			}
			object, _, _ := types.LookupFieldOrMethod(
				candidate,
				false,
				function.Pkg(),
				method.Name.Name,
			)
			if object != nil && types.Implements(receiver, candidate) {
				return true
			}
		}
	}
	return false
}
