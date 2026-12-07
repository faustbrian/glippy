package rules

import (
	"fmt"
	"go/ast"
	"go/types"
)

const pointerReceiverOnReferenceTypeID = "pointer-receiver-on-reference-type"

type pointerReceiverOnReferenceTypeRule struct{}

// NewPointerReceiverOnReferenceTypeRule constructs the rule for pointer
// receivers on named map, function, and channel types.
func NewPointerReceiverOnReferenceTypeRule() Rule {
	return pointerReceiverOnReferenceTypeRule{}
}

func (pointerReceiverOnReferenceTypeRule) Metadata() Metadata {
	return Metadata{
		ID: pointerReceiverOnReferenceTypeID,
		Summary: "detects pointer receivers on map, function, and channel types that never replace the value",
		Documentation: "A map, function or channel value already refers to its data, so a method can add map entries, call the function or send on the channel through a value receiver. Code Review Comments and the Google style guide say not to use a pointer receiver for these types: it adds an indirection, a nil receiver to guard against, and makes callers take an address. A pointer receiver is needed only when the method replaces the whole value, as an UnmarshalJSON that allocates the map or a Reset that sets it to nil does. The rule reports a method whose receiver is a pointer to a named type whose underlying type is a map, function or channel, when the body never assigns through the receiver, as `*m = value`. It is a restriction rule because the receiver kind also decides which method sets include the method.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl},
		Categories: []Category{CategoryStyle},
		KnownLimitations: []string{
			"A method that passes the receiver pointer to code that replaces the value is reported and needs a reasoned suppression.",
			"Each method is judged alone, so a type that keeps all its methods on pointer receivers for consistency, because one of them replaces the value, needs a suppression on the others.",
			"No fix is offered because every use of the receiver in the body changes.",
		},
		Examples: []Example{
			{
				Title: "Use a value receiver for a map type",
				Incorrect: "func (s *Set) Has(key string) bool {\n\treturn (*s)[key]\n}",
				Correct: "func (s Set) Has(key string) bool {\n\treturn s[key]\n}",
			},
		},
	}
}

func (pointerReceiverOnReferenceTypeRule) RunTypes(
	ctx *TypesContext,
	node ast.Node,
) ([]Finding, error) {
	declaration, ok := node.(*ast.FuncDecl)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"%s requires a function declaration and type information",
			pointerReceiverOnReferenceTypeID,
		)
	}
	if declaration.Recv == nil || len(declaration.Recv.List) != 1 {
		return nil, nil
	}
	field := declaration.Recv.List[0]
	pointer, ok := types.Unalias(ctx.Info().TypeOf(field.Type)).(*types.Pointer)
	if !ok {
		return nil, nil
	}
	kind := ""
	switch pointer.Elem().Underlying().(type) {
	case *types.Map:
		kind = "map"
	case *types.Signature:
		kind = "function"
	case *types.Chan:
		kind = "channel"
	default:
		return nil, nil
	}
	if len(field.Names) == 1 &&
		writtenThroughParameters(
			ctx.Info(),
			declaration.Body,
		)[ctx.Info().Defs[field.Names[0]]] {
		return nil, nil
	}
	range_, err := ctx.Range(field.Type)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: pointerReceiverOnReferenceTypeID,
			Message: fmt.Sprintf(
				"method %s has a pointer receiver on %s, a %s type",
				declaration.Name.Name,
				receiverBaseName(field.Type),
				kind,
			),
			Range: range_,
			Help: "use a value receiver; the " +
				kind +
				" value already refers to its data",
		},
	}, nil
}
