package rules

import (
	"fmt"
	"go/ast"
	"go/types"
)

type contextNotFirstParameterRule struct{}

// NewContextNotFirstParameterRule constructs the rule for context.Context
// parameters that are not the first parameter.
func NewContextNotFirstParameterRule() Rule {
	return contextNotFirstParameterRule{}
}

func (contextNotFirstParameterRule) Metadata() Metadata {
	return Metadata{
		ID: "context-not-first-parameter",
		Summary: "detects context.Context parameters that are not the first parameter",
		Documentation: "Go code passes a context.Context as the first parameter, conventionally named ctx, so readers and tools find the cancellation and deadline scope of a call in one place. Code Review Comments, the Go blog's context post, the Google style guide, and Peter Bourgon all state the convention. A context later in the list hides that the call is cancellable and makes signatures inconsistent across a package.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncType},
		Categories: []Category{CategoryStyle},
		KnownLimitations: []string{
			"A context after a first parameter from the testing package, such as *testing.T or testing.TB, is not reported, because test helpers put the testing value first.",
			"A function whose first parameter is already a context.Context is not reported for a second context parameter.",
			"A variadic ...context.Context parameter is not reported, and a first parameter whose type is a type parameter constrained to a testing type does not count as a testing value.",
			"Every function type is checked on its own, so a function type nested in a parameter, result, or field, such as a callback parameter func(string, context.Context), is reported separately from the function that declares it.",
			"Signatures fixed by another package, such as a method that must satisfy a third-party interface, are reported like any other and need a reasoned suppression.",
			"No fix is offered because reordering parameters changes every caller.",
		},
		Examples: []Example{
			{
				Title: "Take the context first",
				Incorrect: "func Fetch(id string, ctx context.Context) (Item, error)",
				Correct: "func Fetch(ctx context.Context, id string) (Item, error)",
			},
		},
	}
}

func (contextNotFirstParameterRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("context-not-first-parameter requires type information")
	}
	function, _ := node.(*ast.FuncType)
	if function == nil {
		return nil, fmt.Errorf("context-not-first-parameter requires a function type")
	}
	if function.Params == nil || len(function.Params.List) == 0 {
		return nil, nil
	}
	info := ctx.Info()
	first := info.TypeOf(function.Params.List[0].Type)
	if first == nil || isStandardContext(first) || testingPackageType(first) {
		return nil, nil
	}
	position := 0
	for _, field := range function.Params.List {
		names := max(len(field.Names), 1)
		if position > 0 && isStandardContext(info.TypeOf(field.Type)) {
			var reported ast.Node = field.Type
			name := "context.Context"
			if len(field.Names) > 0 {
				reported = field.Names[0]
				name = field.Names[0].Name
			}
			range_, err := ctx.Range(reported)
			if err != nil {
				return nil, err
			}
			return []Finding{
				{
					MessageKey: "context-not-first-parameter",
					Message: fmt.Sprintf(
						"context parameter %s is parameter %d; context.Context should come first",
						name,
						position + 1,
					),
					Range: range_,
					Help: "move the context.Context parameter to the front of the parameter list",
				},
			}, nil
		}
		position += names
	}
	return nil, nil
}

// testingPackageType reports whether the type, or the type it points to, is
// declared by the standard testing package, such as *testing.T or
// testing.TB.
func testingPackageType(type_ types.Type) bool {
	type_ = types.Unalias(type_)
	if pointer, isPointer := type_.(*types.Pointer); isPointer {
		type_ = pointer.Elem()
	}
	named, _ := types.Unalias(type_).(*types.Named)
	return named != nil && named.Obj().Pkg() != nil && named.Obj().Pkg().Path() == "testing"
}
