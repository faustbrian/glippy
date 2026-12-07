package rules

import (
	"go/ast"
	"go/types"
	"testing"
)

// TestAssignsObjectSeesRangeAssignments covers range key and value targets,
// which the control-flow graph never passes as a whole statement.
func TestAssignsObjectSeesRangeAssignments(t *testing.T) {
	t.Parallel()

	key := ast.NewIdent("key")
	value := ast.NewIdent("value")
	variable := types.NewVar(0, nil, "value", types.Typ[types.Int])
	info := &types.Info{Uses: map[*ast.Ident]types.Object{value: variable}}
	loop := &ast.RangeStmt{
		Key: key,
		Value: value,
		X: ast.NewIdent("items"),
		Body: &ast.BlockStmt{},
	}
	if !assignsObject(info, loop, variable) {
		t.Fatal("assignsObject(range value) = false")
	}
	if assignsObject(
		info,
		&ast.RangeStmt{X: ast.NewIdent("items"), Body: &ast.BlockStmt{}},
		variable,
	) {
		t.Fatal("assignsObject(range without targets) = true")
	}
}
