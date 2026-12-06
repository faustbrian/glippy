package rulecatalog_test

import (
	"go/ast"
	"reflect"
	"sort"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

// staticcheckErrorStringsFixture is Staticcheck's ST1005 fixture
// CheckErrorStrings, followed by shapes checked against Staticcheck v0.8.2.
const staticcheckErrorStringsFixture = `// Package pkg ...
package pkg

import (
	"errors"
	"fmt"
	"sync"
	"time"
)

func fn() {
	errors.New("a perfectly fine error")
	errors.New("Not a great error")       //@ diag(` +
	"`error strings should not be capitalized`" +
	`)
	errors.New("also not a great error.") //@ diag(` +
	"`error strings should not end with punctuation or newlines`" +
	`)
	errors.New("URL is okay")
	errors.New("SomeFunc is okay")
	errors.New("URL is okay, but the period is not.") //@ diag(` +
	"`error strings should not end with punctuation or newlines`" +
	`)
	errors.New("T must not be nil")
	errors.New("Foo() failed")
	errors.New("Foo(bar) failed")
	errors.New("Foo(bar, baz) failed")
	errors.New("P384 is a nice curve")
}

func Write() {
	errors.New("Write: this is broken")
}

type T struct{}

func (T) Read() {
	errors.New("Read: this is broken")
	errors.New("Read failed")
}

func fn2() {
	// The error string hasn't to be in the same function
	errors.New("Read failed")
}

const message = "Constant message here"

var initialized = errors.New("Bad initial value") //@ diag

var call = errors.New

func shapes() {
	_ = errors.New(message)                      //@ diag
	_ = errors.New("Bad " + "concatenation")      //@ diag
	_ = fmt.Errorf("Bad %d thing", 1)             //@ diag
	_ = fmt.Errorf("value %d too large:", 1)      //@ diag
	_ = call("Bad value call")
	func() { _ = errors.New("Bad closure thing") }() //@ diag
	_ = (errors.New)("Bad parenthesized thing")   //@ diag
	_ = errors.New("ends with a tab\t")
	_ = errors.New("ends with a newline\n")      //@ diag
	_ = errors.New("stop!")                      //@ diag
	_ = errors.New("Éclair failed")              //@ diag
	_ = errors.New("Pkg: thing")                 //@ diag
	_ = errors.New("Single")
	_ = errors.New("")
	_ = errors.New(fmt.Sprint("Bad runtime message."))
	_ = fmt.Errorf("Shapes: %w", errors.New("x")) //@ diag
	_ = fmt.Sprintf("Not an error string.")
}

var mu sync.Mutex

const timeout = 5 * time.Second

type Guard = sync.Mutex

func imported() {
	_ = errors.New("Lock failed")      //@ diag
	_ = errors.New("String too long")  //@ diag
	_ = errors.New("Unlock failed")    //@ diag
	_ = errors.New("Guard broke down")
	local := "Bad local message"
	_ = errors.New(local)
	_, _ = mu, timeout
}
`

const staticcheckErrorStringsTestFile = `package pkg

import "errors"

func inTest() { _ = errors.New("Capitalized message in a test.") }
`

func TestErrorStringFormatMatchesStaticcheckFixture(t *testing.T) {
	t.Parallel()

	got, want, messages := runAnnotatedRule(
		t,
		"error-string-format",
		map[string]string{
			"pkg.go": staticcheckErrorStringsFixture,
			"pkg_test.go": staticcheckErrorStringsTestFile,
		},
	)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("error-string-format lines = %v, want %v", got, want)
	}
	for key, message := range
		map[string]string{
			"pkg.go:13": `error strings should not be capitalized | errors.New("Not a great error")`,
			"pkg.go:14": `error strings should not end with punctuation or newlines | errors.New("also not a great error.")`,
		} {
		if messages[key] != message {
			t.Fatalf(
				"error-string-format %s = %q, want %q",
				key,
				messages[key],
				message,
			)
		}
	}
}

func TestErrorStringFormatReportsBothProblemsOnce(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(
		t,
		"error-string-format",
		"package sample\n\nimport \"errors\"\n\nvar errBad = errors.New(\"Bad thing.\")\n",
	)
	diagnostics := result.Files[0].Diagnostics
	messages := make([]string, 0, len(diagnostics))
	for _, diagnostic := range diagnostics {
		messages = append(messages, diagnostic.Message)
	}
	sort.Strings(messages)
	if !reflect.DeepEqual(
		messages,
		[]string{
			"error strings should not be capitalized",
			"error strings should not end with punctuation or newlines",
		},
	) ||
		diagnostics[0].Help == "" {
		t.Fatalf("error-string-format diagnostics = %#v", diagnostics)
	}
}

// staticcheckReceiverNamesFixture is Staticcheck's ST1006 fixture
// CheckReceiverNames, followed by pointer and generic receivers.
const staticcheckReceiverNamesFixture = `// Package pkg ...
package pkg

type T1 int

func (x T1) Fn1()    {}
func (y T1) Fn2()    {}
func (x T1) Fn3()    {}
func (T1) Fn4()      {}
func (_ T1) Fn5()    {} //@ diag(` +
	"`receiver name should not be an underscore, omit the name if it is unused`" +
	`)
func (self T1) Fn6() {} //@ diag(` +
	"`receiver name should be a reflection of its identity`" +
	`)

func (this *T1) Fn7() {} //@ diag

type G[E any] struct{}

func (self G[E]) Fn8() {} //@ diag
func (_ *G[E]) Fn9()   {} //@ diag
func (g G[E]) Fn10()   {}

func self(this int) int { return this }
`

func TestGenericReceiverNameMatchesStaticcheckFixture(t *testing.T) {
	t.Parallel()

	got, want, messages := runAnnotatedRule(
		t,
		"generic-receiver-name",
		map[string]string{"pkg.go": staticcheckReceiverNamesFixture},
	)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("generic-receiver-name lines = %v, want %v", got, want)
	}
	for key, message := range
		map[string]string{
			"pkg.go:10": "receiver name should not be an underscore, omit the name if it is unused | _",
			"pkg.go:11": `receiver name should be a reflection of its identity; don't use generic names such as "this" or "self" | self`,
		} {
		if messages[key] != message {
			t.Fatalf(
				"generic-receiver-name %s = %q, want %q",
				key,
				messages[key],
				message,
			)
		}
	}
}

func TestGenericReceiverNameOmitsBlankReceiver(t *testing.T) {
	t.Parallel()

	input := "package sample\n\ntype T int\n\nfunc (_ T) A() {}\n\nfunc (_ /* unused */ *T) B() {}\n\nfunc (self T) C() {}\n"
	result := runOnePedanticRule(t, "generic-receiver-name", input)
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != 3 ||
		len(diagnostics[0].Fixes) != 1 ||
		diagnostics[0].Fixes[0].Name != "omit-blank-receiver" ||
		diagnostics[0].Fixes[0].Safety != rules.FixSafe ||
		len(diagnostics[2].Fixes) != 0 {
		t.Fatalf("generic-receiver-name diagnostics = %#v", diagnostics)
	}
	want := "package sample\n\ntype T int\n\nfunc (T) A() {}\n\nfunc (*T) B() {}\n\nfunc (self T) C() {}\n"
	if applied := applyAllSafeFixes(t, result); applied != want {
		t.Fatalf("fixed source =\n%s", applied)
	}
}

// staticcheckErrorVarNamesFixture is Staticcheck's ST1012 fixture
// CheckErrorVarNames, followed by exported, local and wrapped shapes.
const staticcheckErrorVarNamesFixture = `// Package pkg ...
package pkg

import (
	"errors"
	"fmt"
)

var (
	foo                   = errors.New("") //@ diag(` +
	"`error var foo should have name of the form errFoo`" +
	`)
	errBar                = errors.New("")
	qux, fisk, errAnother = errors.New(""), errors.New(""), errors.New("") //@ diag(` +
	"`error var qux should have name of the form errFoo`" +
	`), diag(` +
	"`error var fisk should have name of the form errFoo`" +
	`)
	abc                   = fmt.Errorf("")                                 //@ diag(` +
	"`error var abc should have name of the form errFoo`" +
	`)

	errAbc = fmt.Errorf("")
)

var wrong = errors.New("") //@ diag(` +
	"`error var wrong should have name of the form errFoo`" +
	`)

var result = fn()

func fn() error { return nil }

var NotFound = errors.New("not found") //@ diag
var ErrGone = errors.New("gone")
var errorText = errors.New("x")
var _ = errors.New("blank") //@ diag
var parenthesized = (errors.New("y"))
var typed error = errors.New("z") //@ diag
var a, b = errors.New("a"), 1 //@ diag
var c, d = pair()

func pair() (error, error) { return nil, nil }

func local() error {
	local := errors.New("local")
	return local
}
`

func TestErrorVariablePrefixMatchesStaticcheckFixture(t *testing.T) {
	t.Parallel()

	got, want, messages := runAnnotatedRule(
		t,
		"error-variable-prefix",
		map[string]string{"pkg.go": staticcheckErrorVarNamesFixture},
	)
	// The qux and fisk line carries two diagnostics but one marker.
	want = append(want, "pkg.go:12")
	sort.Strings(want)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("error-variable-prefix lines = %v, want %v", got, want)
	}
	for key, message := range
		map[string]string{
			"pkg.go:10": "error var foo should have name of the form errFoo | foo",
			"pkg.go:24": "error var NotFound should have name of the form ErrFoo | NotFound",
		} {
		if messages[key] != message {
			t.Fatalf(
				"error-variable-prefix %s = %q, want %q",
				key,
				messages[key],
				message,
			)
		}
	}
}

func TestStaticcheckNamingRulesRejectUnexpectedInput(t *testing.T) {
	t.Parallel()

	errorString := rules.NewErrorStringFormatRule().(rules.TypesRule)
	if _, err := errorString.RunTypes(nil, &ast.CallExpr{}); err == nil {
		t.Fatal("error-string-format accepted a missing context")
	}
	receiver := rules.NewGenericReceiverNameRule().(rules.TypesRule)
	if _, err := receiver.RunTypes(nil, &ast.FuncDecl{}); err == nil {
		t.Fatal("generic-receiver-name accepted a missing context")
	}
	variable := rules.NewErrorVariablePrefixRule().(rules.TypesRule)
	if _, err := variable.RunTypes(nil, &ast.File{}); err == nil {
		t.Fatal("error-variable-prefix accepted a missing context")
	}
}
