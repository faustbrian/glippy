package rules

import (
	"go/ast"
	"go/types"
	"testing"
)

func TestSortedInLoopNeedsAStatementMentioningTheSink(t *testing.T) {
	t.Parallel()

	sink := sinkPath{root: types.NewVar(0, nil, "tags", types.NewSlice(types.Typ[types.Byte]))}
	statement := &ast.RangeStmt{Body: &ast.BlockStmt{List: []ast.Stmt{&ast.EmptyStmt{}}}}
	if sortedInLoop(&types.Info{}, statement, sink) {
		t.Error("a body that never mentions the sink sorts it")
	}
}
