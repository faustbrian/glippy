package rules

import (
	"go/ast"
	"go/types"
	"testing"
)

func TestDynamicElementContainerRejectsUntypedAndNonInterfaceElements(t *testing.T) {
	t.Parallel()

	index := &ast.IndexExpr{X: ast.NewIdent("values"), Index: ast.NewIdent("key")}
	info := &types.Info{Types: map[ast.Expr]types.TypeAndValue{}}
	if container := dynamicElementContainer(info, index); container != nil {
		t.Fatalf("untyped container = %v", container)
	}
	for _, container := range
		[]types.Type{
			types.NewPointer(types.NewSlice(types.NewInterfaceType(nil, nil))),
			types.NewMap(types.Typ[types.String], types.Typ[types.Int]),
		} {
		info.Types[index.X] = types.TypeAndValue{Type: container}
		if found := dynamicElementContainer(info, index); found != nil {
			t.Fatalf("dynamicElementContainer(%v) = %v", container, found)
		}
	}
}
