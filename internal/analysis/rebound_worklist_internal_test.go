package analysis

import (
	"fmt"
	"go/ast"
	"strings"
	"testing"
)

// reboundChain declares a receiver chain and a parameter chain of length
// links, each link delegating to the next and the last losing the value.
// The first link is declared first, so a pass in declaration order
// learns one link per pass.
func reboundChain(links int) string {
	var declarations strings.Builder
	for link := range links - 1 {
		fmt.Fprintf(
			&declarations,
			"func (value *resource) Chain%d() { value.Chain%d() }\n" +
				"func chain%d(value *resource) { chain%d(value) }\n",
			link,
			link + 1,
			link,
			link + 1,
		)
	}
	fmt.Fprintf(
		&declarations,
		"func (value *resource) Chain%d() { value.Forget() }\n" +
			"func chain%d(value *resource) { forget(value) }\n",
		links - 1,
		links - 1,
	)
	return declarations.String()
}

// reboundMarks returns the Rebound flag of every final summary.
func reboundMarks(analysis *parameterEffectAnalysis) map[summaryFrame]bool {
	marks := make(map[summaryFrame]bool)
	for _, definition := range analysis.ordered {
		if definition.receiverBuilt {
			marks[summaryFrame{definition: definition, index: -1}] = definition.
				receiver.
				Rebound
		}
		for index, summary := range definition.summaries {
			marks[summaryFrame{definition: definition, index: index}] = summary.Rebound
		}
	}
	return marks
}

// TestMarkReboundsWalksEachSummaryABoundedNumberOfTimes covers a
// delegation chain of 50 links: each summary is walked once, and again
// only when its callee is marked, rather than once per pass over a
// chain-deep fixpoint.
func TestMarkReboundsWalksEachSummaryABoundedNumberOfTimes(t *testing.T) {
	t.Parallel()

	const links = 50
	analysis, _, _ := reboundFixture(t, reboundChain(links), "")
	walked := 0
	for frame, rebound := range reboundMarks(analysis) {
		summary := frame.definition.receiver
		if frame.index >= 0 {
			summary = frame.definition.summaries[frame.index]
		}
		if summary.Known && summary.Always && !frame.definition.withheld {
			walked++
		}
		name := frame.definition.function.(*ast.FuncDecl).Name.Name
		if strings.HasPrefix(strings.ToLower(name), "chain") && !rebound {
			t.Errorf("%s summary %d is not rebound", name, frame.index)
		}
	}
	if walked < 2 * links {
		t.Fatalf("%d walkable summaries, want at least %d", walked, 2 * links)
	}
	if analysis.reboundWalks > 2 * walked {
		t.Fatalf(
			"markRebounds walked %d times over %d summaries, want at most %d",
			analysis.reboundWalks,
			walked,
			2 * walked,
		)
	}
}

// TestMarkReboundsMatchesTheFixpoint compares the worklist with a
// pass-until-unchanged fixpoint over chains, recursion and summaries
// that are never rebound.
func TestMarkReboundsMatchesTheFixpoint(t *testing.T) {
	t.Parallel()

	analysis, _, _ := reboundFixture(
		t,
		reboundChain(5) +
			"func (value *resource) Stop() { stop(value, false) }\n" +
			"func stop(value *resource, again bool) {\n" +
			"\tif again { value.Ping() } else { value.Stop() }\n\tvalue = nil\n}\n" +
			"func loop(value *resource, now bool) {\n" +
			"\tif now { loop(value, false); return }\n\tforget(value)\n}\n" +
			"func maybe(value *resource, now bool) {\n" +
			"\tif now { chain0(value) }\n}\n" +
			"func twice(value *resource) { lend(value); value.Chain0() }\n",
		"",
	)
	got := reboundMarks(analysis)
	for _, definition := range analysis.ordered {
		definition.receiver.Rebound = false
		for index, summary := range definition.summaries {
			summary.Rebound = false
			definition.summaries[index] = summary
		}
	}
	for changed := true; changed; {
		changed = false
		for _, definition := range analysis.ordered {
			if definition.receiverBuilt {
				changed = analysis.markRebound(
					definition,
					definition.signature.Recv(),
					&definition.receiver,
				) ||
					changed
			}
			for index, summary := range definition.summaries {
				if analysis.markRebound(
					definition,
					definition.signature.Params().At(index),
					&summary,
				) {
					definition.summaries[index] = summary
					changed = true
				}
			}
		}
	}
	want := reboundMarks(analysis)
	marked := 0
	for frame, rebound := range want {
		if rebound {
			marked++
		}
		if got[frame] != rebound {
			t.Errorf(
				"%s summary %d Rebound = %v, fixpoint %v",
				frame.definition.function.(*ast.FuncDecl).Name.Name,
				frame.index,
				got[frame],
				rebound,
			)
		}
	}
	if marked == 0 {
		t.Fatal("the fixpoint marked nothing")
	}
}
