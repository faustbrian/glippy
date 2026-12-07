package rulecatalog_test

import (
	"go/ast"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

const getPrefixedGetterInput = `package sample

type account struct{ name string }

func (a account) GetName() string { return a.name }

func (a *account) GetOwnerID() (id int) { return 0 }

func (a account) Get() string { return a.name }

func (a account) GetField(key string) string { return key }

func (a account) Getaway() string { return "" }

func (a account) GetBoth() (string, error) { return "", nil }

func (a account) GetNothing() {}

func (a account) getName() string { return a.name }

func GetDefault() string { return "" }

func (a account) Get_Raw() string { return "" }
`

func TestGetPrefixedGetterReportsGetters(t *testing.T) {
	t.Parallel()

	result := runSyntaxFixture(t, "get-prefixed-getter", "sample.go", getPrefixedGetterInput)
	assertResultTexts(t, getPrefixedGetterInput, result, "GetName", "GetOwnerID")
	first := result.Diagnostics[0]
	if first.MessageKey != "get-prefixed-getter" ||
		first.Message != "getter GetName should be named Name, without the Get prefix" {
		t.Fatalf("get-prefixed-getter diagnostic = %#v", first)
	}
}

func TestGetPrefixedGetterRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewGetPrefixedGetterRule().(rules.SyntaxRule)
	if _, err := rule.RunSyntax(nil, &ast.FuncDecl{}); err == nil {
		t.Fatal("get-prefixed-getter accepted a missing context")
	}
}
