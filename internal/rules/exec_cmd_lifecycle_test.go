package rules_test

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"testing"

	"golang.org/x/tools/go/cfg"

	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

// execMismatchedControlFlowContext type-checks input as sample.go and
// builds a control-flow context for its last function, bound to a source
// file with another path so every range fails to map.
func execMismatchedControlFlowContext(t *testing.T, input string) *rules.ControlFlowContext {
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
	typesContext := rules.NewTypesContext(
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
	function := syntax.Decls[len(syntax.Decls) - 1].(*ast.FuncDecl)
	return rules.NewControlFlowContext(
		typesContext,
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
}

func TestExecCmdLifecycleReportsRangeErrors(t *testing.T) {
	t.Parallel()

	for _, test := range
		[]struct {
			rule rules.Rule
			input string
		}{
			{
				rule: rules.NewExecStartNotWaitedRule(),
				input: "package sample\n\nimport \"os/exec\"\n\nfunc run() error {\n\tcommand := exec.Command(\"worker\")\n\treturn command.Start()\n}\n",
			},
			{
				rule: rules.NewExecCmdReusedRule(),
				input: "package sample\n\nimport \"os/exec\"\n\nfunc run() error {\n\tcommand := exec.Command(\"worker\")\n\t_ = command.Run()\n\treturn command.Run()\n}\n",
			},
		} {
		ctx := execMismatchedControlFlowContext(t, test.input)
		findings, err := test.rule.(rules.ControlFlowRule).RunControlFlow(ctx)
		if err == nil || findings != nil {
			t.Fatalf(
				"%s RunControlFlow(mismatched source) = %#v, %v",
				test.rule.Metadata().ID,
				findings,
				err,
			)
		}
	}
}
