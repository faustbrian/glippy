package rules

import (
	"fmt"
	"go/ast"
	"go/types"
)

const methodOnlyTypeParameterID = "method-only-type-parameter"

type methodOnlyTypeParameterRule struct{}

// NewMethodOnlyTypeParameterRule constructs the rule for type parameters
// that only serve to call methods of their constraint.
func NewMethodOnlyTypeParameterRule() Rule {
	return methodOnlyTypeParameterRule{}
}

func (methodOnlyTypeParameterRule) Metadata() Metadata {
	return Metadata{
		ID: methodOnlyTypeParameterID,
		Summary: "detects type parameters used only to call methods of their constraint",
		Documentation: "When To Use Generics, from the Go team, says not to replace an interface type with a type parameter: if a function only calls methods on a value, an ordinary interface parameter does the same job, reads more simply, and lets callers pass any implementation without instantiating anything. The rule reports a type parameter of a function, not a method, whose constraint is described by its methods alone, with at least one method, when the type parameter appears only as the type of whole parameters and the body uses those parameters only as receivers of method calls. A type parameter that appears in a result, in a composite type such as []T, in the body, or in another constraint does something an interface cannot, and is not reported. Generic code can still avoid an allocation the interface would cost, so this is a restriction rule.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl},
		Categories: []Category{CategoryStyle, CategoryMaintainability},
		KnownLimitations: []string{
			"Callers that instantiate the function explicitly, as `describe[T](value)`, must change when it stops being generic.",
			"A method value such as value.String, an assignment to the parameter, and passing it to another function all count as uses an interface may not preserve, so they keep the type parameter unreported.",
			"Type parameters of generic types and their methods are not checked.",
			"No fix is offered because the signature change reaches every caller.",
		},
		Examples: []Example{
			{
				Title: "Take the interface",
				Incorrect: "func describe[T fmt.Stringer](value T) string {\n\treturn value.String()\n}",
				Correct: "func describe(value fmt.Stringer) string {\n\treturn value.String()\n}",
			},
		},
	}
}

func (methodOnlyTypeParameterRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	declaration, ok := node.(*ast.FuncDecl)
	if !ok || ctx == nil || ctx.Info() == nil || ctx.File() == nil {
		return nil, fmt.Errorf(
			"%s requires a function declaration and type information",
			methodOnlyTypeParameterID,
		)
	}
	if declaration.Recv != nil ||
		declaration.Type.TypeParams == nil ||
		declaration.Body == nil {
		return nil, nil
	}
	findings := make([]Finding, 0)
	for _, field := range declaration.Type.TypeParams.List {
		for _, name := range field.Names {
			object, ok := ctx.Info().Defs[name].(*types.TypeName)
			if !ok ||
				!methodOnlyConstraint(object) ||
				!onlyMethodCalls(ctx.Info(), declaration, object) {
				continue
			}
			nameRange, err := ctx.Range(name)
			if err != nil {
				return nil, err
			}
			constraint := types.ExprString(field.Type)
			findings = append(
				findings,
				Finding{
					MessageKey: methodOnlyTypeParameterID,
					Message: fmt.Sprintf(
						"type parameter %s is only used to call methods of %s; use %s as the parameter type instead",
						name.Name,
						constraint,
						constraint,
					),
					Range: nameRange,
					Help: "drop the type parameter and declare the parameters with the constraint's interface type",
				},
			)
		}
	}
	return findings, nil
}

// methodOnlyConstraint reports whether a type parameter's constraint is a
// non-empty interface described by its methods alone.
func methodOnlyConstraint(object *types.TypeName) bool {
	// A type parameter's underlying type is its constraint's interface.
	constraint, ok := object.Type().Underlying().(*types.Interface)
	return ok && constraint.IsMethodSet() && constraint.NumMethods() > 0
}

// onlyMethodCalls reports whether a type parameter appears only as the
// whole type of parameters, and those parameters are used only as receivers
// of method calls, at least once.
func onlyMethodCalls(info *types.Info, declaration *ast.FuncDecl, parameter *types.TypeName) bool {
	direct := make(map[*ast.Ident]bool)
	values := make(map[types.Object]bool)
	for _, field := range declaration.Type.Params.List {
		identifier, ok := field.Type.(*ast.Ident)
		if !ok || info.Uses[identifier] != parameter {
			continue
		}
		direct[identifier] = true
		for _, name := range field.Names {
			values[info.Defs[name]] = true
		}
	}
	receivers := make(map[*ast.Ident]bool)
	ast.Inspect(
		declaration.Body,
		func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			selector, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if receiver, ok := selector.X.(*ast.Ident);
				ok && values[info.Uses[receiver]] {
				receivers[receiver] = true
			}
			return true
		},
	)
	clean := len(receivers) > 0
	ast.Inspect(
		declaration,
		func(node ast.Node) bool {
			identifier, ok := node.(*ast.Ident)
			if !ok {
				return clean
			}
			used := info.Uses[identifier]
			if used == parameter && !direct[identifier] ||
				values[used] && !receivers[identifier] {
				clean = false
			}
			return clean
		},
	)
	return clean
}
