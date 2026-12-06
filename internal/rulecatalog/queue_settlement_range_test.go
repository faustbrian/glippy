package rulecatalog_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

type packageImporter map[string]*types.Package

func (packages packageImporter) Import(path string) (*types.Package, error) {
	return packages[path], nil
}

func TestUnconditionalMessageAckReportsRangeFailures(t *testing.T) {
	t.Parallel()

	fileSet := token.NewFileSet()
	jobFile, err := parser.ParseFile(
		fileSet,
		"job.go",
		"package job\n\ntype Message struct{}\n\nfunc (*Message) Ack() error { return nil }\n",
		0,
	)
	if err != nil {
		t.Fatal(err)
	}
	job, err := (&types.Config{}).Check(
		"github.com/faustbrian/go-queue/v2/job",
		fileSet,
		[]*ast.File{jobFile},
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	input := "package p\n\nimport \"github.com/faustbrian/go-queue/v2/job\"\n\n" +
		"func f(m *job.Message) {\n\tdefer m.Ack()\n}\n"
	file, err := parser.ParseFile(fileSet, "a.go", input, 0)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{
		Types: make(map[ast.Expr]types.TypeAndValue),
		Defs: make(map[*ast.Ident]types.Object),
		Uses: make(map[*ast.Ident]types.Object),
	}
	package_, err := (&types.Config{
		Importer: packageImporter{"github.com/faustbrian/go-queue/v2/job": job},
	}).Check("example.com/p", fileSet, []*ast.File{file}, info)
	if err != nil {
		t.Fatal(err)
	}
	var statement *ast.DeferStmt
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			if found, ok := node.(*ast.DeferStmt); ok {
				statement = found
			}
			return true
		},
	)
	// A context whose source file is another path cannot map the statement.
	loaded, err := source.Load("b.go", []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	context := rules.NewTypesContext(
		loaded,
		file,
		fileSet,
		"example.com/p",
		package_,
		info,
		false,
		rules.OptionSet{},
		nil,
	)
	rule := rules.NewUnconditionalMessageAckRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(context, statement); err == nil {
		t.Fatalf("RunTypes() = %#v, want a range error", findings)
	}
}
