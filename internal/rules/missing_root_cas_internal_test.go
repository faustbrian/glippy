package rules

import (
	"testing"

	"golang.org/x/tools/go/callgraph"
	"golang.org/x/tools/go/ssa"
)

func TestCalledFromProgramStopsAtWrapperCycles(t *testing.T) {
	t.Parallel()

	// A synthetic wrapper without a package whose only caller is itself
	// never reaches program code.
	wrapper := &callgraph.Node{Func: &ssa.Function{}}
	wrapper.In = []*callgraph.Edge{{Caller: wrapper, Callee: wrapper}}
	if calledFromProgram(wrapper) {
		t.Fatal("a wrapper cycle counts as program code")
	}
}
