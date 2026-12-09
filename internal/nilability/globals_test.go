package nilability

import "testing"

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
