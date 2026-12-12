package nilability

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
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

// TestGlobalStatesIgnoreTestFileStores checks that a store from a _test.go
// file does not change the state of a variable a non-test file declares,
// so production code and test code read the same state in every variant
// (DEVELOP-7174). A variable a test file declares keeps its test stores.
func TestGlobalStatesIgnoreTestFileStores(t *testing.T) {
	production := testPrelude +
		`
var shared = &T{}
var unset *T
func silentProductionReader() int { return shared.f }
func reportedUnsetReader() int { return unset.f }
`
	test := `package p

var testOwned = &T{}
var testInitialized *T

func init() {
	unset = &T{}
	testInitialized = &T{}
}
func resetForTest() { shared = nil; testOwned = nil }
func silentTestReader() int { return shared.f }
func reportedTestOwned() int { return testOwned.f }

func silentTestInitialized() int { return testInitialized.f }
`
	fileSet := token.NewFileSet()
	var files []*ast.File
	for name, source := range map[string]string{"p.go": production, "p_test.go": test} {
		file, err := parser.ParseFile(fileSet, name, source, parser.SkipObjectResolution)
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
	solved := NewPackage(pkg, Config{})
	for name, reported := range
		map[string]bool{
			"silentProductionReader": false,
			"reportedUnsetReader": true,
			"silentTestReader": false,
			"reportedTestOwned": true,
			"silentTestInitialized": false,
		} {
		function := pkg.Func(name)
		if function == nil {
			t.Fatalf("no function %s", name)
		}
		if got := len(solved.Function(function).Sinks()) > 0; got != reported {
			t.Errorf("%s reports %v, want %v", name, got, reported)
		}
	}
}
