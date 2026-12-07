package rulecatalog_test

import (
	"go/ast"
	"path/filepath"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

const getPrefixedGetterInput = `package sample

import "example.com/rules/remote"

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

type sizer interface {
	GetSize() int
}

type box struct{}

func (*box) GetSize() int { return 0 }

func (box) GetColor() string { return "" }

var _ sizer = &box{}

type sequenced struct{}

func (sequenced) GetSequence() uint64 { return 0 }

var _ remote.Channel = sequenced{}
`

func TestGetPrefixedGetterReportsGetters(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/rules\n\ngo 1.25.0\n")
	writeFixture(t, filepath.Join(root, "sample.go"), getPrefixedGetterInput)
	writeFixture(
		t,
		filepath.Join(root, "remote", "remote.go"),
		"package remote\n\ntype Channel interface {\n\tGetSequence() uint64\n}\n\ntype Plain int\n",
	)
	result := runRulesInDirectory(t, root, "get-prefixed-getter")
	got := []string{}
	for _, diagnostic := range diagnosticsOf(result) {
		got = append(got, diagnostic.Message)
		if diagnostic.MessageKey != "get-prefixed-getter" {
			t.Fatalf("get-prefixed-getter diagnostic = %#v", diagnostic)
		}
	}
	want := []string{
		"getter GetName should be named Name, without the Get prefix",
		"getter GetOwnerID should be named OwnerID, without the Get prefix",
		"getter GetColor should be named Color, without the Get prefix",
	}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("get-prefixed-getter messages = %q", got)
	}
}

func TestGetPrefixedGetterRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewGetPrefixedGetterRule().(rules.TypesRule)
	if _, err := rule.RunTypes(nil, &ast.FuncDecl{}); err == nil {
		t.Fatal("get-prefixed-getter accepted a missing context")
	}
}
