package typeset_test

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"testing"

	"github.com/faustbrian/glippy/internal/typeset"
)

func TestTermsReportsRestrictedTypeSets(t *testing.T) {
	t.Parallel()

	input := `package sample

type Number interface{ ~int | ~int64 }

func any_[T any](T)          {}
func number[T Number](T)      {}
func never[T interface{ int; string }](T) {}
func comparable_[T comparable](T) {}
`
	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(fileSet, "sample.go", input, 0)
	if err != nil {
		t.Fatal(err)
	}
	config := &types.Config{Importer: importer.Default()}
	package_, err := config.Check("sample", fileSet, []*ast.File{file}, nil)
	if err != nil {
		t.Fatal(err)
	}
	parameter := func(name string) types.Type {
		signature := package_.Scope().Lookup(name).Type().(*types.Signature)
		return signature.TypeParams().At(0)
	}
	if terms, restricted := typeset.Terms(parameter("any_")); restricted || terms != nil {
		t.Fatalf("Terms(any) = %v, %v", terms, restricted)
	}
	if terms, restricted := typeset.Terms(parameter("number")); !restricted || len(terms) != 2 {
		t.Fatalf("Terms(Number) = %v, %v", terms, restricted)
	}
	if terms, restricted := typeset.Terms(parameter("never")); !restricted || len(terms) != 0 {
		t.Fatalf("Terms(int & string) = %v, %v", terms, restricted)
	}
	if terms, restricted := typeset.Terms(types.Typ[types.Int]);
		!restricted || len(terms) != 1 {
		t.Fatalf("Terms(int) = %v, %v", terms, restricted)
	}
}
