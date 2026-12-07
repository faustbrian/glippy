package rulecatalog_test

import (
	"reflect"
	"testing"
)

const singleProductFactoryInput = `package sample

import (
	"io"
	"strings"
)

type Store interface{ Load() string }

type memory struct{}

func (memory) Load() string { return "" }

func (memory) Clone() Store { return memory{} }

type disk struct{}

func (disk) Load() string { return "" }

type customError struct{}

func (*customError) Error() string { return "" }

func NewStore() Store { return memory{} }

func Pick(flag bool) Store {
	if flag {
		return memory{}
	}
	return disk{}
}

func Maybe(flag bool) Store {
	if flag {
		return nil
	}
	return &memory{}
}

func Forward() Store { return NewStore() }

func Err() error { return &customError{} }

func Anything() any { return 1 }

func Named() (store Store) {
	store = memory{}
	return
}

func Reader() (io.Reader, error) { return strings.NewReader(""), nil }

func Callback() Store { return memory{} }

var factory func() Store = Callback

func OnlyNil() Store { return nil }

func Generic[T Store](value T) Store { return value }

func Literal() Store {
	build := func() Store { return disk{} }
	_ = build
	return memory{}
}

func Panics() Store { panic("no store") }
`

func TestSingleProductFactoryReportsOneConcreteResult(t *testing.T) {
	t.Parallel()

	result := runModuleRuleFixture(
		t,
		"single-product-factory",
		map[string]string{
			"sample.go": singleProductFactoryInput,
			"sample_test.go": "package sample\n\nfunc testStore() Store { return memory{} }\n",
		},
	)
	got := moduleRuleDiagnostics(t, result, "single-product-factory", singleProductFactoryInput)
	want := []string{
		"sample.go: Literal: Literal always returns memory as Store",
		"sample.go: Maybe: Maybe always returns *memory as Store",
		"sample.go: NewStore: NewStore always returns memory as Store",
		"sample.go: Reader: Reader always returns *strings.Reader as io.Reader",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("single-product-factory diagnostics = %q, want %q", got, want)
	}
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			if len(diagnostic.Related) != 1 ||
				diagnostic.Related[0].Label !=
					"the concrete type is returned here" {
				t.Fatalf("single-product-factory related = %#v", diagnostic)
			}
		}
	}
}
