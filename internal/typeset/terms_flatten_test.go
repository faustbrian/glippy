package typeset_test

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"slices"
	"testing"

	"github.com/faustbrian/glippy/internal/typeset"
)

// TestTermsFlattensNestedUnionsAndIntersections pins the
// golang.org/x/exp/constraints shapes: a union whose terms are themselves
// unions, and an intersection of a union with a narrower set.
func TestTermsFlattensNestedUnionsAndIntersections(t *testing.T) {
	t.Parallel()

	input := `package sample

type Signed interface{ ~int | ~int8 | ~int16 | ~int32 | ~int64 }

type Unsigned interface{ ~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64 | ~uintptr }

type Integer interface{ Signed | Unsigned }

type Ordered interface{ Integer | ~float32 | ~float64 | ~string }

type ID interface {
	Integer
	~int64
}

type Real interface {
	Ordered
	~int | ~float64
}

func ordered[T Ordered](T) {}
func id[T ID](T)           {}
func real_[T Real](T)      {}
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
	for name, want := range
		map[string][]string{
			"ordered": {
				"float32",
				"float64",
				"int",
				"int16",
				"int32",
				"int64",
				"int8",
				"string",
				"uint",
				"uint16",
				"uint32",
				"uint64",
				"uint8",
				"uintptr",
			},
			"id": {"int64"},
			"real_": {"float64", "int"},
		} {
		signature := package_.Scope().Lookup(name).Type().(*types.Signature)
		terms, restricted := typeset.Terms(signature.TypeParams().At(0))
		got := make([]string, 0, len(terms))
		for _, term := range terms {
			got = append(got, term.String())
		}
		slices.Sort(got)
		if !restricted || !slices.Equal(got, want) {
			t.Fatalf("Terms(%s) = %v, %v, want %v", name, got, restricted, want)
		}
	}
}
