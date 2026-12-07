package rules_test

import (
	"go/ast"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

func TestAPITypeRulesReportContextErrors(t *testing.T) {
	t.Parallel()

	input := `package sample

import "fmt"

type Registry struct {
	names []string
	base
}

type base struct{}

func (r *Registry) Names() []string { return r.names }

func greet(name *string)

type Set map[string]bool

func (s *Set) Has(key string) bool { return (*s)[key] }

func describe[T fmt.Stringer](value T) string { return value.String() }
`
	ctx, syntax := gocriticBMismatchedContext(t, input)
	cases := map[string]rules.TypesRule{
		"Names": rules.NewExposedInternalCollectionRule().(rules.TypesRule),
		"greet": rules.NewStringPointerParameterRule().(rules.TypesRule),
		"Has": rules.NewPointerReceiverOnReferenceTypeRule().(rules.TypesRule),
		"describe": rules.NewMethodOnlyTypeParameterRule().(rules.TypesRule),
	}
	for _, declaration := range syntax.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok {
			continue
		}
		rule := cases[function.Name.Name]
		if _, err := rule.RunTypes(ctx, function); err == nil {
			t.Fatalf("%s accepted an unmappable range", function.Name.Name)
		}
	}
	embedded := rules.NewEmbeddedFieldInExportedStructRule().(rules.TypesRule)
	spec := syntax.Decls[1].(*ast.GenDecl).Specs[0]
	if _, err := embedded.RunTypes(ctx, spec); err == nil {
		t.Fatal("embedded-field-in-exported-struct accepted an unmappable range")
	}
}
