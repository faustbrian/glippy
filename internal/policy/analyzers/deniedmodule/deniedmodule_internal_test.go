package deniedmodule

import (
	"go/ast"
	"go/token"
	"go/types"
	"testing"

	"golang.org/x/tools/go/analysis"
)

// TestReportImportSkipsUnresolvedImports covers imports without a package
// name, such as cgo's import "C", which name no package to follow.
func TestReportImportSkipsUnresolvedImports(t *testing.T) {
	t.Parallel()

	reported := 0
	pass := &analysis.Pass{
		TypesInfo: &types.Info{},
		Report: func(analysis.Diagnostic) {
			reported++
		},
	}
	spec := &ast.ImportSpec{Path: &ast.BasicLit{Kind: token.STRING, Value: `"C"`}}
	reportImport(pass, []deniedModule{{path: "C", reason: "reason"}}, spec)
	if reported != 0 {
		t.Fatalf("reportImport reported %d diagnostics", reported)
	}
}
