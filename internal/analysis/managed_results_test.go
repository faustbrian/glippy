package analysis

import (
	"context"
	"go/types"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
	"golang.org/x/tools/go/packages"
)

func TestManagedResultAnalysisDelegatesOnlyExactReturningResults(t *testing.T) {
	t.Parallel()

	package_ := returnStateTestPackage(
		t,
		`package fixture

import "testing"

type Resource struct{}

func (*Resource) Close() error { return nil }

func Direct(t *testing.T) *Resource {
	value := &Resource{}
	t.Cleanup(func() { _ = value.Close() })
	return value
}

func DirectTuple(t *testing.T) (*Resource, error) {
	value := &Resource{}
	t.Cleanup(func() { _ = value.Close() })
	return value, nil
}

func Delegated(t *testing.T) *Resource { return Direct(t) }
func DelegatedTwice(t *testing.T) *Resource { return Delegated(t) }
func DelegatedTuple(t *testing.T) (*Resource, error) { return DirectTuple(t) }

func Recursive(t *testing.T, recurse bool) *Resource {
	if recurse { return Recursive(t, false) }
	return Direct(t)
}

func MutualA(t *testing.T) *Resource { return MutualB(t) }
func MutualB(t *testing.T) *Resource { return MutualA(t) }

func Dynamic(t *testing.T) *Resource {
	operation := Direct
	return operation(t)
}

func Mixed(t *testing.T, managed bool) *Resource {
	if managed { return Direct(t) }
	return &Resource{}
}

type ConvertedResource Resource

func (*ConvertedResource) Close() error { return nil }

func Converted(t *testing.T) *ConvertedResource {
	return (*ConvertedResource)(Direct(t))
}

func DeferredPanic(t *testing.T) *Resource {
	defer func() { panic("deferred") }()
	return Direct(t)
}

func DeferredHelperPanic(t *testing.T) *Resource {
	defer stop()
	return Direct(t)
}

func Unreachable(t *testing.T) *Resource {
	stop()
	return Direct(t)
}

func stop() { panic("stop") }
`,
	)
	ctx := context.Background()
	noReturns := newNoReturnAnalysis(ctx, []*packages.Package{package_}, nil)
	analysis := newManagedResultAnalysis(
		ctx,
		[]*packages.Package{package_},
		nil,
		noReturns,
		newReturnStateAnalysis(ctx, nil, nil, noReturns),
	)
	analysis.buildAll()

	for _, name := range
		[]string{"Direct", "DirectTuple", "Delegated", "DelegatedTwice", "DelegatedTuple"} {
		if !managedResultForTest(analysis, package_, name, 0) {
			t.Fatalf("%s result 0 is not cleanup-managed", name)
		}
	}
	for _, name := range
		[]string{
			"Recursive",
			"MutualA",
			"MutualB",
			"Dynamic",
			"Mixed",
			"Converted",
			"DeferredPanic",
			"DeferredHelperPanic",
			"Unreachable",
		} {
		if managedResultForTest(analysis, package_, name, 0) {
			t.Fatalf("%s result 0 is unexpectedly cleanup-managed", name)
		}
	}
	if managedResultForTest(analysis, package_, "DelegatedTuple", 1) {
		t.Fatal("DelegatedTuple error result is unexpectedly cleanup-managed")
	}
}

func TestManagedResultAnalysisAcceptsAuthoritativeTestingCleanupReceivers(t *testing.T) {
	t.Parallel()

	package_ := returnStateTestPackage(
		t,
		`package fixture

import "testing"

type Resource struct{}

func (*Resource) Close() error { return nil }

func FromTB(t testing.TB) *Resource {
	value := &Resource{}
	t.Cleanup(func() { _ = value.Close() })
	return value
}

func FromBenchmark(b *testing.B) *Resource {
	value := &Resource{}
	b.Cleanup(func() { _ = value.Close() })
	return value
}

func FromFuzz(f *testing.F) *Resource {
	value := &Resource{}
	f.Cleanup(func() { _ = value.Close() })
	return value
}

type EmbeddedTB interface { testing.TB }

func FromEmbeddedTB(t EmbeddedTB) *Resource {
	value := &Resource{}
	t.Cleanup(func() { _ = value.Close() })
	return value
}

type CleanupOnly interface { Cleanup(func()) }

func FromLookalike(t CleanupOnly) *Resource {
	value := &Resource{}
	t.Cleanup(func() { _ = value.Close() })
	return value
}
`,
	)
	ctx := context.Background()
	noReturns := newNoReturnAnalysis(ctx, []*packages.Package{package_}, nil)
	analysis := newManagedResultAnalysis(
		ctx,
		[]*packages.Package{package_},
		nil,
		noReturns,
		newReturnStateAnalysis(ctx, nil, nil, noReturns),
	)
	analysis.buildAll()

	for _, name := range []string{"FromTB", "FromBenchmark", "FromFuzz"} {
		if !managedResultForTest(analysis, package_, name, 0) {
			t.Fatalf("%s result is not cleanup-managed", name)
		}
	}
	for _, name := range []string{"FromEmbeddedTB", "FromLookalike"} {
		if managedResultForTest(analysis, package_, name, 0) {
			t.Fatalf("%s result is unexpectedly cleanup-managed", name)
		}
	}
}

func TestManagedResultAnalysisSkipsNilPathsInCallbacks(t *testing.T) {
	t.Parallel()

	package_ := returnStateTestPackage(
		t,
		`package fixture

import "testing"

type Resource struct{}

func (*Resource) Close() error { return nil }

func NilGuarded(t *testing.T) *Resource {
	value := &Resource{}
	t.Cleanup(func() {
		if value != nil { _ = value.Close() }
	})
	return value
}

func NilReturn(t *testing.T) *Resource {
	value := &Resource{}
	t.Cleanup(func() {
		if value == nil { return }
		_ = value.Close()
	})
	return value
}

func Conditional(t *testing.T, keep bool) *Resource {
	value := &Resource{}
	t.Cleanup(func() {
		if keep { _ = value.Close() }
	})
	return value
}

func NonNilOnly(t *testing.T) *Resource {
	value := &Resource{}
	t.Cleanup(func() {
		if value != nil { return }
		_ = value.Close()
	})
	return value
}

func Late(t *testing.T, skip bool) *Resource {
	value := &Resource{}
	t.Cleanup(func() {
		if skip { return }
		_ = value.Close()
	})
	return value
}

func AfterPanic(t *testing.T) *Resource {
	value := &Resource{}
	t.Cleanup(func() {
		panic("stop")
		_ = value.Close()
	})
	return value
}
`,
	)
	ctx := context.Background()
	noReturns := newNoReturnAnalysis(ctx, []*packages.Package{package_}, nil)
	analysis := newManagedResultAnalysis(
		ctx,
		[]*packages.Package{package_},
		nil,
		noReturns,
		newReturnStateAnalysis(ctx, nil, nil, noReturns),
	)
	analysis.buildAll()

	// A path that exists only while the value is nil needs no close.
	for _, name := range []string{"NilGuarded", "NilReturn"} {
		if !managedResultForTest(analysis, package_, name, 0) {
			t.Fatalf("%s result is not cleanup-managed", name)
		}
	}
	// Every other path must still close the value.
	for _, name := range []string{"Conditional", "NonNilOnly", "Late", "AfterPanic"} {
		if managedResultForTest(analysis, package_, name, 0) {
			t.Fatalf("%s result is unexpectedly cleanup-managed", name)
		}
	}
}

func managedResultForTest(
	analysis *managedResultAnalysis,
	package_ *packages.Package,
	name string,
	index int,
) bool {
	function, _ := package_.Types.Scope().Lookup(name).(*types.Func)
	_, managed := analysis.summaries[function][index]
	return managed
}

func TestManagedResultAnalysisAcceptsCleanupOnEveryNonNilPath(t *testing.T) {
	t.Parallel()

	package_ := returnStateTestPackage(
		t,
		`package fixture

import (
	"errors"
	"testing"
)

type Resource struct{}

func (*Resource) Close() error { return nil }

func Open(fail bool) (*Resource, error) {
	if fail { return nil, errors.New("unavailable") }
	return &Resource{}, nil
}

func OpenPartial(fail bool) (*Resource, error) {
	if fail { return &Resource{}, errors.New("partial") }
	return &Resource{}, nil
}

func (*Resource) handshake() error { return nil }

func OpenDeferred(fail bool) (value *Resource, err error) {
	defer func() {
		if err == nil && value.handshake() != nil { err = errors.New("handshake") }
	}()
	if fail { return nil, errors.New("unavailable") }
	return &Resource{}, nil
}

func OpenRecovered(fail bool) (value *Resource, err error) {
	defer func() {
		if recover() != nil { err = errors.New("panic") }
	}()
	if fail { return nil, errors.New("unavailable") }
	value = &Resource{}
	_ = value.handshake()
	return value, nil
}

func OpenCount() (*Resource, int) { return &Resource{}, 1 }

func NonNilGuard(t *testing.T) (*Resource, error) {
	value, err := Open(false)
	if value != nil { t.Cleanup(func() { _ = value.Close() }) }
	return value, err
}

func NilEarlyReturn(t *testing.T) (*Resource, error) {
	value, err := Open(false)
	if value == nil { return value, err }
	t.Cleanup(func() { _ = value.Close() })
	return value, nil
}

func NilLiteralReturn(t *testing.T) (*Resource, error) {
	value, err := Open(false)
	if err != nil { return nil, err }
	t.Cleanup(func() { _ = value.Close() })
	return value, nil
}

func ErrorGuard(t *testing.T) (*Resource, error) {
	spare, _ := Open(true)
	value, err := Open(false)
	if err == nil { t.Cleanup(func() { _ = value.Close() }) }
	_ = spare
	return value, err
}

func ErrorEarlyReturn(t *testing.T) (*Resource, error) {
	value, err := Open(false)
	if err != nil { return value, err }
	t.Cleanup(func() { _ = value.Close() })
	return value, nil
}

func PartialErrorGuard(t *testing.T) (*Resource, error) {
	value, err := OpenPartial(true)
	if err == nil { t.Cleanup(func() { _ = value.Close() }) }
	return value, err
}

func OpenReplaced(fail bool) (value *Resource, err error) {
	defer func() {
		if value == nil { value = &Resource{} }
	}()
	if fail { return nil, errors.New("unavailable") }
	return &Resource{}, nil
}

func ReplacedErrorGuard(t *testing.T) (*Resource, error) {
	value, err := OpenReplaced(false)
	if err == nil { t.Cleanup(func() { _ = value.Close() }) }
	return value, err
}

func DeferredErrorGuard(t *testing.T) (*Resource, error) {
	value, err := OpenDeferred(false)
	if err == nil { t.Cleanup(func() { _ = value.Close() }) }
	return value, err
}

func RecoveredErrorGuard(t *testing.T) (*Resource, error) {
	value, err := OpenRecovered(false)
	if err == nil { t.Cleanup(func() { _ = value.Close() }) }
	return value, err
}

func DeferredReplacement(t *testing.T) (value *Resource, err error) {
	defer func() {
		if err != nil { value = &Resource{} }
	}()
	native, err := Open(false)
	if err != nil { return nil, err }
	t.Cleanup(func() { _ = native.Close() })
	return native, nil
}

func UnrelatedGuard(t *testing.T, register bool) (*Resource, error) {
	value, err := Open(false)
	if register { t.Cleanup(func() { _ = value.Close() }) }
	return value, err
}

func OtherNilGuard(t *testing.T, other *Resource) (*Resource, error) {
	value, err := Open(false)
	if other != nil { t.Cleanup(func() { _ = value.Close() }) }
	return value, err
}

func ReassignedError(t *testing.T) (*Resource, error) {
	value, err := Open(false)
	err = errors.New("replaced")
	if err == nil { t.Cleanup(func() { _ = value.Close() }) }
	return value, err
}

func setError(err *error) { *err = errors.New("replaced") }

func AddressedError(t *testing.T) (*Resource, error) {
	value, err := Open(false)
	setError(&err)
	if err == nil { t.Cleanup(func() { _ = value.Close() }) }
	return value, err
}

func DynamicOpen(t *testing.T, open func(bool) (*Resource, error)) (*Resource, error) {
	value, err := open(false)
	if err == nil { t.Cleanup(func() { _ = value.Close() }) }
	return value, err
}

func ParallelDefinition(t *testing.T) (*Resource, error) {
	value, err := &Resource{}, error(nil)
	if err == nil { t.Cleanup(func() { _ = value.Close() }) }
	return value, err
}

func IndexDefinition(t *testing.T, values map[string]*Resource) *Resource {
	value, ok := values["key"]
	if ok { t.Cleanup(func() { _ = value.Close() }) }
	return value
}

func CountedDefinition(t *testing.T) *Resource {
	value, count := OpenCount()
	if count == 0 { t.Cleanup(func() { _ = value.Close() }) }
	return value
}
`,
	)
	ctx := context.Background()
	packages_ := []*packages.Package{package_}
	noReturns := newNoReturnAnalysis(ctx, packages_, nil)
	returnStates := newReturnStateAnalysis(ctx, packages_, nil, noReturns)
	analysis := newManagedResultAnalysis(ctx, packages_, nil, noReturns, returnStates)
	analysis.buildAll()
	// Nilness and nil-error-wrap read the same facts as the error guards.
	for _, name := range []string{"OpenDeferred", "OpenRecovered", "OpenReplaced"} {
		if got := returnStateForTest(returnStates, package_, name);
			got != (rules.ReturnStateSummary{}) {
			t.Fatalf("%s summary = %#v, want unknown", name, got)
		}
	}
	withoutFacts := newManagedResultAnalysis(
		ctx,
		packages_,
		nil,
		noReturns,
		newReturnStateAnalysis(ctx, nil, nil, noReturns),
	)
	withoutFacts.buildAll()
	withoutLocalFacts := newManagedResultAnalysis(
		ctx,
		packages_,
		nil,
		noReturns,
		newReturnStateAnalysis(ctx, nil, nil, noReturns),
	)
	withoutLocalFacts.buildAll()

	for _, name := range
		[]string{
			"NonNilGuard",
			"NilEarlyReturn",
			"NilLiteralReturn",
			"ErrorGuard",
			"ErrorEarlyReturn",
		} {
		if !managedResultForTest(analysis, package_, name, 0) {
			t.Fatalf("%s result is not cleanup-managed", name)
		}
	}
	for _, name := range
		[]string{
			"PartialErrorGuard",
			"DeferredErrorGuard",
			"RecoveredErrorGuard",
			"ReplacedErrorGuard",
			"DeferredReplacement",
			"UnrelatedGuard",
			"OtherNilGuard",
			"ReassignedError",
			"AddressedError",
			"DynamicOpen",
			"ParallelDefinition",
			"IndexDefinition",
			"CountedDefinition",
		} {
		if managedResultForTest(analysis, package_, name, 0) {
			t.Fatalf("%s result is unexpectedly cleanup-managed", name)
		}
	}
	for _, name := range []string{"ErrorGuard", "ErrorEarlyReturn"} {
		if managedResultForTest(withoutFacts, package_, name, 0) ||
			managedResultForTest(withoutLocalFacts, package_, name, 0) {
			t.Fatalf("%s result is cleanup-managed without error facts", name)
		}
	}
}

func TestManagedResultAnalysisSkipsNamedResultsDeferredCodeCanChange(t *testing.T) {
	t.Parallel()

	package_ := returnStateTestPackage(
		t,
		`package fixture

import (
	"errors"
	"testing"
)

type Resource struct{}

func (*Resource) Close() error { return nil }

type Pool []*Resource

func (Pool) Close() error { return nil }
func (pool *Pool) swap() { *pool = Pool{&Resource{}} }
func (pool Pool) peek() int { return len(pool) }

type Record struct{ resource *Resource }

type Inner struct{}

func (*Inner) reset() {}

type Holder struct{ *Inner }

func (Holder) Close() error { return nil }

func OpenRecovering(fail bool) (*Resource, error) {
	defer func() { _ = recover() }()
	if fail { return nil, errors.New("unavailable") }
	return &Resource{}, nil
}

func RecoveringErrorGuard(t *testing.T) (*Resource, error) {
	value, err := OpenRecovering(false)
	if err == nil { t.Cleanup(func() { _ = value.Close() }) }
	return value, err
}

func PromotedMethod(t *testing.T) (holder Holder) {
	defer holder.reset()
	native := Holder{&Inner{}}
	t.Cleanup(func() { _ = native.Close() })
	return native
}

func (Record) Close() error { return nil }

func Open(fail bool) (*Resource, error) {
	if fail { return nil, errors.New("unavailable") }
	return &Resource{}, nil
}

func RecoveredUnnamed(t *testing.T) *Resource {
	defer func() { _ = recover() }()
	native := &Resource{}
	t.Cleanup(func() { _ = native.Close() })
	return native
}

func RecoveredErrorGuard(t *testing.T) (*Resource, error) {
	defer func() { _ = recover() }()
	value, err := Open(false)
	if err == nil { t.Cleanup(func() { _ = value.Close() }) }
	return value, err
}

func RecoveredUnwritten(t *testing.T) (value *Resource) {
	defer func() { _ = recover() }()
	native := &Resource{}
	t.Cleanup(func() { _ = native.Close() })
	return native
}

func RecoveredNamed(t *testing.T) (value *Resource) {
	defer func() { _ = recover() }()
	value = &Resource{}
	native := &Resource{}
	t.Cleanup(func() { _ = native.Close() })
	return native
}

func RecoveredRanged(t *testing.T, values []*Resource) (value *Resource) {
	defer func() { _ = recover() }()
	for _, value = range values {}
	native := &Resource{}
	t.Cleanup(func() { _ = native.Close() })
	return native
}

func PointerMethod(t *testing.T) (pool Pool) {
	defer pool.swap()
	native := Pool{}
	t.Cleanup(func() { _ = native.Close() })
	return native
}

func ValueMethod(t *testing.T) (pool Pool) {
	defer pool.peek()
	native := Pool{}
	t.Cleanup(func() { _ = native.Close() })
	return native
}

func FieldSelection(t *testing.T) (record Record) {
	defer println(record.resource)
	native := Record{}
	t.Cleanup(func() { _ = native.Close() })
	return native
}
`,
	)
	ctx := context.Background()
	packages_ := []*packages.Package{package_}
	noReturns := newNoReturnAnalysis(ctx, packages_, nil)
	analysis := newManagedResultAnalysis(
		ctx,
		packages_,
		nil,
		noReturns,
		newReturnStateAnalysis(ctx, packages_, nil, noReturns),
	)
	analysis.buildAll()

	// A recovered panic returns the zero value of a result that only
	// returns write, which needs no cleanup, and no local variable.
	for _, name := range
		[]string{
			"RecoveredUnnamed",
			"RecoveredUnwritten",
			"RecoveredErrorGuard",
			"RecoveringErrorGuard",
			"ValueMethod",
			"PromotedMethod",
			"FieldSelection",
		} {
		if !managedResultForTest(analysis, package_, name, 0) {
			t.Fatalf("%s result is not cleanup-managed", name)
		}
	}
	for _, name := range []string{"RecoveredNamed", "RecoveredRanged", "PointerMethod"} {
		if managedResultForTest(analysis, package_, name, 0) {
			t.Fatalf("%s result is unexpectedly cleanup-managed", name)
		}
	}
}

func TestManagedResultAnalysisRequiresReturnStates(t *testing.T) {
	t.Parallel()

	defer func() {
		if got := recover();
			got != "managed result analysis requires a return-state analysis" {
			t.Fatalf("missing return states panic = %#v", got)
		}
	}()
	newManagedResultAnalysis(context.Background(), nil, nil, nil, nil)
}

func TestManagedResultAnalysisSkipsNamedResultsNamedRecoverHandlersChange(t *testing.T) {
	t.Parallel()

	package_ := returnStateTestPackage(
		t,
		`package fixture

import "testing"

type Resource struct{}

func (*Resource) Close() error { return nil }

func handler() { _ = recover() }
func cleanup() {}
func factory() func() { return handler }

func HandlerNamed(t *testing.T) (value *Resource) {
	defer handler()
	value = &Resource{}
	native := &Resource{}
	t.Cleanup(func() { _ = native.Close() })
	return native
}

func FactoryNamed(t *testing.T) (value *Resource) {
	defer factory()()
	value = &Resource{}
	native := &Resource{}
	t.Cleanup(func() { _ = native.Close() })
	return native
}

func HandlerUnwritten(t *testing.T) (value *Resource) {
	defer handler()
	native := &Resource{}
	t.Cleanup(func() { _ = native.Close() })
	return native
}

func CleanupNamed(t *testing.T) (value *Resource) {
	defer cleanup()
	value = &Resource{}
	native := &Resource{}
	t.Cleanup(func() { _ = native.Close() })
	return native
}
`,
	)
	ctx := context.Background()
	packages_ := []*packages.Package{package_}
	noReturns := newNoReturnAnalysis(ctx, packages_, nil)
	facts := newNativeEffectFacts()
	facts.addRecoverHandlers(packages_)
	// A handler in this package comes from its declaration; one in
	// another package comes from the facts alone.
	for source, returnStates := range
		map[string]*returnStateAnalysis{
			"declarations": newReturnStateAnalysis(ctx, packages_, nil, noReturns),
			"facts": newReturnStateAnalysis(ctx, nil, facts, nil),
		} {
		analysis := newManagedResultAnalysis(ctx, packages_, nil, noReturns, returnStates)
		analysis.buildAll()
		for _, name := range []string{"HandlerUnwritten", "CleanupNamed"} {
			if !managedResultForTest(analysis, package_, name, 0) {
				t.Errorf("%s result is not cleanup-managed from %s", name, source)
			}
		}
		for _, name := range []string{"HandlerNamed", "FactoryNamed"} {
			if managedResultForTest(analysis, package_, name, 0) {
				t.Errorf(
					"%s result is unexpectedly cleanup-managed from %s",
					name,
					source,
				)
			}
		}
	}
}

func TestManagedResultAnalysisSkipsNamedResultsRecoveredWritesChange(t *testing.T) {
	t.Parallel()

	package_ := returnStateTestPackage(
		t,
		`package fixture

import (
	"errors"
	"testing"
)

type Resource struct{}

func (*Resource) Close() error { return nil }

type Record struct{ resource *Resource }

func (Record) Close() error { return nil }

type Nested struct{ record Record }

func (Nested) Close() error { return nil }

type Batch [1]*Resource

func (Batch) Close() error { return nil }

type Pool []*Resource

func (Pool) Close() error { return nil }

type Handle int

func (Handle) Close() error { return nil }

type Inner struct{ resource *Resource }

type Holder struct{ *Inner }

func (Holder) Close() error { return nil }

func FieldWrite(t *testing.T) (record Record) {
	defer func() { _ = recover() }()
	record.resource = &Resource{}
	native := Record{}
	t.Cleanup(func() { _ = native.Close() })
	return native
}

func NestedFieldWrite(t *testing.T) (nested Nested) {
	defer func() { _ = recover() }()
	(nested.record).resource = &Resource{}
	native := Nested{}
	t.Cleanup(func() { _ = native.Close() })
	return native
}

func IndexWrite(t *testing.T) (batch Batch) {
	defer func() { _ = recover() }()
	batch[0] = &Resource{}
	native := Batch{}
	t.Cleanup(func() { _ = native.Close() })
	return native
}

func RangedIndexWrite(t *testing.T, resources []*Resource) (batch Batch) {
	defer func() { _ = recover() }()
	for _, batch[0] = range resources {}
	native := Batch{}
	t.Cleanup(func() { _ = native.Close() })
	return native
}

func Incremented(t *testing.T) (handle Handle) {
	defer func() { _ = recover() }()
	handle++
	native := Handle(0)
	t.Cleanup(func() { _ = native.Close() })
	return native
}

func Decremented(t *testing.T) (handle Handle) {
	defer func() { _ = recover() }()
	handle--
	native := Handle(0)
	t.Cleanup(func() { _ = native.Close() })
	return native
}

func FieldRead(t *testing.T) (record Record) {
	defer func() { _ = recover() }()
	_ = record.resource
	native := Record{}
	t.Cleanup(func() { _ = native.Close() })
	return native
}

func OtherFieldWrite(t *testing.T) (record Record) {
	defer func() { _ = recover() }()
	var other Record
	other.resource = &Resource{}
	native := other
	t.Cleanup(func() { _ = native.Close() })
	return native
}

func OtherIncrement(t *testing.T) (handle Handle) {
	defer func() { _ = recover() }()
	other := Handle(0)
	other++
	native := Handle(0)
	t.Cleanup(func() { _ = native.Close() })
	return native
}

func PromotedPointerFieldWrite(t *testing.T) (holder Holder) {
	defer func() { _ = recover() }()
	holder.resource = &Resource{}
	native := Holder{}
	t.Cleanup(func() { _ = native.Close() })
	return native
}

func SliceIndexWrite(t *testing.T) (pool Pool) {
	defer func() { _ = recover() }()
	pool[0] = &Resource{}
	native := Pool{}
	t.Cleanup(func() { _ = native.Close() })
	return native
}

func QualifiedWrite(t *testing.T) (record Record) {
	defer func() { _ = recover() }()
	errors.ErrUnsupported = nil
	native := Record{}
	t.Cleanup(func() { _ = native.Close() })
	return native
}

type Slot struct{ resource *Resource }

func (slot *Slot) Set() { slot.resource = &Resource{} }

type Outer struct{ slot Slot }

func (Outer) Close() error { return nil }

func FieldMethod(t *testing.T) (outer Outer) {
	defer func() { _ = recover() }()
	outer.slot.Set()
	native := Outer{}
	t.Cleanup(func() { _ = native.Close() })
	return native
}

func DeferredFieldMethod(t *testing.T) (outer Outer) {
	defer outer.slot.Set()
	native := Outer{}
	t.Cleanup(func() { _ = native.Close() })
	return native
}

func FieldAddress(t *testing.T) (outer Outer) {
	defer func() { _ = recover() }()
	resource := &outer.slot.resource
	*resource = &Resource{}
	native := Outer{}
	t.Cleanup(func() { _ = native.Close() })
	return native
}

type Counter struct{ count int }

func (Counter) Close() error { return nil }

func FieldIncremented(t *testing.T) (counter Counter) {
	defer func() { _ = recover() }()
	counter.count++
	native := Counter{}
	t.Cleanup(func() { _ = native.Close() })
	return native
}

type Counts [1]int

func (Counts) Close() error { return nil }

func ElementIncremented(t *testing.T) (counts Counts) {
	defer func() { _ = recover() }()
	counts[0]++
	native := Counts{}
	t.Cleanup(func() { _ = native.Close() })
	return native
}

type Closer interface {
	~[1]*Resource
	Close() error
}

func GenericIndexWrite[T Closer](t *testing.T) (batch T) {
	defer func() { _ = recover() }()
	batch[0] = &Resource{}
	native := T{}
	t.Cleanup(func() { _ = native.Close() })
	return native
}

func GenericUnwritten[T Closer](t *testing.T) (batch T) {
	defer func() { _ = recover() }()
	native := T{}
	t.Cleanup(func() { _ = native.Close() })
	return native
}
`,
	)
	ctx := context.Background()
	packages_ := []*packages.Package{package_}
	noReturns := newNoReturnAnalysis(ctx, packages_, nil)
	analysis := newManagedResultAnalysis(
		ctx,
		packages_,
		nil,
		noReturns,
		newReturnStateAnalysis(ctx, packages_, nil, noReturns),
	)
	analysis.buildAll()

	// A recovered panic returns what a field, element or increment write
	// left in the result's own storage.
	for _, name := range
		[]string{
			"FieldWrite",
			"NestedFieldWrite",
			"IndexWrite",
			"RangedIndexWrite",
			"Incremented",
			"Decremented",
			"FieldMethod",
			"DeferredFieldMethod",
			"FieldAddress",
			"FieldIncremented",
			"ElementIncremented",
			"GenericIndexWrite",
		} {
		if managedResultForTest(analysis, package_, name, 0) {
			t.Fatalf("%s result is unexpectedly cleanup-managed", name)
		}
	}
	// A write through a pointer or slice of a zero result panics, and
	// reads or writes of other variables leave the result alone.
	for _, name := range
		[]string{
			"FieldRead",
			"OtherFieldWrite",
			"OtherIncrement",
			"PromotedPointerFieldWrite",
			"SliceIndexWrite",
			"QualifiedWrite",
			"GenericUnwritten",
		} {
		if !managedResultForTest(analysis, package_, name, 0) {
			t.Fatalf("%s result is not cleanup-managed", name)
		}
	}
}

func TestManagedResultAnalysisAcceptsResourceSharingReceiverCopies(t *testing.T) {
	t.Parallel()

	package_ := returnStateTestPackage(
		t,
		`package fixture

import (
	"errors"
	"unsafe"
)

type Inner struct{ depth int }

type Resource struct {
	Inner
	name string
	count int
	next *Resource
	handle uintptr
	raw unsafe.Pointer
}

func (*Resource) Close() error { return nil }

func (r Resource) WithName(name string) *Resource {
	peer := r
	peer.name = name
	return &peer
}

func (r *Resource) WithCount() (*Resource, error) {
	if r == nil { return nil, errors.New("missing") }
	peer := *r
	peer.count = 3
	return &peer, nil
}

func (Resource) Unnamed() *Resource { return &Resource{} }

func (r Resource) BareReturn() (result *Resource) {
	result = &r
	return
}

func (r Resource) Field() *Resource { return r.next }

func (r Resource) Composite() *Resource { return &Resource{} }

func (r Resource) TwoPeers(first bool) *Resource {
	left := r
	right := r
	if first { return &left }
	return &right
}

func (r Resource) MutatedReceiver() *Resource {
	r.next = nil
	peer := r
	return &peer
}

func (r *Resource) ComparedWithOther(other *Resource) *Resource {
	if r == other { return nil }
	peer := *r
	return &peer
}

func (r Resource) CopiedTwice() *Resource {
	other := r
	peer := other
	return &peer
}

func (r Resource) PointerParameter(next *Resource) *Resource {
	peer := r
	peer.next = next
	return &peer
}

func (r Resource) LocalValue() *Resource {
	name := "local"
	peer := r
	peer.name = name
	return &peer
}

func keep(value *Resource) {}

func (r Resource) PeerAddressed() *Resource {
	peer := r
	keep(&peer)
	return &peer
}

func keepValue(value Resource) {}

func (r Resource) PeerPassed() *Resource {
	peer := r
	keepValue(peer)
	return &peer
}

func (r Resource) PeerRead() *Resource {
	peer := r
	_ = peer.name
	return &peer
}

func (r Resource) ParameterPeer(peer Resource) *Resource { return &peer }

func (r Resource) ClosureReturn() *Resource {
	peer := r
	escape := func() *Resource { return &peer }
	keep(escape())
	return &peer
}

func (r *Resource) Fresh() *Resource {
	fresh := Resource{next: &Resource{}}
	return &fresh
}

func dial() (Resource, error) { return Resource{}, nil }

func (r *Resource) Dialed() *Resource {
	peer, _ := dial()
	return &peer
}

func (_ Resource) Blank() *Resource {
	peer := Resource{}
	return &peer
}

func (r Resource) ReassignedParameter(count int) *Resource {
	count++
	peer := r
	peer.count = count
	return &peer
}

func (r Resource) Raw(raw unsafe.Pointer) *Resource {
	peer := r
	peer.raw = raw
	return &peer
}

func (r Resource) Promoted(depth int) *Resource {
	peer := r
	peer.depth = depth
	return &peer
}

func (r Resource) Handle(handle uintptr) *Resource {
	peer := r
	peer.handle = handle
	return &peer
}
`,
	)
	ctx := context.Background()
	packages_ := []*packages.Package{package_}
	noReturns := newNoReturnAnalysis(ctx, packages_, nil)
	analysis := newManagedResultAnalysis(
		ctx,
		packages_,
		nil,
		noReturns,
		newReturnStateAnalysis(ctx, nil, nil, noReturns),
	)
	analysis.buildAll()

	resource, _ := package_.Types.Scope().Lookup("Resource").(*types.TypeName)
	managed := func(name string) bool {
		method, _, _ := types.LookupFieldOrMethod(
			types.NewPointer(resource.Type()),
			true,
			package_.Types,
			name,
		)
		function, _ := method.(*types.Func)
		if _, managed := analysis.summaries[function][0]; managed {
			t.Fatalf("%s receiver copy is recorded as cleanup-managed", name)
		}
		_, found := analysis.receiverCopies[function][0]
		return found
	}
	for _, name := range []string{"WithName", "WithCount"} {
		if !managed(name) {
			t.Fatalf("%s result is not a resource-sharing receiver copy", name)
		}
	}
	for _, name := range
		[]string{
			"Unnamed",
			"BareReturn",
			"Field",
			"Composite",
			"TwoPeers",
			"MutatedReceiver",
			"ComparedWithOther",
			"CopiedTwice",
			"PointerParameter",
			"LocalValue",
			"PeerAddressed",
			"PeerPassed",
			"PeerRead",
			"ParameterPeer",
			"ClosureReturn",
			"Fresh",
			"Dialed",
			"Blank",
			"ReassignedParameter",
			"Handle",
			"Raw",
			"Promoted",
		} {
		if managed(name) {
			t.Fatalf("%s result is unexpectedly a resource-sharing receiver copy", name)
		}
	}
}
