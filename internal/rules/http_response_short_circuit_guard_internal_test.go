package rules

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"testing"
)

// shortCircuitGuardSource declares Response in a package at the net/http
// path, so its Body field is the response body. Each statement in use
// assigns one operator whose left operand may guard the right.
const shortCircuitGuardSource = `package http

type Response struct{ Body interface{ Close() error } }

func use(resp, other *Response, flag bool) {
	_ = resp != nil && flag
	_ = resp == nil || flag
	_ = nil != resp && flag
	_ = !(resp == nil) && flag
	_ = resp != nil && resp.Body != nil && flag
	_ = resp == nil || resp.Body == nil || flag
	_ = resp.Body != nil && flag
	_ = nil == resp.Body || flag
	_ = !(resp.Body == nil) && flag
	_ = resp == nil && flag
	_ = resp != nil || flag
	_ = !(resp != nil) && flag
	_ = flag && resp != nil && flag
	_ = other != nil && flag
	_ = resp != nil == flag
}
`

// TestHTTPResponseShortCircuitGuardProvesNilWhenSkipping checks that a
// left operand guards the right one exactly when the value that skips
// the right operand, false for && and true for ||, proves the response
// or its Body nil, in either operand order, chained or negated.
func TestHTTPResponseShortCircuitGuardProvesNilWhenSkipping(t *testing.T) {
	t.Parallel()

	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(fileSet, "http.go", shortCircuitGuardSource, 0)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{
		Types: map[ast.Expr]types.TypeAndValue{},
		Defs: map[*ast.Ident]types.Object{},
		Uses: map[*ast.Ident]types.Object{},
		Selections: map[*ast.SelectorExpr]*types.Selection{},
	}
	if _, err := (&types.Config{}).Check("net/http", fileSet, []*ast.File{file}, info);
		err != nil {
		t.Fatal(err)
	}
	use := file.Decls[len(file.Decls) - 1].(*ast.FuncDecl)
	response := info.Defs[use.Type.Params.List[0].Names[0]]
	want := []bool{
		true, // resp != nil &&
		true, // resp == nil ||
		true, // nil != resp &&
		true, // !(resp == nil) &&
		true, // resp != nil && resp.Body != nil &&
		true, // resp == nil || resp.Body == nil ||
		true, // resp.Body != nil &&
		true, // nil == resp.Body ||
		true, // !(resp.Body == nil) &&
		false, // resp == nil && skips when resp may be set.
		false, // resp != nil || skips when resp is set.
		false, // !(resp != nil) && skips when resp is set.
		false, // flag && resp != nil && skips on flag alone.
		false, // other != nil && guards another response.
		false, // == is not a short-circuit operator.
	}
	statements := use.Body.List
	if len(statements) != len(want) {
		t.Fatalf("statements = %d, want %d", len(statements), len(want))
	}
	for index, statement := range statements {
		binary := statement.(*ast.AssignStmt).Rhs[0].(*ast.BinaryExpr)
		if got := HTTPResponseShortCircuitGuard(info, binary, response);
			got != want[index] {
			t.Errorf("statement %d guard = %t, want %t", index, got, want[index])
		}
	}
}
