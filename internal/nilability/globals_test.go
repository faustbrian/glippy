package nilability

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"maps"
	"slices"
	"testing"

	"golang.org/x/tools/go/ssa"
	"golang.org/x/tools/go/ssa/ssautil"
)

// TestGlobalStates checks which reads of package variables report.
func TestGlobalStates(t *testing.T) {
	body := `
var uninitialized *T
var storedFirst *T
var initialized *T
var reset = &T{}
var hook func() *T
var addressed *T
var copied = uninitialized
var logger = &T{}
var tmpl *T
var cache *T
var opaque = hook()

func init() {
	initialized = &T{}
	var err error
	tmpl, err = load()
	if err != nil {
		panic(err)
	}
}
func take(p **T) {}
func clear() { reset = nil }
func load() (*T, error) { if c { return nil, errFailed }; return &T{}, nil }
func SetLogger(l *T) { logger = l }
var db *T
func setup() { db = &T{} }
func silentStoredOutsideInit() int { return db.f }
func reportedNilThenMaybeSet() int { cache = nil; if c { cache = &T{} }; return cache.f }
var conn *T
func open() { conn = &T{} }
func reportedReadThenMaybeNil() int { if conn == nil { return 0 }; if c { conn = nil }; return conn.f }
func dropCache() { cache = nil }

type failed struct{}
func (failed) Error() string { return "" }
var errFailed error = failed{}

func reportedUninitialized() int { return uninitialized.f }
func silentInitialized() int { return initialized.f }
func reportedReset() int { return reset.f }
func silentStoredFirst() int { storedFirst = &T{}; return storedFirst.f }
func reportedStoredThenCall() int { reset = &T{}; clear(); return reset.f }
func silentFunctionVariable() int { return hook().f }
func silentAddressTaken() int { take(&addressed); return addressed.f }
func reportedCopied() int { return copied.f }
func silentSetter() int { return logger.f }
func silentGuardedInit() int { return tmpl.f }
func silentLazy() int { if cache == nil { cache = &T{} }; return cache.f }
func silentUnknownJoinedWithParameter(p *T) int { x := p; if c { x = opaque }; return x.f }
func maybe() *T { if c { return nil }; return &T{} }
func silentCheckedAfterStore() int {
	v := maybe()
	cache = &T{}
	if c {
		cache = v
	}
	if v == nil {
		return 0
	}
	return cache.f
}
`
	solved, pkg := solveTest(t, body, Config{})
	for name, reported := range
		map[string]bool{
			"reportedUninitialized": true,
			"silentInitialized": false,
			"reportedReset": true,
			"silentStoredFirst": false,
			"reportedStoredThenCall": true,
			"silentFunctionVariable": false,
			"silentAddressTaken": false,
			"reportedCopied": true,
			"silentSetter": false,
			"silentGuardedInit": false,
			"silentLazy": false,
			"silentStoredOutsideInit": false,
			"reportedNilThenMaybeSet": true,
			"reportedReadThenMaybeNil": true,
			"silentUnknownJoinedWithParameter": false,
			"silentCheckedAfterStore": false,
		} {
		function := pkg.Func(name)
		if function == nil {
			t.Fatalf("no function %s", name)
		}
		sinks := solved.Function(function).Sinks()
		if got := len(sinks) > 0; got != reported {
			t.Errorf("%s reports %v, want %v", name, got, reported)
		}
	}
}

// TestGlobalSummaries checks that a function returning a package variable
// carries its state to its callers.
func TestGlobalSummaries(t *testing.T) {
	body := `
var none *T
var some = &T{}
func getNone() *T { return none }
func getSome() *T { return some }
var chained = getNone()
func getChained() *T { return chained }
func reportedThroughSecondRound() int { return getChained().f }
var chainedAgain = getChained()
func getChainedAgain() *T { return chainedAgain }
// Past the two rounds the summary stays Unknown, which misses the finding
// rather than adding a false one.
func silentPastTheRounds() int { return getChainedAgain().f }
type S struct{}
func (S) get() *T { return none }
func reportedThroughMethodValue() int { g := S{}.get; return g().f }
func reportedThroughMethodExpression() int { return S.get(S{}).f }
func reportedThroughSummary() int { return getNone().f }
func silentThroughSummary() int { return getSome().f }
func reportedThroughChain() int { return chained.f }
`
	solved, pkg := solveTest(t, body, Config{})
	if got := summaryOf(t, solved, pkg, "getNone").Results[0].State; got != ResultMayNil {
		t.Errorf("getNone result = %v, want may-nil", got)
	}
	if got := summaryOf(t, solved, pkg, "getSome").Results[0].State; got != ResultNonNil {
		t.Errorf("getSome result = %v, want non-nil", got)
	}
	for name, reported := range
		map[string]bool{
			"reportedThroughSummary": true,
			"silentThroughSummary": false,
			"reportedThroughChain": true,
			"reportedThroughSecondRound": true,
			"silentPastTheRounds": false,
			"reportedThroughMethodValue": true,
			"reportedThroughMethodExpression": true,
		} {
		if got := len(solved.Function(pkg.Func(name)).Sinks()) > 0; got != reported {
			t.Errorf("%s reports %v, want %v", name, got, reported)
		}
	}
}

// TestGlobalStatesIgnoreTestFiles checks that a variable a non-test file
// declares has, in the test variant, the state the ordinary variant gives
// it, whatever the test files store, take the address of or run during
// initialization (DEVELOP-7174). A variable only test files set is
// Unknown, and one a test file declares keeps its test stores.
func TestGlobalStatesIgnoreTestFiles(t *testing.T) {
	production := testPrelude +
		`
var shared = &T{}
var configured *T
func Setup() { configured = &T{} }
var addressed = &T{}
var seeded *T
func seed() { seeded = &T{} }
var seam *T
var passed = &T{}
var boxed = &T{}
var boxedInit = &T{}
var iterated *T
func iterate(yield func() bool) { iterated = &T{} }
func take(p **T) {}
func silentProductionReader() int { return shared.f }
`
	test := `package p

var testOwned = &T{}
var testInitialized *T
var hold **T

func init() {
	for range iterate {
	}
	configured = nil
	testInitialized = &T{}
	seed()
	seam = &T{}
	hold = &addressed
}
func resetForTest() { shared = nil; testOwned = nil }
func useAddress() { take(&passed) }
func keep(v any) {}
func useAny() { keep(&boxed) }
func kept(v any) bool { return v != nil }
var keptInit = kept(&boxedInit)
func silentTestReader() int { return shared.f }
func silentSeamReader() int { return seam.f }
func reportedTestOwned() int { return testOwned.f }
func silentTestInitialized() int { return testInitialized.f }
`
	ordinary, _ := buildGlobalsPackage(t, map[string]string{"p.go": production})
	variant, pkg := buildGlobalsPackage(
		t,
		map[string]string{"p.go": production, "p_test.go": test},
	)
	for _, name := range
		[]string{
			"shared",
			"configured",
			"addressed",
			"seeded",
			"passed",
			"boxed",
			"boxedInit",
			"iterated",
		} {
		want, wantKnown := ordinary.GlobalState(ordinaryGlobal(t, ordinary, name))
		got, gotKnown := variant.GlobalState(pkg.Var(name))
		if got.State != want.State || gotKnown != wantKnown {
			t.Errorf(
				"%s is %s (%v) in the test variant, want the ordinary %s (%v)",
				name,
				got.State,
				gotKnown,
				want.State,
				wantKnown,
			)
		}
	}
	if got, _ := variant.GlobalState(pkg.Var("seam")); got.State != Unknown {
		t.Errorf("seam is %s, want Unknown", got.State)
	}
	for name, reported := range
		map[string]bool{
			"silentProductionReader": false,
			"silentTestReader": false,
			"silentSeamReader": false,
			"reportedTestOwned": true,
			"silentTestInitialized": false,
		} {
		function := pkg.Func(name)
		if function == nil {
			t.Fatalf("no function %s", name)
		}
		if got := len(variant.Function(function).Sinks()) > 0; got != reported {
			t.Errorf("%s reports %v, want %v", name, got, reported)
		}
	}
}

// buildGlobalsPackage builds and solves one package from named files.
func buildGlobalsPackage(t *testing.T, sources map[string]string) (*Package, *ssa.Package) {
	t.Helper()
	fileSet := token.NewFileSet()
	var files []*ast.File
	for _, name := range slices.Sorted(maps.Keys(sources)) {
		file, err := parser.ParseFile(
			fileSet,
			name,
			sources[name],
			parser.SkipObjectResolution,
		)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, file)
	}
	pkg, _, err := ssautil.BuildPackage(
		&types.Config{Importer: importer.Default()},
		fileSet,
		types.NewPackage("example.com/p", "p"),
		files,
		ssa.SanityCheckFunctions,
	)
	if err != nil {
		t.Fatal(err)
	}
	return NewPackage(pkg, Config{}), pkg
}

// ordinaryGlobal returns a package variable of a solved package by name.
func ordinaryGlobal(t *testing.T, solved *Package, name string) *ssa.Global {
	t.Helper()
	global := solved.pkg.Var(name)
	if global == nil {
		t.Fatalf("no variable %s", name)
	}
	return global
}
