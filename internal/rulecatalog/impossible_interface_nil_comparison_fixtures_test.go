package rulecatalog_test

// typedNilFixtures are Staticcheck v0.8.2's SA4023 test packages, copied
// verbatim except that each "//@ diag" marker quotes its text with double
// quotes instead of backquotes. Each entry is a directory and a file in one
// fixture module.
var typedNilFixtures = []struct {
	path string
	source string
}{
	{
		path: "typednil/CheckTypedNilInterface.go",
		source: `package pkg

import (
	"errors"
	"os/exec"
)

type T struct{ x *int }

func fn1() *int             { println("not trivial"); return nil }
func fn2() (int, *int, int) { println("not trivial"); return 0, nil, 0 }

func fn3() (int, error) { println("not trivial"); return 0, nil }
func fn4() error        { println("not trivial"); return nil }

func gen1() interface{} {
	// don't flag, returning a concrete value
	return 0
}

func gen2() interface{} {
	// don't flag, returning a concrete value
	return &T{}
}

func gen3() interface{} {
	// flag, always returns a typed value
	m := map[int]*int{}
	return m[0]
}

func gen4() (int, interface{}, *int) {
	// flag ret[1], always a typed value
	m := map[int]*int{}
	return 0, m[0], nil
}

func gen5() interface{} {
	// flag, propagate gen3
	return gen3()
}

func gen6(b bool) interface{} {
	// don't flag, sometimes returns untyped nil
	if b {
		m := map[int]*int{}
		return m[0]
	} else {
		return nil
	}
}

func gen7() interface{} {
	// flag, always returns a typed value
	return fn1()
}

func gen8(x *int) interface{} {
	// flag
	if x == nil {
		return x
	}
	return x
}

func gen9() interface{} {
	// flag
	println("not trivial")
	var x *int
	return x
}

func gen10() interface{} {
	// flag
	var x *int
	if x == nil {
		return x
	}
	return errors.New("")

	// This is a tricky one. we should flag this, because it never
	// returns a nil error, but if errors.New could return untyped
	// nils, then we shouldn't flag it. we need to consider the
	// implementation of the called function.
}

func gen11() interface{} {
	// don't flag, we sometimes return untyped nil
	if true {
		return nil
	} else {
		return (*int)(nil)
	}
}

func gen12(b bool) interface{} {
	// flag, all branches return typed nils
	var x interface{}
	if b {
		x = (*int)(nil)
	} else {
		x = (*string)(nil)
	}
	return x
}

func gen13() interface{} {
	// flag, always returns a typed value
	_, x, _ := fn2()
	return x
}

func gen14(ch chan *int) interface{} {
	// flag
	return <-ch
}

func gen15() interface{} {
	// flag
	t := &T{}
	return t.x
}

var g *int = new(int)

func gen16() interface{} {
	// don't flag. returning a global is akin to returning &T{}.
	return g
}

func gen17(x interface{}) interface{} {
	// don't flag
	if x != nil {
		return x
	}
	return x
}

func gen18() (int, error) {
	// don't flag
	_, err := fn3()
	if err != nil {
		return 0, errors.New("yo")
	}
	return 0, err
}

func gen19() (out interface{}) {
	// don't flag
	if true {
		return (*int)(nil)
	}
	return
}

func gen20() (out interface{}) {
	// don't flag
	if true {
		return (*int)(nil)
	}
	return
}

func gen21() error {
	if false {
		return (*exec.Error)(nil)
	}
	return fn4()
}

func gen22() interface{} {
	if true {
		return g
	}
	return (*int)(nil)
}

func test() {
	_ = gen1() == nil
	_ = gen2() == nil
	_ = gen3() == nil //@ diag("never true")
	{
		_, r2, r3 := gen4()
		_ = r2 == nil //@ diag("never true")
		_ = r3 == nil
	}
	_ = gen5() == nil //@ diag("never true")
	_ = gen6(false) == nil
	_ = gen7() == nil    //@ diag("never true")
	_ = gen8(nil) == nil //@ diag("never true")
	_ = gen9() == nil    //@ diag("never true")
	_ = gen10() == nil   //@ diag("never true")
	_ = gen11() == nil
	_ = gen12(true) == nil //@ diag("never true")
	_ = gen13() == nil     //@ diag("never true")
	_ = gen14(nil) == nil  //@ diag("never true")
	_ = gen15() == nil     //@ diag("never true")
	_ = gen16() == nil
	_ = gen17(nil) == nil
	{
		_, r2 := gen18()
		_ = r2 == nil
	}
	_ = gen19() == nil
	_ = gen20() == nil
	_ = gen21() == nil
	_ = gen22() == nil //@ diag("never true")

	var v1 interface{} = 0
	_ = v1 == nil //@ diag("never true")
}
`,
	},
	{
		path: "typednil/real.go",
		source: `package pkg

import "log"

type iface interface{ m() }

type t1 struct{ int }

func (t *t1) m() { log.Println(t.int) }

type internalMessage struct{ v *t1 }

func f(msg chan internalMessage, input int) {
	k := &t1{input}

	if input > 2 {
		k = nil
	}
	msg <- internalMessage{k}

}

func SyncPublicMethod(input int) iface {
	ch := make(chan internalMessage)
	go f(ch, input)
	answer := <-ch
	// Problem: if answer.v == nil then this will created typed nil iface return value
	return answer.v
}

func main() {
	for i := 0; i < 10; i++ {
		k := SyncPublicMethod(i)
		if k == nil { //@ diag("this comparison is never true")
			log.Println("never printed")
			return
		}

		// Will panic.
		k.m()
	}
}
`,
	},
	{
		path: "go19/go19.go",
		source: `package pkg

type any = interface{}

func test() {
	_ = any((*int)(nil)) == nil //@ diag("never true")
	_ = any((error)(nil)) == nil
}
`,
	},
	{
		path: "generics/generics.go",
		source: `package pkg

func tpgen1[T *int]() T {
	return (T)(nil)
}

func bar() {
	if tpgen1() == nil {
	}
}

func tpfn1[T any](x T) {
	if any(x) == nil {
		// this is entirely possible if baz is instantiated with an interface type for T. For example: baz[error](nil)
	}
}

func tpfn2[T ~int](x T) {
	if any(x) == nil { //@ diag("this comparison is never true")
		// this is not possible, because T only accepts concrete types
	}
}

func tpgen3[T any](x T) any {
	_ = x // not a trivial function
	return any(x)
}

func tpgen4[T ~*int](x T) any {
	_ = x // not a trivial function
	return any(x)
}

func tptest() {
	_ = tpgen1() == nil

	_ = tpgen3[error](nil) == nil

	// ideally we'd flag this, but the analysis is generic-insensitive at the moment.
	_ = tpgen3[*int](nil) == nil

	_ = tpgen4[*int](nil) == nil //@ diag("never true")
}
`,
	},
	{
		path: "i26000/26000.go",
		source: `package main

import (
	"fmt"
	"os"
)

type CustomError struct {
	Err string
}

func (ce CustomError) Error() string {
	return ce.Err
}

func SomeFunc() (string, *CustomError) {
	return "hello", nil
}

func main() {
	// Do something that creates a variable err of type error
	_, err := os.Open("/")
	if err != nil {
		panic(err)
	}

	// Then replace the err type with *CustomError
	val, err := SomeFunc()
	if err != nil { //@ diag("this comparison is always true")
		panic(err)
	}

	fmt.Println("No problem", val)
}
`,
	},
	{
		path: "i27815/27815.go",
		source: `package main

import (
	"fmt"
)

type MyError struct {
	x string
}

func (e *MyError) Error() string {
	return e.x
}

func f() *MyError {
	return nil
}

func main() {
	var e error
	e = f()
	// e should be nil ?
	if e != nil { //@ diag("this comparison is always true")
		fmt.Println("NOT NIL")
	} else {
		fmt.Println("NIL")
	}
}
`,
	},
	{
		path: "i28241/28241.go",
		source: `package main

import (
	"fmt"
	"reflect"
)

type Nil interface {
	String() string
}

func MakeNil() Nil {
	println("not trivial")
	var n *NilStruct
	return n
}

type NilStruct struct {
	Data string
}

func (n *NilStruct) String() string {
	return n.Data
}

func main() {
	var n *NilStruct
	fmt.Printf("%t %#v %s %t\n",
		n == nil,
		n,
		reflect.ValueOf(n).Kind(),
		reflect.ValueOf(n).IsNil())
	n2 := MakeNil()
	fmt.Printf("%t %#v %s %t\n",
		n2 == nil, //@ diag("this comparison is never true")
		n2,
		reflect.ValueOf(n2).Kind(),
		reflect.ValueOf(n2).IsNil())
	fmt.Println(n2.String())
}
`,
	},
	{
		path: "i31873/31873.go",
		source: `package main

import "fmt"

type S struct{}

func (s *S) Error() string {
	return "error for S"
}

func structNil() *S {
	return nil
}

func errorNil() error {
	return nil
}

func main() {
	err := errorNil()
	fmt.Println(err != nil)
	err = structNil()
	fmt.Println(err != nil) //@ diag("this comparison is always true")
	err = errorNil()
	fmt.Println(err != nil)
}
`,
	},
	{
		path: "i33965/33965.go",
		source: `package pkg

import (
	"fmt"
	"testing"
)

type customError struct {
}

func (p *customError) Error() string {
	return "custom error"
}

func getNilCustomError() *customError {
	return nil
}

func TestWebSocketClient_basic(t *testing.T) {
	err1 := getNilCustomError()
	fmt.Println(err1 == nil) // ok is true

	err2 := error(nil)
	err2 = getNilCustomError()
	fmt.Println(err2 == nil) //@ diag("this comparison is never true")
}
`,
	},
	{
		path: "i33994/33994.go",
		source: `package main

import (
	"errors"
	"fmt"
)

func main() {
	var err = errors.New("errors msg")
	name, err := GetName()
	if err != nil { //@ diag("this comparison is always true")
		fmt.Println(err)
	} else {
		fmt.Println(name)
	}
}

type Error struct {
	Message string
}

func (e *Error) Error() string {
	if e == nil {
		return "Error is nil"
	}
	return e.Message
}

func GetName() (string, *Error) {
	var err = &Error{
		Message: "error msg",
	}
	err = nil
	return "yixinin", err
}
`,
	},
	{
		path: "i35217/35217.go",
		source: `package main

import (
	"errors"
	"fmt"
)

type someError struct {
	Msg string
}

func (e *someError) Error() string {
	return "someError: " + e.Msg
}

func calculate() (int, *someError) {
	return 42, nil
}

func main() {
	err := errors.New("ERROR")
	num, err := calculate()
	fmt.Println(num, err, err == nil) //@ diag("this comparison is never true")
}
`,
	},
	{
		path: "issue1737/issue1737.go",
		source: `// This tests that MaybeNilGlobal gets propagated correctly for the interface
// value's inner nilness.

package main

import (
	"errors"
	"log"
)

var errSentinal = errors.New("error")

func f1() error {
	return errSentinal
}

func f2() error {
	for {
		if err := f1(); err != nil {
			return err
		}
	}
}

func main() {
	if err := f2(); err != nil {
		log.Fatal(err)
	}
}
`,
	},
}
