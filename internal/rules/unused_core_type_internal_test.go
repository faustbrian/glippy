package rules

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"testing"
)

func TestUnusedCoreTypeFollowsConstraints(t *testing.T) {
	t.Parallel()

	const source = `package sample

type Stringer interface{ String() string }

type takesAny interface{ ~func(any) }

type Callback interface{ ~func(any) | ~func(any, bool) }

type Integer interface{ ~int | ~int64 }

type Float interface{ ~float32 | ~float64 }

type Ordered interface{ Integer | Float | ~string }

type A0 interface{ takesAny }
type A1 interface{ A0; A0 }
type A2 interface{ A1; A1 }
type A3 interface{ A2; A2 }

func methodSet[F interface{ takesAny; Stringer }]()                   {}
func unionWithAny[F interface{ ~[]int | any }]()                      {}
func ordered[F Ordered]()                                             {}
func intersected[F interface{ Callback; ~func(any) }]()               {}
func diamond[F A3]()                                                  {}
func directions[F interface{ chan int | <-chan int }]()               {}
func bothDirections[F interface{ chan<- int | <-chan int }]()         {}
type namedChan chan int

type pair struct{ first, second int }

type pairs []pair

type cbA interface{ ~func(any) | ~func(any, bool) }

type cbB interface{ ~func(any) | ~func(int) }

func bidirectional[F interface{ chan int | namedChan }]()             {}
func unions[F interface{ cbA; cbB }]()                                  {}
func inlineUnions[F interface{ ~func(any) | ~func(any, bool); ~func(any) | ~func(int) }]() {}
func narrowedChannel[F interface{ chan int | <-chan int; chan int }]()   {}
func oppositeIntersection[F interface{ chan int; <-chan int }]()         {}
func comparableInts[F interface{ comparable; ~int | ~[]int }]()        {}
func comparablePair[F interface{ comparable; pair | pairs }]()           {}
func comparableAnyField[F interface{ comparable; ~struct{ x any } }]()   {}
func comparableFunc[F interface{ comparable; ~func(any) }]()             {}
func differentElements[F interface{ chan int | chan string }]()       {}
func comparableParamStruct[F interface{ comparable; ~struct{ x T } | ~[]int }, T comparable]() {}
func comparableParamArray[F interface{ comparable; ~[2]T | ~[]int }, T comparable]() {}
func comparableParamAny[F interface{ comparable; ~struct{ x T } }, T any]() {}
`
	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(fileSet, "sample.go", source, 0)
	if err != nil {
		t.Fatal(err)
	}
	config := types.Config{Importer: importer.Default()}
	info := &types.Info{Defs: map[*ast.Ident]types.Object{}}
	if _, err := config.Check("sample", fileSet, []*ast.File{file}, info); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"methodSet": "func(any)",
		"unionWithAny": "",
		"ordered": "",
		"intersected": "func(any)",
		"diamond": "func(any)",
		"directions": "<-chan int",
		"bothDirections": "",
		"bidirectional": "chan int",
		"differentElements": "",
		"unions": "func(any)",
		"inlineUnions": "func(any)",
		"narrowedChannel": "chan int",
		"oppositeIntersection": "",
		"comparableFunc": "",
		"comparableInts": "int",
		"comparablePair": "struct{first int; second int}",
		"comparableAnyField": "",
		"comparableParamStruct": "struct{x T}",
		"comparableParamArray": "[2]T",
		"comparableParamAny": "",
	}
	for _, declaration := range file.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok {
			continue
		}
		parameter := info.Defs[function.Type.TypeParams.List[0].Names[0]].Type()
		got := ""
		if core := unusedCoreType(parameter); core != nil {
			got = types.TypeString(core, nil)
		}
		if got != want[function.Name.Name] {
			t.Errorf(
				"unusedCoreType(%s) = %q, want %q",
				function.Name.Name,
				got,
				want[function.Name.Name],
			)
		}
	}
}
