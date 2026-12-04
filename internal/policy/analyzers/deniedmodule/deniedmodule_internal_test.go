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

func TestContainsSeparatesMajorVersionModules(t *testing.T) {
	t.Parallel()

	module := deniedModule{path: "example.com/m"}
	for packagePath, want := range
		map[string]bool{
			"example.com/m": true,
			"example.com/m/sub": true,
			"example.com/m/v1": true,
			"example.com/m/v0": true,
			"example.com/m/v": true,
			"example.com/m/v02": true,
			"example.com/m/v2x": true,
			"example.com/m/version": true,
			"example.com/m/v2": false,
			"example.com/m/v10/sub": false,
			"example.com/mx": false,
			"example.com": false,
		} {
		if got := module.contains(packagePath); got != want {
			t.Fatalf("contains(%q) = %v, want %v", packagePath, got, want)
		}
	}
}
