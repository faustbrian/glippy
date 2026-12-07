package rulecatalog_test

import (
	"reflect"
	"testing"
)

const exportedFunctionPanicsInput = `package lib

import "fmt"

func Direct() { panic("direct") }

func Indirect() { helper() }

func helper() { panic("helper") }

func Recovered() (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("%v", recovered)
		}
	}()
	helper()
	return nil
}

func MustParse() int { panic("must") }

func CallsMust() int { return MustParse() }

func InLiteral() func() { return func() { panic("later") } }

func Goroutine() { go func() { panic("goroutine") }() }

type T struct{}

func (T) Method() { helper() }

func (t *T) Chain() { t.inner() }

func (t *T) inner() { panic("inner") }

type hidden struct{}

func (hidden) Exported() { panic("hidden") }

func Cycle() { cycleA() }

func cycleA() { cycleB() }

func cycleB() { cycleA() }

func Safe() { other() }

func other() {}

func ViaInterface(value fmt.Stringer) { _ = value.String() }

func Shadowed() {
	panic := func(string) {}
	panic("not the builtin")
}

type S struct{}

func (s *S) catch(err *error) {
	if recovered := recover(); recovered != nil {
		*err = fmt.Errorf("%v", recovered)
	}
}

func (s *S) Guarded() (err error) {
	defer s.catch(&err)
	helper()
	return nil
}

func (s *S) cleanup() {}

func (s *S) NotGuarded() (err error) {
	defer s.cleanup()
	helper()
	return nil
}

func ViaRecoveredHelper() { recovering() }

func recovering() {
	defer func() { _ = recover() }()
	panic("caught")
}
`

func TestExportedFunctionPanicsReportsPanicsReachingTheBoundary(t *testing.T) {
	t.Parallel()

	result := runModuleRuleFixture(
		t,
		"exported-function-panics",
		map[string]string{
			"lib/lib.go": exportedFunctionPanicsInput,
			"lib/lib_test.go": "package lib\n\nfunc Exported() { panic(\"test\") }\n",
			"cmd/app/main.go": "package main\n\nfunc Exported() { panic(\"main\") }\n\nfunc main() { Exported() }\n",
		},
	)
	got := moduleRuleDiagnostics(
		t,
		result,
		"exported-function-panics",
		exportedFunctionPanicsInput,
	)
	want := []string{
		"lib.go: CallsMust: exported function CallsMust can panic through MustParse",
		"lib.go: Chain: exported method Chain can panic through inner",
		"lib.go: Direct: exported function Direct can panic",
		"lib.go: Indirect: exported function Indirect can panic through helper",
		"lib.go: Method: exported method Method can panic through helper",
		"lib.go: NotGuarded: exported method NotGuarded can panic through helper",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("exported-function-panics diagnostics = %q, want %q", got, want)
	}
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			if len(diagnostic.Related) != 1 ||
				diagnostic.Related[0].Label != "panics here" ||
				exportedFunctionPanicsInput[diagnostic.
					Related[0].
					Range.
					Start:diagnostic.Related[0].Range.End][:6] !=
					"panic(" {
				t.Fatalf("exported-function-panics related = %#v", diagnostic)
			}
		}
	}
}
