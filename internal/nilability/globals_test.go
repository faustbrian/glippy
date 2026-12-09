package nilability

import "testing"

// TestGlobalStates checks which reads of package variables report.
func TestGlobalStates(t *testing.T) {
	body := `
var uninitialized *T
var initialized *T
var reset = &T{}
var hook func() *T
var addressed *T
var copied = uninitialized

func init() { initialized = &T{} }
func take(p **T) {}
func clear() { reset = nil }

func reportedUninitialized() int { return uninitialized.f }
func silentInitialized() int { return initialized.f }
func reportedReset() int { return reset.f }
func silentStoredFirst() int { uninitialized = &T{}; return uninitialized.f }
func reportedStoredFirstThenCall() int { uninitialized = &T{}; clear(); return uninitialized.f }
func silentFunctionVariable() int { return hook().f }
func silentAddressTaken() int { take(&addressed); return addressed.f }
func reportedCopied() int { return copied.f }
`
	solved, pkg := solveTest(t, body, Config{})
	for name, reported := range
		map[string]bool{
			"reportedUninitialized": true,
			"silentInitialized": false,
			"reportedReset": true,
			"silentStoredFirst": false,
			"reportedStoredFirstThenCall": true,
			"silentFunctionVariable": false,
			"silentAddressTaken": false,
			"reportedCopied": true,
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
