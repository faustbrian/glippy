package rules

import (
	"go/ast"
	"testing"
)

func TestReceiverBaseNameRejectsOtherExpressions(t *testing.T) {
	t.Parallel()

	if name := receiverBaseName(&ast.ArrayType{Elt: ast.NewIdent("T")}); name != "" {
		t.Fatalf("receiverBaseName(array) = %q", name)
	}
}
