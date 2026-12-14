package analysis

import (
	"context"
	"go/ast"
	"go/types"
	"maps"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
	"golang.org/x/tools/go/packages"
)

const recoverHandlerFixture = `package fixture

import (
	"errors"
	"sync"
)

type Value struct{}
type Reporter struct{}

func (Reporter) Recover() { _ = recover() }
func (*Reporter) RecoverPointer() { _ = recover() }

type Handler interface{ Recover() }

func handler() { _ = recover() }
func nestedHandler() { func() { _ = recover() }() }
func cleanup() {}
func external()
func _() { _ = recover() }

func factory() func() { return func() { _ = recover() } }
func valueFactory() func() { return (handler) }
func methodValueFactory(reporter Reporter) func() { return reporter.Recover }
func pick(recovering bool) func() {
	if recovering { return handler }
	return cleanup
}
func plainFactory() func() { return cleanup }
func plainLiteralFactory() func() { return func() { println("done") } }
func nestedFactory() func() { return nestedHandler }
func pairFactory() (func(), error) { return handler, nil }
func indirectFactory() func() { return factory() }
func Generic[T any]() { _ = recover() }
func genericFactory() func() { return Generic[int] }
func Pair[T, U any]() { _ = recover() }
func pairGenericFactory() func() { return Pair[int, string] }

type Box[T any] struct{}

func (Box[T]) Recover() { _ = recover() }

func boxFactory() func() {
	var box Box[int]
	return box.Recover
}

func Named(fail bool) (*Value, error) {
	defer handler()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func Method(fail bool) (*Value, error) {
	var reporter Reporter
	defer reporter.Recover()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func PointerMethod(fail bool) (*Value, error) {
	reporter := &Reporter{}
	defer reporter.RecoverPointer()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func Factory(fail bool) (*Value, error) {
	defer factory()()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func ValueFactory(fail bool) (*Value, error) {
	defer valueFactory()()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func MethodValueFactory(fail bool) (*Value, error) {
	defer methodValueFactory(Reporter{})()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func PickedFactory(fail bool) (*Value, error) {
	defer pick(fail)()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func GenericHandler(fail bool) (*Value, error) {
	defer Generic[int]()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func GenericMethod(fail bool) (*Value, error) {
	var box Box[int]
	defer box.Recover()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func NamedValueAssigned(fail bool) (value *Value, err error) {
	defer handler()
	value = nil
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func NamedErrorAssigned(fail bool) (value *Value, err error) {
	defer handler()
	err = nil
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func NamedNilResult() (err error) {
	defer handler()
	err = errors.New("pending")
	return nil
}

func BoxFactory(fail bool) (*Value, error) {
	defer boxFactory()()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func HandlerThenCleanup(fail bool) (*Value, error) {
	defer handler()
	defer cleanup()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func DynamicFactory(fail bool, factories []func() func()) (*Value, error) {
	defer factories[0]()()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func NamedAssigned(fail bool) (value *Value, err error) {
	defer handler()
	err = errors.New("pending")
	if fail { return nil, err }
	return &Value{}, nil
}

func NamedResult() *Value {
	defer handler()
	return &Value{}
}

func FactoryResult() *Value {
	defer factory()()
	return &Value{}
}

func Unlocked(fail bool) (*Value, error) {
	var mu sync.Mutex
	mu.Lock()
	defer mu.Unlock()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func Cleaned(fail bool) (*Value, error) {
	defer cleanup()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func Nested(fail bool) (*Value, error) {
	defer nestedHandler()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func External(fail bool) (*Value, error) {
	defer external()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func PlainFactory(fail bool) (*Value, error) {
	defer plainFactory()()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func PlainLiteralFactory(fail bool) (*Value, error) {
	defer plainLiteralFactory()()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func NestedFactory(fail bool) (*Value, error) {
	defer nestedFactory()()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func Interface(fail bool, handler Handler) (*Value, error) {
	defer handler.Recover()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func DeferredRecover(fail bool) (*Value, error) {
	defer recover()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func NestedDefer(fail bool) (*Value, error) {
	func() { defer handler() }()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}
`

func TestReturnStateAnalysisTreatsNamedRecoverHandlersAsRecovering(t *testing.T) {
	t.Parallel()

	package_ := returnStateTestPackage(t, recoverHandlerFixture)
	illTyped := returnStateTestPackage(t, "package fixture\n\nfunc other() { _ = recover() }\n")
	untyped := *illTyped
	untyped.TypesInfo = nil
	illTyped.IllTyped = true
	facts := newNativeEffectFacts()
	facts.addRecoverHandlers([]*packages.Package{nil, illTyped, &untyped, package_})
	// handler, _, Generic, Pair, DeferredRecover and the three Recover
	// methods; factory, valueFactory, methodValueFactory, pick,
	// genericFactory, pairGenericFactory, boxFactory and indirectFactory,
	// which delegates to factory. Every one but pick certainly returns a
	// recoverer.
	if len(facts.recoverers) != 8 ||
		len(facts.recovererFactories) != 8 ||
		len(facts.certainRecovererFactories) != 7 {
		t.Fatalf(
			"recover facts = %v, %v, %v",
			facts.recoverers,
			facts.recovererFactories,
			facts.certainRecovererFactories,
		)
	}
	cloned := cloneNativeEffectFacts(facts)
	if !maps.Equal(cloned.recoverers, facts.recoverers) ||
		!maps.Equal(cloned.recovererFactories, facts.recovererFactories) ||
		!maps.Equal(cloned.certainRecovererFactories, facts.certainRecovererFactories) ||
		cloned.digest() != facts.digest() {
		t.Fatal("a cloned recover fact changed")
	}
	cloned.recoverers["example.com/fixture.other"] = struct{}{}
	factories := cloneNativeEffectFacts(facts)
	factories.recovererFactories["example.com/fixture.other"] = struct{}{}
	certainFactories := cloneNativeEffectFacts(facts)
	certainFactories.certainRecovererFactories["example.com/fixture.other"] = struct{}{}
	// A recoverer and the two factory sets of the same function digest
	// differently, so the sets cannot stand in for each other. This does
	// not pin tag uniqueness against the other fact sets.
	onlyRecoverer, onlyFactory := newNativeEffectFacts(), newNativeEffectFacts()
	onlyCertain := newNativeEffectFacts()
	onlyRecoverer.recoverers["example.com/fixture.other"] = struct{}{}
	onlyFactory.recovererFactories["example.com/fixture.other"] = struct{}{}
	onlyCertain.certainRecovererFactories["example.com/fixture.other"] = struct{}{}
	if cloned.digest() == facts.digest() ||
		factories.digest() == facts.digest() ||
		certainFactories.digest() == facts.digest() ||
		onlyRecoverer.digest() == onlyFactory.digest() ||
		onlyCertain.digest() == onlyFactory.digest() ||
		onlyCertain.digest() == onlyRecoverer.digest() {
		t.Fatal(
			"effect fact digest ignored a recover fact or confused recoverers with factories",
		)
	}
	var missing *nativeEffectFacts
	handler, _ := package_.Types.Scope().Lookup("handler").(*types.Func)
	if missing.recoverer(handler) ||
		missing.recovererFactory(handler) ||
		missing.certainRecovererFactory(handler) {
		t.Fatal("missing facts gave a recover fact")
	}

	ctx := context.Background()
	noReturns := newNoReturnAnalysis(ctx, []*packages.Package{package_}, nil)
	analysis := newReturnStateAnalysis(ctx, []*packages.Package{package_}, nil, noReturns)
	analysis.buildAll()
	// Without the declarations, an analysis reads the facts instead.
	factsOnly := newReturnStateAnalysis(ctx, nil, facts, nil)
	recovers := func(name string) bool {
		for _, declaration := range package_.Syntax[0].Decls {
			if function, ok := declaration.(*ast.FuncDecl);
				ok && function.Name.Name == name {
				return factsOnly.hasRecoverHandler(
					function.Body,
					package_.TypesInfo,
				)
			}
		}
		t.Fatalf("no declaration %s", name)
		return false
	}

	// A recovered panic returns zero unnamed results or what a return
	// set, so it falsifies only non-nil states.
	wantRecovered := rules.ReturnStateSummary{WhenErrorNonNil: rules.NilStateNil}
	for _, name := range
		[]string{
			"Named",
			"Method",
			"PointerMethod",
			"Factory",
			"ValueFactory",
			"MethodValueFactory",
			"PickedFactory",
			"GenericHandler",
			"HandlerThenCleanup",
			"GenericMethod",
			"BoxFactory",
		} {
		if got := returnStateForTest(analysis, package_, name);
			got != wantRecovered || !recovers(name) {
			t.Errorf(
				"%s summary = %#v, want %#v from both sources",
				name,
				got,
				wantRecovered,
			)
		}
	}
	for _, name := range []string{"NamedAssigned", "NamedValueAssigned", "NamedErrorAssigned"} {
		if got := returnStateForTest(analysis, package_, name);
			got != (rules.ReturnStateSummary{}) {
			t.Errorf("%s summary = %#v, want unknown", name, got)
		}
	}
	for _, name := range []string{"NamedResult", "FactoryResult", "NamedNilResult"} {
		if got := resultStateForTest(analysis, package_, name, 0);
			got != rules.NilStateUnknown {
			t.Errorf("%s result state = %v, want unknown", name, got)
		}
	}
	wantKnown := rules.ReturnStateSummary{
		WhenErrorNil: rules.NilStateNonNil,
		WhenErrorNonNil: rules.NilStateNil,
	}
	for _, name := range
		[]string{
			"Unlocked",
			"Cleaned",
			"Nested",
			"External",
			"PlainFactory",
			"PlainLiteralFactory",
			"NestedFactory",
			"Interface",
			"DeferredRecover",
			"NestedDefer",
			"DynamicFactory",
		} {
		if got := returnStateForTest(analysis, package_, name);
			got != wantKnown || recovers(name) {
			t.Errorf(
				"%s summary = %#v, want %#v from both sources",
				name,
				got,
				wantKnown,
			)
		}
	}
}

// recoverHandlerValueFixture declares each delegating factory before the
// factory it delegates to, so one pass in source order misses them.
const recoverHandlerValueFixture = `package fixture

import "errors"

type Value struct{}
type Hook func()

func (*Hook) Set() {}

func handler() { _ = recover() }
func cleanup() {}

func outer() func() { return middle() }
func middle() func() { return (indirect()) }
func indirect() func() { return factory() }
func factory() func() { return func() { _ = recover() } }
func plainIndirect() func() { return plainFactory() }
func plainFactory() func() { return cleanup }
func dynamicIndirect(factories []func() func()) func() { return factories[0]() }
func loopA() func() { return loopB() }
func loopB() func() { return loopA() }

func cycleA(recovering bool) func() {
	if recovering { return handler }
	return cycleB(recovering)
}

func cycleB(recovering bool) func() { return cycleA(recovering) }

func literalLocal() func() {
	h := func() { _ = recover() }
	return h
}

func functionLocal() func() {
	h := handler
	return (h)
}

func chainedLocal() func() {
	h := handler
	g := h
	return g
}

func factoryLocal() func() {
	h := factory()
	return h
}

func varLocal() func() {
	var h = handler
	return h
}

func reboundLocal(recovering bool) func() {
	h := cleanup
	if recovering { h = handler }
	return h
}

func plainLocal() func() {
	h := cleanup
	return h
}

func plainLiteralLocal() func() {
	h := func() { println("done") }
	return h
}

func parameterLocal(h func()) func() { return h }

func pairFactory() (func(), error) { return handler, nil }
func swappedPair() (error, func()) { return nil, handler }

func tupleLocal() func() {
	h, _ := pairFactory()
	return h
}

func anyFactory() any { return handler }
func panicking() func() { panic("no handler") }

func addressedNumber() int {
	n := 1
	_ = &n
	return n
}

func DelegatedFactory(fail bool) (*Value, error) {
	defer outer()()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func CycleFactory(fail bool) (*Value, error) {
	defer cycleB(fail)()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func LiteralLocalFactory(fail bool) (*Value, error) {
	defer literalLocal()()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func FunctionLocalFactory(fail bool) (*Value, error) {
	defer functionLocal()()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func ChainedLocalFactory(fail bool) (*Value, error) {
	defer chainedLocal()()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func FactoryLocalFactory(fail bool) (*Value, error) {
	defer factoryLocal()()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func VarLocalFactory(fail bool) (*Value, error) {
	defer varLocal()()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func ReboundLocalFactory(fail bool) (*Value, error) {
	defer reboundLocal(fail)()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func LocalHandler(fail bool) (*Value, error) {
	h := handler
	defer h()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func LocalFactoryHandler(fail bool) (*Value, error) {
	h := outer()
	defer (h)()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func LocalHandlerChain(fail bool) (*Value, error) {
	var h = handler
	g := h
	defer g()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func ReboundHandler(fail bool) (*Value, error) {
	h := cleanup
	if fail { h = handler }
	defer h()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func ConditionalHandler(fail bool) (*Value, error) {
	var h func()
	if fail { h = handler }
	defer h()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func ClosureReboundHandler(fail bool) (*Value, error) {
	h := cleanup
	func() { h = handler }()
	defer h()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func AddressedHandler(fail bool) (*Value, error) {
	h := cleanup
	pointer := &h
	*pointer = handler
	defer h()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func MethodAddressedHandler(fail bool) (*Value, error) {
	var h Hook = cleanup
	h.Set()
	defer h()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func PlainIndirect(fail bool) (*Value, error) {
	defer plainIndirect()()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func DynamicIndirect(fail bool) (*Value, error) {
	defer dynamicIndirect(nil)()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func LoopFactory(fail bool) (*Value, error) {
	defer loopA()()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func PlainLocalFactory(fail bool) (*Value, error) {
	defer plainLocal()()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func PlainLiteralLocalFactory(fail bool) (*Value, error) {
	defer plainLiteralLocal()()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func ParameterFactory(fail bool) (*Value, error) {
	defer parameterLocal(cleanup)()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func TupleLocalFactory(fail bool) (*Value, error) {
	defer tupleLocal()()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func PlainLocal(fail bool) (*Value, error) {
	h := cleanup
	defer h()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func ReboundPlain(fail bool) (*Value, error) {
	h := cleanup
	if fail { h = cleanup }
	defer h()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func TupleHandler(fail bool) (*Value, error) {
	_, h := swappedPair()
	defer h()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func ParameterHandler(fail bool, h func()) (*Value, error) {
	defer h()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func ParameterReboundHandler(fail bool, h func()) (*Value, error) {
	if fail { h = handler }
	defer h()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func RangeReboundHandler(fail bool, hooks []func()) (*Value, error) {
	h := handler
	for _, h = range hooks {}
	defer h()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func IndirectLiteralHandler(fail bool) (*Value, error) {
	h := func() { handler() }
	defer h()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func LocalCycle(fail bool) (*Value, error) {
	var h, g func()
	h = g
	g = h
	defer h()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}
`

func TestReturnStateAnalysisTreatsDelegatedAndLocalRecoverHandlersAsRecovering(t *testing.T) {
	t.Parallel()

	package_ := returnStateTestPackage(t, recoverHandlerValueFixture)
	facts := newNativeEffectFacts()
	facts.addRecoverHandlers([]*packages.Package{package_})
	factories := []string{
		"outer",
		"middle",
		"indirect",
		"factory",
		"cycleA",
		"cycleB",
		"literalLocal",
		"functionLocal",
		"chainedLocal",
		"factoryLocal",
		"varLocal",
		"reboundLocal",
	}
	// A cycle or a rebound local may give a recoverer, but not on every
	// return. anyFactory and addressedNumber have no function result, and
	// panicking has no return at all.
	certainFactories := []string{
		"outer",
		"middle",
		"indirect",
		"factory",
		"literalLocal",
		"functionLocal",
		"chainedLocal",
		"factoryLocal",
		"varLocal",
	}
	if len(facts.recovererFactories) != len(factories) ||
		len(facts.certainRecovererFactories) != len(certainFactories) {
		t.Errorf(
			"recoverer factories = %v, %v, want %v, %v",
			facts.recovererFactories,
			facts.certainRecovererFactories,
			factories,
			certainFactories,
		)
	}
	for _, name := range factories {
		function, _ := package_.Types.Scope().Lookup(name).(*types.Func)
		if !facts.recovererFactory(function) {
			t.Errorf("%s has no recoverer factory fact", name)
		}
	}
	for _, name := range certainFactories {
		function, _ := package_.Types.Scope().Lookup(name).(*types.Func)
		if !facts.certainRecovererFactory(function) {
			t.Errorf("%s has no certain recoverer factory fact", name)
		}
	}

	ctx := context.Background()
	noReturns := newNoReturnAnalysis(ctx, []*packages.Package{package_}, nil)
	analysis := newReturnStateAnalysis(ctx, []*packages.Package{package_}, nil, noReturns)
	analysis.buildAll()
	factsOnly := newReturnStateAnalysis(ctx, nil, facts, nil)
	body := func(name string) *ast.BlockStmt {
		for _, declaration := range package_.Syntax[0].Decls {
			if function, ok := declaration.(*ast.FuncDecl);
				ok && function.Name.Name == name {
				return function.Body
			}
		}
		t.Fatalf("no declaration %s", name)
		return nil
	}
	// recovers reports what both sources give in either direction, and
	// fails when the declarations and the facts disagree.
	recovers := func(name string, certain bool) bool {
		check := func(source *returnStateAnalysis) bool {
			if certain {
				return source.hasCertainRecoverHandler(
					body(name),
					package_.TypesInfo,
				)
			}
			return source.hasRecoverHandler(body(name), package_.TypesInfo)
		}
		fromDeclarations, fromFacts := check(analysis), check(factsOnly)
		if fromDeclarations != fromFacts {
			t.Errorf(
				"%s: declarations give %v, facts %v",
				name,
				fromDeclarations,
				fromFacts,
			)
		}
		return fromDeclarations
	}

	wantRecovered := rules.ReturnStateSummary{WhenErrorNonNil: rules.NilStateNil}
	wantKnown := rules.ReturnStateSummary{
		WhenErrorNil: rules.NilStateNonNil,
		WhenErrorNonNil: rules.NilStateNil,
	}
	for _, test := range
		[]struct {
			name string
			recovers bool
			certain bool
		}{
			{name: "DelegatedFactory", recovers: true, certain: true},
			// cycleA also returns cycleB's result, which is certain only
			// through cycleA itself.
			{name: "CycleFactory", recovers: true},
			{name: "LiteralLocalFactory", recovers: true, certain: true},
			{name: "FunctionLocalFactory", recovers: true, certain: true},
			{name: "ChainedLocalFactory", recovers: true, certain: true},
			{name: "FactoryLocalFactory", recovers: true, certain: true},
			{name: "VarLocalFactory", recovers: true, certain: true},
			// A factory that only may return a recoverer drops return
			// states but keeps a cleanup-managed result.
			{name: "ReboundLocalFactory", recovers: true},
			{name: "LocalHandler", recovers: true, certain: true},
			{name: "LocalFactoryHandler", recovers: true, certain: true},
			{name: "LocalHandlerChain", recovers: true, certain: true},
			// A local that may hold a recoverer drops return states but
			// keeps a cleanup-managed result.
			{name: "ReboundHandler", recovers: true},
			{name: "ConditionalHandler", recovers: true},
			{name: "ClosureReboundHandler", recovers: true},
			{name: "AddressedHandler", recovers: true},
			{name: "MethodAddressedHandler", recovers: true},
			// A parameter also holds the argument.
			{name: "ParameterReboundHandler", recovers: true},
			// A range clause also binds the variable.
			{name: "RangeReboundHandler", recovers: true},
			{name: "PlainIndirect"},
			{name: "DynamicIndirect"},
			{name: "LoopFactory"},
			{name: "PlainLocalFactory"},
			{name: "PlainLiteralLocalFactory"},
			{name: "ParameterFactory"},
			{name: "TupleLocalFactory"},
			{name: "PlainLocal"},
			{name: "ReboundPlain"},
			{name: "TupleHandler"},
			{name: "ParameterHandler"},
			{name: "LocalCycle"},
			// handler is not called directly by the deferred function, so
			// its recover returns nil.
			{name: "IndirectLiteralHandler"},
		} {
		want := wantKnown
		if test.recovers {
			want = wantRecovered
		}
		if got := returnStateForTest(analysis, package_, test.name); got != want {
			t.Errorf("%s summary = %#v, want %#v", test.name, got, want)
		}
		if got := recovers(test.name, false); got != test.recovers {
			t.Errorf("%s may recover = %v, want %v", test.name, got, test.recovers)
		}
		if got := recovers(test.name, true); got != test.certain {
			t.Errorf(
				"%s certainly recovers = %v, want %v",
				test.name,
				got,
				test.certain,
			)
		}
	}
}
