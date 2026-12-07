package rulecatalog_test

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rules"
)

// assertLineTexts checks that a one-file result holds exactly the wanted
// diagnostics of ruleID, each written as "line:covered text".
func assertLineTexts(
	t *testing.T,
	input string,
	result analysis.PackageResult,
	ruleID string,
	want []string,
) {
	t.Helper()
	if len(result.Files) != 1 {
		t.Fatalf("%s result = %#v", ruleID, result)
	}
	got := make([]string, 0, len(result.Files[0].Diagnostics))
	for _, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.RuleID != ruleID || diagnostic.MessageKey != ruleID {
			t.Fatalf("%s diagnostic = %#v", ruleID, diagnostic)
		}
		line := strings.Count(input[:diagnostic.Range.Start], "\n") + 1
		got = append(
			got,
			fmt.Sprintf(
				"%d:%s",
				line,
				input[diagnostic.Range.Start:diagnostic.Range.End],
			),
		)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf(
			"%s diagnostics =\n%s\nwant\n%s",
			ruleID,
			strings.Join(got, "\n"),
			strings.Join(want, "\n"),
		)
	}
}

// assertFunctionRuleInputs checks that a rule visiting functions rejects a
// missing context and another node, and skips a declaration without a body.
func assertFunctionRuleInputs(t *testing.T, rule rules.TypesRule) {
	t.Helper()
	if _, err := rule.RunTypes(nil, &ast.FuncDecl{}); err == nil {
		t.Fatal("accepted a missing context")
	}
	ctx := rules.NewTypesContext(
		nil,
		nil,
		token.NewFileSet(),
		"",
		nil,
		&types.Info{},
		false,
		rules.OptionSet{},
		nil,
	)
	if _, err := rule.RunTypes(ctx, &ast.Ident{}); err == nil {
		t.Fatal("accepted another node")
	}
	if findings, err := rule.RunTypes(ctx, &ast.FuncDecl{}); err != nil || findings != nil {
		t.Fatalf("declaration without a body = %#v, %v", findings, err)
	}
}
