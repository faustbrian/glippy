package rules

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"testing"
)

const errorFormatRulesSource = `package sample

import (
	"errors"
	"fmt"
	"log"
)

type user struct{}

func find() (*user, error) {
	if true {
		return nil, nil
	}
	return nil, nil
}

func cases(err error, name string) {
	_ = fmt.Errorf("open %w at %s", err, name)
	_ = fmt.Errorf("failed to open: %w", err)
	_ = fmt.Errorf("%w; %w", err, errors.New("x"))
	log.Printf("open \"%s\"", name)
}
`

// TestErrorFormatRulesReturnRangeErrors checks that each rule returns the
// error of a source range it cannot resolve, using a context without a
// source file, and that nil-nil-return builds its function values from the
// file alone when the context has no package syntax.
func TestErrorFormatRulesReturnRangeErrors(t *testing.T) {
	t.Parallel()

	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(fileSet, "sample.go", errorFormatRulesSource, 0)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{
		Types: make(map[ast.Expr]types.TypeAndValue),
		Defs: make(map[*ast.Ident]types.Object),
		Uses: make(map[*ast.Ident]types.Object),
	}
	config := &types.Config{Importer: importer.ForCompiler(fileSet, "source", nil)}
	if _, err := config.Check("sample", fileSet, []*ast.File{file}, info); err != nil {
		t.Fatal(err)
	}
	ctx := &TypesContext{info: info, syntax: file, fileSet: fileSet}
	find := file.Decls[2].(*ast.FuncDecl)
	if _, err := (nilNilReturnRule{}).RunTypes(ctx, find); err == nil {
		t.Fatal("nil-nil-return ignored a range error")
	}
	body := file.Decls[3].(*ast.FuncDecl).Body.List
	call := func(index int) *ast.CallExpr {
		switch statement := body[index].(type) {
		case *ast.AssignStmt:
			return statement.Rhs[0].(*ast.CallExpr)
		default:
			return statement.(*ast.ExprStmt).X.(*ast.CallExpr)
		}
	}
	checks := []struct {
		rule TypesRule
		call *ast.CallExpr
	}{
		{wrapVerbPositionRule{}, call(0)},
		{failurePrefixInWrapRule{}, call(1)},
		{separatorJoinedErrorsRule{}, call(2)},
		{handQuotedStringVerbRule{}, call(3)},
	}
	for _, check := range checks {
		if _, err := check.rule.RunTypes(ctx, check.call); err == nil {
			t.Fatalf("%s ignored a range error", check.rule.Metadata().ID)
		}
	}
}
