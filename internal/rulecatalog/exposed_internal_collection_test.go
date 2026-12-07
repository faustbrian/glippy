package rulecatalog_test

import (
	"go/ast"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

const exposedInternalCollectionInput = `package sample

type Labels map[string]string

type Registry struct {
	names []string
	index map[string]int
	labels Labels
	inner inner
	count int
	Public []string
}

type inner struct{ items []int }

func (r *Registry) Names() []string {
	return r.names
}

func (r Registry) Index() (map[string]int, bool) {
	return (r.index), true
}

func (r *Registry) Labels() Labels {
	if r == nil {
		return nil
	}
	return r.labels
}

func (r *Registry) Copy() []string {
	return append([]string(nil), r.names...)
}

func (r *Registry) names2() []string {
	return r.names
}

func (r *Registry) Items() []int {
	return r.inner.items
}

func (r *Registry) Exposed() []string {
	return r.Public
}

func (r *Registry) Count() int {
	return r.count
}

func (r *Registry) First() string {
	return r.names[0]
}

func (r *Registry) Window() []string {
	return r.names[1:]
}

func (r *Registry) Closure() func() []string {
	return func() []string { return r.names }
}

func (r *Registry) Namer() func() []string {
	return r.Copy
}

type Joined struct{ errs []error }

func (j *Joined) Error() string { return "joined" }

func (j *Joined) Unwrap() []error {
	return j.errs
}

func (j *Joined) Errors(limit int) []error {
	return (j.errs)
}

func (*Registry) Anonymous() []string {
	return nil
}

func (r *inner) Items() []int {
	return r.items
}

func Names(r *Registry) []string {
	return r.names
}

func (r *Registry) Other(o *Registry) []string {
	return o.names
}

type Box[T any] struct{ items []T }

func (b *Box[T]) Items() []T {
	return b.items
}
`

func TestExposedInternalCollectionReportsReturnedFields(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(
		t,
		"exposed-internal-collection",
		exposedInternalCollectionInput,
	)
	assertRuleRanges(
		t,
		exposedInternalCollectionInput,
		result,
		"exposed-internal-collection",
		"exposed-internal-collection",
		[]string{"r.names", "(r.index)", "r.labels", "(j.errs)", "b.items"},
	)
	diagnostics := result.Files[0].Diagnostics
	if diagnostics[0].Message !=
		"exported method Names returns the receiver's slice field names, so callers can change it" ||
		diagnostics[1].Message !=
			"exported method Index returns the receiver's map field index, so callers can change it" ||
		diagnostics[0].Help !=
			"return a copy, such as slices.Clone or maps.Clone of the field" {
		t.Fatalf("exposed-internal-collection diagnostics = %#v", diagnostics)
	}
}

func TestExposedInternalCollectionSkipsTestFiles(t *testing.T) {
	t.Parallel()

	result := runRuleWithOptions(
		t,
		"exposed-internal-collection",
		map[string]string{
			"sample.go": "package sample\n",
			"sample_test.go": "package sample\n\ntype Fake struct{ items []int }\n\n" +
				"func (f *Fake) Items() []int { return f.items }\n",
		},
		nil,
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf(
				"exposed-internal-collection reported a test file: %#v",
				file.Diagnostics,
			)
		}
	}
}

func TestExposedInternalCollectionRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewExposedInternalCollectionRule().(rules.TypesRule)
	if _, err := rule.RunTypes(nil, &ast.FuncDecl{}); err == nil {
		t.Fatal("exposed-internal-collection accepted a missing context")
	}
}
