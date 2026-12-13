package rules

import (
	"go/token"
	"go/types"
	"testing"
)

// TestVariesByInstantiationFollowsConstraintShapes covers the type shapes
// that only constraints hold, which no struct field can have.
func TestVariesByInstantiationFollowsConstraintShapes(t *testing.T) {
	t.Parallel()

	name := types.NewTypeName(token.NoPos, nil, "T", nil)
	parameter := types.NewTypeParam(name, types.NewInterfaceType(nil, nil))
	// getter is interface{ Get() T }.
	getter := types.NewInterfaceType(
		[]*types.Func{
			types.NewFunc(
				token.NoPos,
				nil,
				"Get",
				types.NewSignatureType(
					nil,
					nil,
					nil,
					nil,
					types.NewTuple(
						types.NewVar(token.NoPos, nil, "", parameter),
					),
					false,
				),
			),
		},
		nil,
	)
	union := func(term types.Type) types.Type {
		return types.NewUnion([]*types.Term{types.NewTerm(false, term)})
	}
	embedding := func(embedded types.Type) types.Type {
		return types.NewInterfaceType(nil, []types.Type{embedded})
	}
	for _, test := range
		[]struct {
			type_ types.Type
			want bool
		}{
			{union(types.Typ[types.Int]), false},
			{union(parameter), true},
			{embedding(union(types.Typ[types.Int])), false},
			{embedding(getter), true},
		} {
		if got := variesByInstantiation(test.type_); got != test.want {
			t.Errorf(
				"variesByInstantiation(%s) = %t, want %t",
				test.type_,
				got,
				test.want,
			)
		}
	}
}
