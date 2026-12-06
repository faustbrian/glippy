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

// execMismatchedTypesContext type-checks input as sample.go with the
// standard library and binds the context to a source file with another
// path, so every range fails to map.
func execMismatchedTypesContext(t *testing.T, input string) (*rules.TypesContext, *ast.File) {
	t.Helper()
	fileSet := token.NewFileSet()
	syntax, err := parser.ParseFile(fileSet, "sample.go", input, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{
		Types: make(map[ast.Expr]types.TypeAndValue),
		Defs: make(map[*ast.Ident]types.Object),
		Uses: make(map[*ast.Ident]types.Object),
		Selections: make(map[*ast.SelectorExpr]*types.Selection),
	}
	config := &types.Config{Importer: importer.ForCompiler(fileSet, "source", nil)}
	package_, err := config.Check("sample", fileSet, []*ast.File{syntax}, info)
	if err != nil {
		t.Fatal(err)
	}
	other, err := source.Load("other.go", []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	return rules.NewTypesContext(
		other,
		syntax,
		fileSet,
		"sample",
		package_,
		info,
		false,
		rules.OptionSet{},
		nil,
	), syntax
}

func TestExecOutputAfterRedirectReportsContextErrors(t *testing.T) {
	t.Parallel()

	rule := rules.NewExecOutputAfterRedirectRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil) = %#v, %v", findings, err)
	}
	ctx, syntax := execMismatchedTypesContext(
		t,
		"package sample\n\nimport (\n\t\"os\"\n\t\"os/exec\"\n)\n\nfunc run() ([]byte, error) {\n\tcommand := exec.Command(\"true\")\n\tcommand.Stdout = os.Stdout\n\treturn command.Output()\n}\n",
	)
	function := syntax.Decls[1].(*ast.FuncDecl)
	if findings, err := rule.RunTypes(ctx, function.Body); err == nil || findings != nil {
		t.Fatalf("RunTypes(block) = %#v, %v", findings, err)
	}
	if findings, err := rule.RunTypes(ctx, function); err == nil || findings != nil {
		t.Fatalf("RunTypes(mismatched source) = %#v, %v", findings, err)
	}
	declaration := &ast.FuncDecl{Name: ast.NewIdent("external"), Type: function.Type}
	if findings, err := rule.RunTypes(ctx, declaration); err != nil || len(findings) != 0 {
		t.Fatalf("RunTypes(no body) = %#v, %v", findings, err)
	}
}

func TestExecEnvReplacedReportsContextErrors(t *testing.T) {
	t.Parallel()

	rule := rules.NewExecEnvReplacedRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil) = %#v, %v", findings, err)
	}
	ctx, syntax := execMismatchedTypesContext(
		t,
		"package sample\n\nimport \"os/exec\"\n\nfunc run() {\n\tcommand := exec.Command(\"true\")\n\tcommand.Env = []string{\"A=1\"}\n}\n",
	)
	function := syntax.Decls[1].(*ast.FuncDecl)
	if findings, err := rule.RunTypes(ctx, function); err == nil || findings != nil {
		t.Fatalf("RunTypes(function) = %#v, %v", findings, err)
	}
	if findings, err := rule.RunTypes(ctx, function.Body.List[1]);
		err == nil || findings != nil {
		t.Fatalf("RunTypes(mismatched source) = %#v, %v", findings, err)
	}
}
