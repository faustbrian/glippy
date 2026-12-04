package rules_test

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

const selectRuleSource = `package sample

import "time"

func run(ch chan int, d time.Duration) {
	select {
	case v := <-ch:
		_ = v
	}
	select {
	case <-time.After(d):
		_ = d
	}
	for {
		select {
		case <-ch:
		}
	}
}
`

func TestSelectRulesReturnSourceRangeErrors(t *testing.T) {
	t.Parallel()

	single := rules.NewSingleCaseSelectRule().(rules.TypesRule)
	sleep := rules.NewElaborateSleepRule().(rules.TypesRule)
	firstSelect := strings.Index(selectRuleSource, "select")
	secondSelect := strings.Index(selectRuleSource, "select {\n\tcase <-time")
	loop := strings.Index(selectRuleSource, "for {")
	cases := []struct {
		name string
		rule rules.TypesRule
		length int
	}{
		{"single keyword", single, firstSelect + 2},
		{"single communication", single, firstSelect + len("select {\n\tcase v := ")},
		{"single body", single, strings.Index(selectRuleSource, "_ = v")},
		{
			"single statement",
			single,
			strings.Index(selectRuleSource, "}\n\tselect {\n\tcase <-time"),
		},
		{"range loop keyword", single, loop + 1},
		{"sleep keyword", sleep, secondSelect + 2},
		{"sleep argument", sleep, strings.Index(selectRuleSource, "d):")},
	}
	for _, test := range cases {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()

				ctx, body := truncatedSelectContext(t, test.length)
				findings, err := test.rule.RunTypes(ctx, body)
				if err == nil || findings != nil {
					t.Fatalf("RunTypes = %#v, %v", findings, err)
				}
			},
		)
	}
}

func TestSelectRulesRejectOtherNodes(t *testing.T) {
	t.Parallel()

	ctx, _ := truncatedSelectContext(t, len(selectRuleSource))
	for _, rule := range
		[]rules.TypesRule{
			rules.NewSingleCaseSelectRule().(rules.TypesRule),
			rules.NewElaborateSleepRule().(rules.TypesRule),
		} {
		findings, err := rule.RunTypes(ctx, &ast.Ident{Name: "x"})
		if err == nil || findings != nil {
			t.Fatalf("RunTypes(identifier) = %#v, %v", findings, err)
		}
	}
}

// truncatedSelectContext type-checks the select fixture and pairs it with
// source bytes cut at length, so ranges that end after the cut fail.
func truncatedSelectContext(t *testing.T, length int) (*rules.TypesContext, *ast.BlockStmt) {
	t.Helper()
	fileSet := token.NewFileSet()
	syntax, err := parser.ParseFile(
		fileSet,
		"sample.go",
		selectRuleSource,
		parser.ParseComments,
	)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{
		Types: map[ast.Expr]types.TypeAndValue{},
		Defs: map[*ast.Ident]types.Object{},
		Uses: map[*ast.Ident]types.Object{},
		Scopes: map[ast.Node]*types.Scope{},
	}
	config := types.Config{Importer: importer.ForCompiler(fileSet, "source", nil)}
	package_, err := config.Check("example.com/sample", fileSet, []*ast.File{syntax}, info)
	if err != nil {
		t.Fatal(err)
	}
	file, err := source.CaptureParsedBytes("sample.go", []byte(selectRuleSource[:length]))
	if err != nil {
		t.Fatal(err)
	}
	ctx := rules.NewTypesContext(
		file,
		syntax,
		fileSet,
		"example.com/sample",
		package_,
		info,
		false,
		rules.OptionSet{},
		nil,
	)
	return ctx, syntax.Decls[1].(*ast.FuncDecl).Body
}
