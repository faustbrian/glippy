package rules_test

import (
	"go/ast"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
	"golang.org/x/tools/go/cfg"
)

func TestSQLTransactionNotCommittedReportsContextSignatureAndRangeErrors(t *testing.T) {
	t.Parallel()

	rule := rules.NewSQLTransactionNotCommittedRule().(rules.ControlFlowRule)
	if findings, err := rule.RunControlFlow(nil); err == nil || findings != nil {
		t.Fatalf("RunControlFlow(nil context) = %#v, %v", findings, err)
	}
	ctx, syntax := stubbedMismatchedTypesContext(
		t,
		map[string]string{
			"database/sql": "package sql\n\ntype DB struct{}\n\ntype Tx struct{}\n\nfunc (*DB) Begin() (*Tx, error) { return nil, nil }\n\nfunc (*Tx) Commit() error { return nil }\n",
		},
		"package sample\n\nimport \"database/sql\"\n\nfunc run(db *sql.DB) error {\n\ttx, err := db.Begin()\n\tif err != nil {\n\t\treturn err\n\t}\n\ttx.Commit()\n\treturn nil\n}\n",
	)
	function := syntax.Decls[1].(*ast.FuncDecl)
	graph := cfg.New(
		function.Body,
		func(*ast.CallExpr) bool {
			return true
		},
	)
	for name, owner := range
		map[string]ast.Node{
			"mismatched source": function,
			"missing signature": &ast.FuncDecl{Name: ast.NewIdent("missing")},
		} {
		flow := rules.NewControlFlowContext(
			ctx,
			owner,
			function.Body,
			graph,
			nil,
			nil,
			nil,
			nil,
			nil,
		)
		if findings, err := rule.RunControlFlow(flow); err == nil || findings != nil {
			t.Fatalf("RunControlFlow(%s) = %#v, %v", name, findings, err)
		}
	}
}
