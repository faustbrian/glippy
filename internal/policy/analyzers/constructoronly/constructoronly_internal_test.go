package constructoronly

import (
	"go/ast"
	"go/types"
	"testing"
)

func TestParameterTypeIgnoresArgumentsBeyondTheSignature(t *testing.T) {
	t.Parallel()

	signature := types.NewSignatureType(nil, nil, nil, nil, nil, false)
	if got := parameterType(signature, 0, &ast.CallExpr{}); got != nil {
		t.Fatalf("parameterType() = %v, want nil", got)
	}
}
