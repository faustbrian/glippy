package rules_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

const discardedErrorOptionsInput = "package sample\n\nfunc fail() error { return nil }\n\nfunc run() {\n\tdefer fail()\n}\n"

// discardedErrorContext type-checks discardedErrorOptionsInput and pairs it
// with the given source path and options.
func discardedErrorContext(
	t *testing.T,
	path, contents string,
	options map[string]rules.OptionValue,
) (*rules.TypesContext, ast.Stmt) {
	t.Helper()
	fileSet := token.NewFileSet()
	syntax, err := parser.ParseFile(fileSet, "sample.go", discardedErrorOptionsInput, 0)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{
		Types: make(map[ast.Expr]types.TypeAndValue),
		Defs: make(map[*ast.Ident]types.Object),
		Uses: make(map[*ast.Ident]types.Object),
		Selections: make(map[*ast.SelectorExpr]*types.Selection),
	}
	package_, err := (&types.Config{}).Check("sample", fileSet, []*ast.File{syntax}, info)
	if err != nil {
		t.Fatal(err)
	}
	file, err := source.Load(path, []byte(contents))
	if err != nil {
		t.Fatal(err)
	}
	ctx := rules.NewTypesContext(
		file,
		syntax,
		fileSet,
		"sample",
		package_,
		info,
		false,
		rules.NewOptionSet(options),
		nil,
	)
	return ctx, syntax.Decls[1].(*ast.FuncDecl).Body.List[0]
}

func TestDiscardedErrorReportsMissingOptionsAndContext(t *testing.T) {
	t.Parallel()

	rule := rules.NewDiscardedErrorRule().(rules.TypesRule)
	if _, err := rule.RunTypes(nil, &ast.ExprStmt{});
		err == nil || !strings.Contains(err.Error(), "complete type information") {
		t.Fatalf("nil context error = %v", err)
	}
	for _, testCase := range
		[]struct {
			options map[string]rules.OptionValue
			missing string
		}{
			{nil, "include-tests"},
			{
				map[string]rules.OptionValue{
					"include-tests": rules.BooleanOption(false),
				},
				"include-defer",
			},
			{
				map[string]rules.OptionValue{
					"include-tests": rules.BooleanOption(false),
					"include-defer": rules.BooleanOption(true),
				},
				"exclude-calls",
			},
		} {
		ctx, statement := discardedErrorContext(
			t,
			"sample.go",
			discardedErrorOptionsInput,
			testCase.options,
		)
		if _, err := rule.RunTypes(ctx, statement);
			err == nil || !strings.Contains(err.Error(), testCase.missing) {
			t.Fatalf("missing %s error = %v", testCase.missing, err)
		}
	}
	ctx, _ := discardedErrorContext(
		t,
		"sample.go",
		discardedErrorOptionsInput,
		map[string]rules.OptionValue{"include-tests": rules.BooleanOption(false)},
	)
	if _, err := rule.RunTypes(ctx, &ast.BlockStmt{});
		err == nil || !strings.Contains(err.Error(), "defer or go statement") {
		t.Fatalf("unsupported node error = %v", err)
	}
}

func TestDiscardedErrorReportsRangeErrors(t *testing.T) {
	t.Parallel()

	rule := rules.NewDiscardedErrorRule().(rules.TypesRule)
	ctx, statement := discardedErrorContext(
		t,
		"other.go",
		"package other\n",
		map[string]rules.OptionValue{
			"include-tests": rules.BooleanOption(false),
			"include-defer": rules.BooleanOption(true),
			"exclude-calls": rules.StringsOption([]string{}),
		},
	)
	if findings, err := rule.RunTypes(ctx, statement); err == nil || findings != nil {
		t.Fatalf("RunTypes(mismatched source) = %#v, %v", findings, err)
	}
}
