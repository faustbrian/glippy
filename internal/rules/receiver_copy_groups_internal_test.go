package rules

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"strings"
	"testing"

	"golang.org/x/tools/go/cfg"
)

// errWalkBudget stops a walk that exceeds its budget, so an unbounded
// walk fails by its count instead of running for an exponential time.
var errWalkBudget = fmt.Errorf("closure walk exceeded its budget")

// TestReceiverCopyGroupsWalkEachLiteralOnce requires the closure walk to
// grow linearly with a chain of literals that each call the one before
// twice, which walks the first literal 2^depth times without the memo.
func TestReceiverCopyGroupsWalkEachLiteralOnce(t *testing.T) {
	t.Parallel()

	for _, depth := range []int{10, 20, 40} {
		budget := 2 * depth
		walks := closureWalksForChain(t, depth, budget)
		if walks <= depth || walks > budget {
			t.Fatalf("depth %d walked %d literals, budget %d", depth, walks, budget)
		}
	}
}

// closureWalksForChain counts the literal walks that deciding whether a
// deferred call of the deepest literal in the chain closes c takes,
// stopping once the count exceeds budget.
func closureWalksForChain(t *testing.T, depth int, budget int) (walks int) {
	t.Helper()
	var chain strings.Builder
	chain.WriteString("\tstep0 := func() { _ = c.Ping() }\n")
	for level := 1; level <= depth; level++ {
		fmt.Fprintf(
			&chain,
			"\tstep%d := func() { step%d(); step%d() }\n",
			level,
			level - 1,
			level - 1,
		)
	}
	input := "package sample\n\n" +
		"type Client struct{}\n\n" +
		"func (*Client) Close() error { return nil }\n\n" +
		"func (*Client) Ping() error { return nil }\n\n" +
		"func deep(c *Client) {\n" +
		chain.String() +
		fmt.Sprintf("\tdefer step%d()\n}\n", depth)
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
	package_, err := (&types.Config{}).Check("sample", fileSet, []*ast.File{syntax}, info)
	if err != nil {
		t.Fatal(err)
	}
	function := syntax.Decls[len(syntax.Decls) - 1].(*ast.FuncDecl)
	ctx := NewControlFlowContext(
		NewTypesContext(
			nil,
			syntax,
			fileSet,
			"sample",
			package_,
			info,
			false,
			OptionSet{},
			NewPackageSyntax([]*ast.File{syntax}),
		),
		function,
		function.Body,
		cfg.New(
			function.Body,
			func(*ast.CallExpr) bool {
				return true
			},
		),
		nil,
		nil,
		nil,
		nil,
		nil,
	)
	groups := &receiverCopyGroups{
		ctx: ctx,
		literals: make(map[types.Object]*ast.FuncLit),
		closing: make(map[closingKey]bool),
		walked: func() {
			walks++
			if walks > budget {
				panic(errWalkBudget)
			}
		},
	}
	groups.bindLiterals(groups.reboundVariables())
	member := info.ObjectOf(function.Type.Params.List[0].Names[0])
	deferred := function.Body.List[len(function.Body.List) - 1]
	defer func() {
		if recovered := recover(); recovered != nil && recovered != errWalkBudget {
			panic(recovered)
		}
	}()
	if groups.closes(deferred, member, false, true) {
		t.Fatalf("depth %d chain closes c", depth)
	}
	return walks
}
