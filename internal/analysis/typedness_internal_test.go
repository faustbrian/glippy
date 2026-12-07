package analysis

import (
	"context"
	"go/types"
	"path/filepath"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
	"golang.org/x/tools/go/packages"
)

const typednessInternalSource = `package typed

import (
	"errors"
	"fmt"
	"strings"
	"unsafe"

	"example.com/typed/dep"
)

type T struct{ p *int }

type P *int

var global *int

var globalMap map[int]*int

var globalSlice []int

func fromUintptr(value uintptr) any { return unsafe.Pointer(value) }

func fromPointer(value *int) any { return unsafe.Pointer(value) }

func arrayPointer(values []int) any { return (*[2]int)(values) }

func emptyArrayPointer(values []int) any { return (*[0]int)(values) }

func sliceArray(values *[3]int) any { return values[:] }

func sliceFrom(values []int) any { return values[1:] }

func sliceZero(values []int) any { return values[0:] }

func sliceString(value string) any { return value[1:] }

func sliceBytes[S []byte | string](value S) any { return value[1:] }

func loadGlobal() any { return global }

func receive(channel chan *int) any { return <-channel }

func receiveOK(channel chan *int) any {
	value, _ := <-channel
	return value
}

func fieldAddress(value *T) any { return value.p }

func field(value T) any { return value.p }

func index(values [2]*int) any { return values[0] }

func allocate() any { return make(map[int]int) }

func update(values map[int]*int) any {
	values[0] = nil
	return values
}

func store(pointer *int) any {
	*pointer = 1
	return pointer
}

func send(channel chan int) any {
	channel <- 1
	return channel
}

func deferred(function func()) any {
	defer function()
	return function
}

func started(function func()) any {
	go function()
	return function
}

func changeType(pointer *int) any { return P(pointer) }

func multiConvert[A ~*int, B ~*int](value A) any { return B(value) }

func assertInterface(value any) fmt.Stringer { return value.(fmt.Stringer) }

func assertConcrete(value any) any { return value.(*int) }

func assertOK(value any) any {
	pointer, _ := value.(*int)
	return pointer
}

func lookupNil() any {
	var values map[int]*int
	return values[0]
}

func lookupGlobal() any {
	values := globalMap
	if values == nil {
		return values[0]
	}
	return &T{}
}

func lookupOK(values map[int]*int) any {
	pointer, _ := values[0]
	return pointer
}

func lookupMaybe(values map[int]*int) any { return values[0] }

func appendParameter(values []int) any { return append(values, 1) }

func appendFresh() any { return append(make([]int, 0), 1) }

func appendGlobal() any { return append(globalSlice, 1) }

func appendGlobalNil() any {
	values := globalSlice
	if values == nil {
		return append(values, 1)
	}
	return &T{}
}

func appendNil() any {
	var values []int
	return append(values, 1)
}

func recovered() any { return recover() }

func dynamic(function func() *int) any { return function() }

func nilPointer() *int {
	println("not trivial")
	return nil
}

func pair() (*int, error) {
	println("not trivial")
	return nil, nil
}

func fromCall() any { return nilPointer() }

func fromExtract() any {
	pointer, _ := pair()
	return pointer
}

func fromDependency() error { return dep.Problem() }

func recursive(depth int) any {
	if depth == 0 {
		return &T{}
	}
	return recursive(depth - 1)
}

func refined(pointer *int) any {
	if pointer == nil {
		return pointer
	}
	return pointer
}

func refinedGlobal() any {
	pointer := global
	if nil != pointer {
		return &T{}
	}
	return pointer
}

func withRecover() (result any) {
	defer func() {
		_ = recover()
	}()
	return &T{}
}

func neverReturns() any { panic("no") }

func errorValue() error { return errors.New("value") }

func instantiated() any { return identity[*int](nil) }

func identity[V any](value V) V {
	println("not trivial")
	return value
}

func closure() any {
	return func() *int { return nil }()
}

func widen(value fmt.Stringer) any { return value }

func standardLibrary() any { return strings.NewReader("x") }

func makeT() T { return T{} }

func makeArray() [2]*int { return [2]*int{} }

func fieldOfCall() any { return makeT().p }

func indexOfCall() any { return makeArray()[0] }

func trivialNil() error { return nil }

func trivialBare() (result error) { return }

func notTrivial() error {
	println("not trivial")
	return nil
}

func number() int { return 1 }

func joined(flag bool, pointer *int) any {
	var result *int
	if flag {
		result = pointer
	} else {
		result = nil
	}
	return result
}

func looped(values []*int) any {
	var last *int
	for _, value := range values {
		if value != nil {
			last = value
		}
	}
	return last
}

func numberParameter[N ~int](value N) any { return value }

func bytesConstant[B ~string | ~[]byte]() any { return B("x") }

func counted() (int, *int) {
	println("not trivial")
	return 1, nil
}

func fromCount() any {
	count, pointer := counted()
	println(count)
	return pointer
}

func trivialConstant() any { return 1 }

func swapped(count int) any {
	var next any
	var current any = &T{}
	for index := 0; index < count; index++ {
		current, next = next, current
	}
	return current
}

func keyed[K comparable](key K) any { return any(key) }

func onFlag(flag bool, pointer *int) any {
	if flag {
		return pointer
	}
	return &T{}
}
`

const typednessDependencySource = `package dep

type problem struct{}

func (*problem) Error() string { return "problem" }

func Problem() error {
	var value *problem
	if value == nil {
		return value
	}
	return value
}
`

func TestTypednessFactsSummarizeResults(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writePurityInternalFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/typed\n\ngo 1.26.0\n",
	)
	writePurityInternalFile(t, filepath.Join(root, "typed.go"), typednessInternalSource)
	writePurityInternalFile(
		t,
		filepath.Join(root, "platform.go"),
		"//go:build !glippyabsent\n\npackage typed\n\nfunc platform() any {\n\tprintln(\"not trivial\")\n\tvar p *T\n\treturn p\n}\n",
	)
	writePurityInternalFile(t, filepath.Join(root, "dep", "dep.go"), typednessDependencySource)
	writePurityInternalFile(
		t,
		filepath.Join(root, "typed_test.go"),
		"package typed\n\nimport \"testing\"\n\nfunc TestTyped(t *testing.T) { _ = fromCall() }\n",
	)
	loaded, err := LoadPackages(
		context.Background(),
		PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			Requirement: rules.RequireControlFlow,
			Tests: true,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	for _, pkg := range loaded.Packages {
		if pkg.IllTyped || len(pkg.Errors) != 0 {
			t.Fatalf("%s: %v", pkg.PkgPath, pkg.Errors)
		}
	}
	facts := newNativeEffectFacts()
	if err := addPurityFacts(context.Background(), loaded.Packages, facts, true); err != nil {
		t.Fatal(err)
	}
	var typed *packages.Package
	for _, pkg := range loaded.Packages {
		if pkg.ID == "example.com/typed" {
			typed = pkg
		}
	}
	never := rules.NilnessNever
	maybe := rules.NilnessMaybe
	always := rules.NilnessAlways
	tests := []struct {
		name string
		want rules.ValueNilness
		found bool
	}{
		{"fromUintptr", rules.ValueNilness{Inner: maybe, Outer: never}, true},
		{"fromPointer", rules.ValueNilness{Inner: maybe, Outer: never}, true},
		{"arrayPointer", rules.ValueNilness{Inner: never, Outer: never}, true},
		{"emptyArrayPointer", rules.ValueNilness{Inner: maybe, Outer: never}, true},
		{"sliceArray", rules.ValueNilness{Inner: never, Outer: never}, true},
		{"sliceFrom", rules.ValueNilness{Inner: never, Outer: never}, true},
		{"sliceZero", rules.ValueNilness{Inner: maybe, Outer: never}, true},
		{"sliceString", rules.ValueNilness{Inner: never, Outer: never}, true},
		{"sliceBytes", rules.ValueNilness{Inner: maybe, Outer: never}, true},
		{
			"loadGlobal",
			rules.ValueNilness{Inner: rules.NilnessMaybeGlobal, Outer: never},
			true,
		},
		{"receive", rules.ValueNilness{Inner: maybe, Outer: never}, true},
		{"receiveOK", rules.ValueNilness{Inner: maybe, Outer: never}, true},
		{"fieldAddress", rules.ValueNilness{Inner: maybe, Outer: never}, true},
		{"field", rules.ValueNilness{Inner: maybe, Outer: never}, true},
		{"index", rules.ValueNilness{Inner: maybe, Outer: never}, true},
		{"allocate", rules.ValueNilness{Inner: never, Outer: never}, true},
		{"update", rules.ValueNilness{Inner: never, Outer: never}, true},
		{"store", rules.ValueNilness{Inner: never, Outer: never}, true},
		{"send", rules.ValueNilness{Inner: never, Outer: never}, true},
		{"deferred", rules.ValueNilness{Inner: maybe, Outer: maybe}, false},
		{"started", rules.ValueNilness{Inner: never, Outer: never}, true},
		{"changeType", rules.ValueNilness{Inner: maybe, Outer: never}, true},
		{"multiConvert", rules.ValueNilness{Inner: maybe, Outer: never}, true},
		{"assertInterface", rules.ValueNilness{Inner: maybe, Outer: never}, true},
		{"assertConcrete", rules.ValueNilness{Inner: maybe, Outer: never}, true},
		{"assertOK", rules.ValueNilness{Inner: maybe, Outer: never}, true},
		{"lookupNil", rules.ValueNilness{Inner: always, Outer: never}, true},
		{
			"lookupGlobal",
			rules.ValueNilness{Inner: rules.NilnessMaybeGlobal, Outer: never},
			true,
		},
		{"lookupOK", rules.ValueNilness{Inner: maybe, Outer: never}, true},
		{"lookupMaybe", rules.ValueNilness{Inner: maybe, Outer: never}, true},
		{"appendParameter", rules.ValueNilness{Inner: maybe, Outer: never}, true},
		{"appendFresh", rules.ValueNilness{Inner: never, Outer: never}, true},
		{
			"appendGlobal",
			rules.ValueNilness{Inner: rules.NilnessMaybeGlobal, Outer: never},
			true,
		},
		{
			"appendGlobalNil",
			rules.ValueNilness{Inner: rules.NilnessMaybeGlobal, Outer: never},
			true,
		},
		{"appendNil", rules.ValueNilness{Inner: maybe, Outer: never}, true},
		{"recovered", rules.ValueNilness{Inner: maybe, Outer: maybe}, false},
		{"dynamic", rules.ValueNilness{Inner: maybe, Outer: never}, true},
		{"fromCall", rules.ValueNilness{Inner: always, Outer: never}, true},
		{"fromExtract", rules.ValueNilness{Inner: always, Outer: never}, true},
		{"fromDependency", rules.ValueNilness{Inner: always, Outer: never}, true},
		{"recursive", rules.ValueNilness{Inner: maybe, Outer: maybe}, false},
		{"refined", rules.ValueNilness{Inner: maybe, Outer: never}, true},
		{
			"refinedGlobal",
			rules.ValueNilness{Inner: rules.NilnessMaybeGlobal, Outer: never},
			true,
		},
		{"withRecover", rules.ValueNilness{Inner: maybe, Outer: maybe}, false},
		{"neverReturns", rules.ValueNilness{Inner: maybe, Outer: maybe}, false},
		{"errorValue", rules.ValueNilness{Inner: never, Outer: never}, true},
		{"instantiated", rules.ValueNilness{Inner: maybe, Outer: never}, true},
		{"closure", rules.ValueNilness{Inner: maybe, Outer: never}, true},
		{"trivialNil", rules.ValueNilness{Inner: always, Outer: always}, true},
		{"platform", rules.ValueNilness{Inner: maybe, Outer: maybe}, false},
		{"joined", rules.ValueNilness{Inner: maybe, Outer: never}, true},
		{"looped", rules.ValueNilness{Inner: maybe, Outer: never}, true},
		{"numberParameter", rules.ValueNilness{Inner: never, Outer: never}, true},
		{"bytesConstant", rules.ValueNilness{Inner: never, Outer: never}, true},
		{"widen", rules.ValueNilness{Inner: maybe, Outer: maybe}, false},
		{"standardLibrary", rules.ValueNilness{Inner: maybe, Outer: never}, true},
		{"fieldOfCall", rules.ValueNilness{Inner: maybe, Outer: never}, true},
		{"indexOfCall", rules.ValueNilness{Inner: maybe, Outer: never}, true},
		{"fromCount", rules.ValueNilness{Inner: always, Outer: never}, true},
		{"trivialConstant", rules.ValueNilness{Inner: never, Outer: never}, true},
		{"onFlag", rules.ValueNilness{Inner: maybe, Outer: never}, true},
		{"swapped", rules.ValueNilness{Inner: never, Outer: maybe}, true},
		{"keyed", rules.ValueNilness{Inner: maybe, Outer: maybe}, false},
	}
	for _, test := range tests {
		function := purityInternalFunction(typed, test.name)
		summary, found := facts.Typedness(function)
		if found != test.found || found && summary.Results[0] != test.want {
			t.Errorf(
				"Typedness(%s) = %#v, %t; want %#v, %t",
				test.name,
				summary,
				found,
				test.want,
				test.found,
			)
		}
	}
	for name, want := range
		map[string]bool{
			"trivialNil": true,
			"trivialConstant": true,
			"notTrivial": false,
			"fromCall": false,
		} {
		summary, _ := facts.Typedness(purityInternalFunction(typed, name))
		if summary.Trivial != want {
			t.Errorf("Typedness(%s).Trivial = %t, want %t", name, summary.Trivial, want)
		}
	}
	if summary, found := facts.Typedness(purityInternalFunction(typed, "trivialBare"));
		found && summary.Trivial {
		t.Error("a bare return of a named result counted as trivial")
	}
	if _, found := facts.Typedness(purityInternalFunction(typed, "number")); found {
		t.Error("a function without pointer-like results got a typedness fact")
	}
}

func TestTypednessFactsUseStableIdentityAndStandardLibraryTable(t *testing.T) {
	t.Parallel()

	function := effectTestFunction("example.com/project/typed", "Find")
	facts := newNativeEffectFacts()
	before := facts.digest()
	summary := rules.TypednessSummary{
		Results: []rules.ValueNilness{
			{Inner: rules.NilnessMaybe, Outer: rules.NilnessNever},
		},
		Trivial: true,
	}
	facts.typedness[stableFunctionIdentity(function)] = summary
	if facts.digest() == before {
		t.Fatal("typedness facts did not change the effect digest")
	}
	cloned := cloneNativeEffectFacts(facts)
	if got, found := cloned.Typedness(effectTestFunction("example.com/project/typed", "Find"));
		!found || got.Results[0] != summary.Results[0] || !got.Trivial {
		t.Fatalf("cloned Typedness = %#v, %t", got, found)
	}
	var missing *nativeEffectFacts
	if _, found := missing.Typedness(function); found {
		t.Fatal("missing facts reported a typedness summary")
	}
	if got, found := missing.Typedness(effectTestFunction("errors", "New"));
		!found ||
			got.Results[0] !=
				(rules.ValueNilness{
					Inner: rules.NilnessNever,
					Outer: rules.NilnessNever,
				}) {
		t.Fatalf("errors.New typedness = %#v, %t", got, found)
	}
	if _, found := facts.Typedness(nil); found {
		t.Fatal("a nil function had a typedness summary")
	}
	universeError := types.Universe.Lookup("error").Type().Underlying().(*types.Interface).Method(
		0,
	)
	if _, found := facts.Typedness(universeError); found {
		t.Fatal("a package-less method had a typedness summary")
	}
}

func TestTypednessMergesPackageVariants(t *testing.T) {
	t.Parallel()

	maybe := rules.ValueNilness{Inner: rules.NilnessMaybe, Outer: rules.NilnessMaybe}
	typed := rules.ValueNilness{Inner: rules.NilnessAlways, Outer: rules.NilnessNever}
	merged := mergeTypedness(
		rules.TypednessSummary{Results: []rules.ValueNilness{typed}, Trivial: true},
		rules.TypednessSummary{Results: []rules.ValueNilness{maybe}, Trivial: false},
	)
	if merged.Results[0] != maybe || merged.Trivial {
		t.Fatalf("merged = %#v", merged)
	}
	nilInterface := rules.ValueNilness{Inner: rules.NilnessAlways, Outer: rules.NilnessAlways}
	concrete := rules.ValueNilness{Inner: rules.NilnessNever, Outer: rules.NilnessNever}
	if got := mergeValueNilness(nilInterface, concrete);
		got != (rules.ValueNilness{Inner: rules.NilnessNever, Outer: rules.NilnessMaybe}) {
		t.Fatalf("nil interface merge = %#v", got)
	}
	if got := mergeValueNilness(typed, rules.ValueNilness{}); got != typed {
		t.Fatalf("merge with unknown = %#v", got)
	}
	if got := mergeValueNilness(rules.ValueNilness{}, typed); got != typed {
		t.Fatalf("unknown merged with = %#v", got)
	}
	if got := mergeValueNilness(concrete, nilInterface);
		got != (rules.ValueNilness{Inner: rules.NilnessNever, Outer: rules.NilnessMaybe}) {
		t.Fatalf("reversed nil interface merge = %#v", got)
	}
}

func TestTypednessAnalysisHonoursCancellation(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writePurityInternalFixture(t, root)
	loaded, err := LoadPackages(
		context.Background(),
		PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			Requirement: rules.RequireControlFlow,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	stopping, stop := context.WithCancel(context.Background())
	wave := purityWaves(loaded.Packages)[0]
	analysis := newTypednessAnalysis(
		newPurityAnalysis(stopping, wave, newNativeEffectFacts()),
		wave,
	)
	stop()
	analysis.buildAll()
	if len(analysis.results) != 0 {
		t.Fatalf("canceled build summarized %d functions", len(analysis.results))
	}
}

func TestTypednessGivesUpWhenTheBudgetRunsOut(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writePurityInternalFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/budget\n\ngo 1.26.0\n",
	)
	writePurityInternalFile(
		t,
		filepath.Join(root, "budget.go"),
		"package budget\n\nfunc Typed() any {\n\tprintln(\"not trivial\")\n\tvar pointer *int\n\treturn pointer\n}\n",
	)
	loaded, err := LoadPackages(
		context.Background(),
		PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			Requirement: rules.RequireControlFlow,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	wave := purityWaves(loaded.Packages)[0]
	analysis := newTypednessAnalysis(
		newPurityAnalysis(context.Background(), wave, newNativeEffectFacts()),
		wave,
	)
	analysis.blockBudget = 0
	analysis.buildAll()
	maybe := rules.ValueNilness{Inner: rules.NilnessMaybe, Outer: rules.NilnessMaybe}
	for function, results := range analysis.results {
		if results[0] != maybe {
			t.Fatalf("%s summary without budget = %#v", function, results)
		}
	}
	if len(analysis.results) != 1 {
		t.Fatalf("summarized %d functions", len(analysis.results))
	}
}
