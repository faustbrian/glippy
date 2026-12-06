package rules_test

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

func TestFormattingBorrow(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"fmt"
	"io"
	"log"
	"log/slog"
	"strings"
)

func calls(w io.Writer, logger *slog.Logger, v any, f func(any)) {
	fmt.Fprintf(w, "%v", v)
	log.New(w, "", 0)
	log.Printf("%v", v)
	slog.Any("k", v)
	slog.New(slog.NewTextHandler(w, nil))
	(*slog.Logger).Warn(logger, "m", v)
	strings.ToUpper("x")
	f(v)
	log.Print(v)
}
`
	fileSet := token.NewFileSet()
	syntax, err := parser.ParseFile(fileSet, "sample.go", input, 0)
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
	if _, err := config.Check("sample", fileSet, []*ast.File{syntax}, info); err != nil {
		t.Fatal(err)
	}
	body := syntax.Decls[1].(*ast.FuncDecl).Body
	call := func(index int) *ast.CallExpr {
		return body.List[index].(*ast.ExprStmt).X.(*ast.CallExpr)
	}
	cases := []struct {
		name string
		call *ast.CallExpr
		index int
		want bool
	}{
		{"fmt writer", call(0), 0, true},
		{"fmt operand", call(0), 2, true},
		{"log.New writer", call(1), 0, false},
		{"log.Printf operand", call(2), 1, true},
		{"log.Printf format", call(2), 0, false},
		{"slog.Any value", call(3), 1, true},
		{"slog.New handler", call(4), 0, false},
		{"method expression receiver", call(5), 0, false},
		{"method expression operand", call(5), 2, true},
		{"other package", call(6), 0, false},
		{"function value", call(7), 0, false},
		{"negative index", call(8), -1, false},
		{"nil call", nil, 0, false},
	}
	for _, testCase := range cases {
		if got := rules.FormattingBorrow(info, testCase.call, testCase.index);
			got != testCase.want {
			t.Errorf(
				"%s: FormattingBorrow = %v, want %v",
				testCase.name,
				got,
				testCase.want,
			)
		}
	}
	if rules.FormattingBorrow(nil, call(0), 0) {
		t.Error("FormattingBorrow(nil info) = true")
	}
}
