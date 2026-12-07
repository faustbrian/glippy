package rulecatalog_test

import (
	"go/ast"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

// nilNilReturnInput follows golangci-lint's nilnil checked types and adds
// near misses written for this rule.
const nilNilReturnInput = `package sample

import (
	"errors"
	"io"
	"unsafe"
)

type user struct{}

type lookup interface{ error }

func pointer() (*user, error) { return nil, nil }

func reader() (io.Reader, error) { return nil, nil }

func mapped() (map[string]int, error) { return nil, nil }

func channel() (chan int, error) { return nil, nil }

func callback() (func(), error) { return nil, nil }

func raw() (unsafe.Pointer, error) { return nil, nil }

func named() (found *user, err error) { return nil, nil }

func literal() {
	_ = func() (*user, error) { return nil, nil }
}

func conditional(ok bool) (*user, error) {
	if ok {
		return &user{}, nil
	}
	return (nil), nil
}

func empty() (any, error) { return nil, nil }

func absent() (interface{}, error) { return nil, nil }

func index[K comparable, V any]() (map[K]V, error) { return nil, nil }

func slice() ([]int, error) { return nil, nil }

func present() (*user, error) { return &user{}, nil }

func failed() (*user, error) { return nil, errors.New("missing") }

func bare() (found *user, err error) { return }

func three() (*user, bool, error) { return nil, false, nil }

func number() (int, error) { return 0, nil }

func pair() (*user, *user) { return nil, nil }

func custom() (*user, lookup) { return nil, nil }

func generic[T any]() (T, error) {
	var zero T
	return zero, nil
}

func constrained[T *user]() (T, error) { return nil, nil }

func typed() (*user, error) { return (*user)(nil), nil }

func nested() (*user, error) {
	count := func() (int, error) { return 0, nil }
	_ = count
	return &user{}, nil
}

func forwarded() (*user, error) { return pointer() }

type analyzer struct{ Run func() (any, error) }

func run() (any, error) { return nil, nil }

var registered = analyzer{Run: run}

type store struct{}

func (store) find() (*user, error) { return nil, nil }

var finder = store{}.find

func (store) open() (*user, error) { return nil, nil }

var opener = (store).open

func choose[T any]() (*T, error) { return nil, nil }

var chosen = choose[int]

func instantiated() {
	_, _ = choose[string]()
	_, _ = index[int, string]()
}
`

func TestNilNilReturnReportsNilValueWithNilError(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "nil-nil-return", nilNilReturnInput)
	assertRuleRanges(
		t,
		nilNilReturnInput,
		result,
		"nil-nil-return",
		"nil-nil-return",
		[]string{
			"return nil, nil",
			"return nil, nil",
			"return nil, nil",
			"return nil, nil",
			"return nil, nil",
			"return nil, nil",
			"return nil, nil",
			"return (nil), nil",
			"return nil, nil",
			"return nil, nil",
			"return nil, nil",
		},
	)
	for _, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message !=
			"returns a nil value with a nil error, so callers cannot tell a missing value from success" ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf("nil-nil-return diagnostic = %#v", diagnostic)
		}
	}
}

func TestNilNilReturnRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewNilNilReturnRule().(rules.TypesRule)
	if _, err := rule.RunTypes(nil, &ast.FuncDecl{}); err == nil {
		t.Fatal("nil-nil-return accepted a missing context")
	}
	if _, err := rule.RunTypes(nil, &ast.CallExpr{}); err == nil {
		t.Fatal("nil-nil-return accepted a call")
	}
}
