package rules_test

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

func TestCriticalSpinSortRulesReportRangeErrors(t *testing.T) {
	t.Parallel()

	input := "package sample\n\nimport (\n\t\"sort\"\n\t\"sync\"\n)\n\n" +
		"func run(mu *sync.Mutex, names []string) {\n\tmu.Lock()\n\tmu.Unlock()\n\tfor {\n\t}\n\tnames = sort.StringSlice(names)\n}\n"
	fileSet := token.NewFileSet()
	syntax, err := parser.ParseFile(fileSet, "sample.go", input, 0)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{
		Types: make(map[ast.Expr]types.TypeAndValue),
		Defs: make(map[*ast.Ident]types.Object),
		Uses: make(map[*ast.Ident]types.Object),
	}
	config := types.Config{Importer: importer.ForCompiler(fileSet, "source", nil)}
	package_, err := config.Check("sample", fileSet, []*ast.File{syntax}, info)
	if err != nil {
		t.Fatal(err)
	}
	// The context's source has another path, so every range fails to map.
	other, err := source.Load("other.go", []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	ctx := rules.NewTypesContext(
		other,
		syntax,
		fileSet,
		"sample",
		package_,
		info,
		false,
		rules.OptionSet{},
		nil,
	)
	body := syntax.Decls[1].(*ast.FuncDecl).Body
	tests := []struct {
		rule rules.Rule
		node ast.Node
	}{
		{rules.NewEmptyCriticalSectionRule(), body},
		{rules.NewEmptySpinLoopRule(), body.List[2]},
		{rules.NewIneffectiveSortConversionRule(), body.List[3]},
	}
	for _, test := range tests {
		findings, err := test.rule.(rules.TypesRule).RunTypes(ctx, test.node)
		if err == nil || findings != nil {
			t.Fatalf(
				"%s RunTypes(mismatched source) = %#v, %v",
				test.rule.Metadata().ID,
				findings,
				err,
			)
		}
	}
}
