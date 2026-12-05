package rulecatalog_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

// redundantTypeST1023Input is Staticcheck's ST1023 fixture
// CheckRedundantTypeInDeclaration. Staticcheck reports lines 23, 26, 29, 30
// and 31; redundant-type-declaration also reports the package-level variable,
// the blank identifier and the named untyped constant.
const redundantTypeST1023Input = `package sample

import (
	"io"
	"math"
)

type MyInt int

const X int = 1
const Y = 1

func gen1() int           { return 0 }
func gen2() io.ReadCloser { return nil }
func gen3() MyInt         { return 0 }

// don't flag global variables
var a int = gen1()

func fn() {
	var _ int = gen1()           // don't flag blank identifier
	var a int = Y                // don't flag named untyped constants
	var b int = 1                //@ diag(` +
	"`should omit type int`" +
	`)
	var c int = 1.0              // different default type
	var d MyInt = 1              // different default type
	var e io.ReadCloser = gen2() //@ diag(` +
	"`should omit type io.ReadCloser`" +
	`)
	var f io.Reader = gen2()     // different interface type
	var g float64 = math.Pi      // don't flag named untyped constants
	var h bool = true            //@ diag(` +
	"`should omit type bool`" +
	`)
	var i string = ""            //@ diag(` +
	"`should omit type string`" +
	`)
	var j MyInt = gen3()         //@ diag(` +
	"`should omit type MyInt`" +
	`)
	var k uint8 = Y              // different default type on constant
	var l uint8 = (Y + Y) / 2    // different default type on rhs
	var m int = (Y + Y) / 2      // complex expression

	_, _, _, _, _, _, _, _, _, _, _, _, _ = a, b, c, d, e, f, g, h, i, j, k, l, m
}
`

func TestRedundantTypeDeclarationCoversStaticcheckST1023(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "redundant-type-declaration", redundantTypeST1023Input)
	lines := make([]int, 0)
	for _, diagnostic := range result.Files[0].Diagnostics {
		lines = append(
			lines,
			strings.Count(redundantTypeST1023Input[:diagnostic.Range.Start], "\n") + 1,
		)
	}
	want := []int{18, 21, 22, 23, 26, 29, 30, 31}
	if len(lines) != len(want) {
		t.Fatalf("redundant-type-declaration lines = %v, want %v", lines, want)
	}
	for index := range want {
		if lines[index] != want[index] {
			t.Fatalf("redundant-type-declaration lines = %v, want %v", lines, want)
		}
	}
}

// redundantTypeST1023Probes pins the documented differences. Staticcheck
// v0.8.1 reports lines 13, 14, 15, 16, 22 and 24; the Glippy rule reports
// lines 17, 18, 19, 20 and 24.
const redundantTypeST1023Probes = `package sample

import (
	"math"
	"time"
)

const X int = 1

type Count = int

func f(a, b int, s uint) int {
	var d time.Duration = time.Second
	var t time.Duration = 5 * time.Second
	var n int = X + 1
	var l int = len("abc")
	var ok bool = a == b
	var sh int = 1 << s
	var r int32 = 'a'
	var c Count = 1
	var p float64 = math.Pi
	var u, v int = 1, 2
	var (
		g int = 1
	)
	_, _, _, _, _, _, _, _, _, _, _ = d, t, n, l, ok, sh, r, c, p, u, v
	return g
}
`

func TestRedundantTypeDeclarationPinsST1023Differences(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "redundant-type-declaration", redundantTypeST1023Probes)
	lines := make([]int, 0)
	for _, diagnostic := range result.Files[0].Diagnostics {
		lines = append(
			lines,
			strings.Count(redundantTypeST1023Probes[:diagnostic.Range.Start], "\n") + 1,
		)
	}
	if fmt.Sprint(lines) != fmt.Sprint([]int{17, 18, 19, 20, 24}) {
		t.Fatalf("redundant-type-declaration probe lines = %v", lines)
	}
	syscall := runOnePedanticRule(
		t,
		"redundant-type-declaration",
		"package sample\n\nimport _ \"syscall\"\n\nfunc fn() {\n\tvar x int = 1\n\t_ = x\n}\n",
	)
	if len(syscall.Files[0].Diagnostics) != 1 {
		t.Fatalf("syscall package result = %#v", syscall.Files[0].Diagnostics)
	}
	metadata := rules.NewRedundantTypeDeclarationRule().Metadata()
	if !strings.Contains(metadata.Documentation, "ST1023") {
		t.Fatalf("redundant-type-declaration documentation = %q", metadata.Documentation)
	}
}
