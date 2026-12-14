package analysis

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"testing"
)

func TestReboundBeforeUseNeedsAReplacementOrAddressFirst(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		body string
		want bool
	}{
		"assignment": {body: "other := 1; _ = other; value = nil; <-value", want: true},
		"redeclaration": {body: "value, other := nil, 1; _ = other", want: true},
		"address": {body: "replace(&value)", want: true},
		"no use": {body: "replace(nil)", want: false},
		"read": {body: "keep(value); value = nil", want: false},
		"assigned value": {body: "other := value; _ = other", want: false},
		"stored and replaced": {body: "kept, value = value, nil", want: false},
		"passed with its address": {body: "swap(value, &value)", want: false},
		"passed beside another address": {body: "swap(value, &kept)", want: false},
		"compound assignment": {body: "count += 1; _ = count", want: false},
		"nested": {body: "if true { value = nil }", want: false},
		"receive argument": {body: "consume(<-value)", want: false},
		"receive statement": {body: "<-value", want: false},
		"nested address": {body: "replace(wrap(&value))", want: false},
	}
	for name, test := range cases {
		t.Run(
			name,
			func(t *testing.T) {
				t.Parallel()

				target := "value"
				if name == "compound assignment" {
					target = "count"
				}
				info, body, variable := reboundFixture(t, test.body, target)
				if got := reboundBeforeUse(info, body, variable); got != test.want {
					t.Fatalf(
						"reboundBeforeUse(%q) = %v, want %v",
						test.body,
						got,
						test.want,
					)
				}
			},
		)
	}
}

// reboundFixture type-checks body as the body of a function with a
// channel parameter value and an int parameter count, and returns the
// body and the object of the named parameter.
func reboundFixture(
	t *testing.T,
	body string,
	name string,
) (*types.Info, *ast.BlockStmt, types.Object) {
	t.Helper()
	source := `package sample

var kept chan int

func replace(*chan int) {}
func wrap(value *chan int) *chan int { return value }
func keep(chan int) {}
func swap(chan int, *chan int) {}
func consume(int) {}

func target(value chan int, count int) {
	_ = count
	` +
		body +
		`
}
`
	files := token.NewFileSet()
	file, err := parser.ParseFile(files, "sample.go", source, 0)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{
		Defs: make(map[*ast.Ident]types.Object),
		Uses: make(map[*ast.Ident]types.Object),
	}
	config := types.Config{Importer: importer.Default()}
	if _, err := config.Check("sample", files, []*ast.File{file}, info); err != nil {
		t.Fatal(err)
	}
	function := file.Decls[len(file.Decls) - 1].(*ast.FuncDecl)
	function.Body.List = function.Body.List[1:]
	for _, field := range function.Type.Params.List {
		for _, identifier := range field.Names {
			if identifier.Name == name {
				return info, function.Body, info.Defs[identifier]
			}
		}
	}
	t.Fatalf("parameter %s not found", name)
	return nil, nil, nil
}
