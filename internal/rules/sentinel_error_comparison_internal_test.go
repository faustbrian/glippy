package rules

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"testing"
)

func TestSentinelErrorComparisonRequiresTheNonSentinelOption(t *testing.T) {
	t.Parallel()

	_, err := sentinelErrorComparisonRule{}.RunTypes(
		&TypesContext{info: &types.Info{}},
		&ast.File{},
	)
	if err == nil ||
		err.Error() !=
			"sentinel-error-comparison requires the report-non-sentinel-comparisons option" {
		t.Fatalf("missing option error = %v", err)
	}
}

func TestErrorComparisonScopeReturnsRangeFailures(t *testing.T) {
	t.Parallel()

	const source = `package sample

func compare(err, last error) int {
	_ = err == last
	switch err {
	case last:
		return 1
	}
	return 0
}
`
	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(fileSet, "sample.go", source, 0)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{
		Types: make(map[ast.Expr]types.TypeAndValue),
		Defs: make(map[*ast.Ident]types.Object),
		Uses: make(map[*ast.Ident]types.Object),
	}
	if _, err := (&types.Config{}).Check("sample", fileSet, []*ast.File{file}, info);
		err != nil {
		t.Fatal(err)
	}
	body := file.Decls[0].(*ast.FuncDecl).Body
	scope := errorComparisonScope{
		ctx: &TypesContext{info: info},
		body: body,
		reportNonSentinel: true,
		freshLocals: map[types.Object]bool{},
	}
	comparison := body.List[0].(*ast.AssignStmt).Rhs[0].(*ast.BinaryExpr)
	if _, err := scope.binaryFindings(comparison); err == nil {
		t.Fatal("comparison range failure was not returned")
	}
	if _, err := scope.switchFindings(body.List[1].(*ast.SwitchStmt)); err == nil {
		t.Fatal("switch case range failure was not returned")
	}
}
