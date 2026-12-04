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

// TestStringsSimplificationsReportUnmappedRanges checks that the strings
// simplification rules return the range error when a node's positions do
// not belong to the context's source file.
func TestStringsSimplificationsReportUnmappedRanges(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"bytes"
	"strings"
)

func run(s, p string, left, right []byte) (bool, bool, string) {
	if strings.HasPrefix(s, p) {
		s = s[len(p):]
	}
	return strings.Index(s, p) >= 0, bytes.Compare(left, right) == 0, s
}
`
	fileSet := token.NewFileSet()
	syntax, err := parser.ParseFile(fileSet, "parsed.go", input, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{
		Types: map[ast.Expr]types.TypeAndValue{},
		Defs: map[*ast.Ident]types.Object{},
		Uses: map[*ast.Ident]types.Object{},
	}
	config := types.Config{Importer: importer.Default()}
	package_, err := config.Check("sample", fileSet, []*ast.File{syntax}, info)
	if err != nil {
		t.Fatal(err)
	}
	file, err := source.Load("other.go", []byte(input))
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
		rules.OptionSet{},
		nil,
	)
	cases := map[string]rules.TypesRule{
		"if": rules.NewManualTrimRule().(rules.TypesRule),
		"index": rules.NewIndexForContainsRule().(rules.TypesRule),
		"compare": rules.NewCompareForEqualRule().(rules.TypesRule),
	}
	reported := map[string]bool{}
	ast.Inspect(
		syntax,
		func(node ast.Node) bool {
			var key string
			switch node := node.(type) {
			case *ast.IfStmt:
				key = "if"
			case *ast.BinaryExpr:
				key = "index"
				if node.Op == token.EQL {
					key = "compare"
				}
			default:
				return true
			}
			findings, err := cases[key].RunTypes(ctx, node)
			if err == nil || findings != nil {
				t.Fatalf("%s RunTypes = %#v, %v", key, findings, err)
			}
			reported[key] = true
			return true
		},
	)
	if len(reported) != len(cases) {
		t.Fatalf("unmapped range cases reached = %v", reported)
	}
}
