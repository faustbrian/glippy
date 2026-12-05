package rules

import (
	"fmt"
	"go/ast"
	"go/types"

	"golang.org/x/tools/go/cfg"
	"golang.org/x/tools/go/types/typeutil"
)

type exitAfterDeferRule struct{}

// NewExitAfterDeferRule constructs the rule for process exits that skip
// deferred calls registered earlier in the same function.
func NewExitAfterDeferRule() Rule {
	return exitAfterDeferRule{}
}

func (exitAfterDeferRule) Metadata() Metadata {
	return Metadata{
		ID: "exit-after-defer",
		Summary: "detects os.Exit and log.Fatal calls that skip earlier defers",
		Documentation: "os.Exit and the log.Fatal family end the process immediately without running deferred calls. When such a call is reachable after a defer statement in the same function, the deferred cleanup, such as flushing a writer, closing a file, stopping a signal handler, or releasing a lock, silently never runs. Return an error or exit code from a helper and call os.Exit from a function that holds no live defer.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireControlFlow,
		Categories: []Category{CategorySuspicious, CategoryCorrectness},
		KnownLimitations: []string{
			"Only exact os.Exit calls and log.Fatal, Fatalf, and Fatalln package or Logger method calls are recognized; helpers that exit on the caller's behalf are not followed.",
			"A defer counts when some control-flow path reaches the exit after the defer statement ran, including through loop back edges; a deferred exit registered after another defer is reported too, because deferred calls run last in, first out.",
			"Defers and exits inside nested function literals belong to that literal, which is checked as its own function, so an exit inside a deferred function literal is not reported even when it is registered after another defer.",
			"No fix is offered because restructuring the exit path is a program decision.",
		},
		Examples: []Example{
			{
				Title: "Exit from a function without live defers",
				Incorrect: "func main() {\n\tdefer stop()\n\tif err := serve(); err != nil {\n\t\tlog.Fatal(err)\n\t}\n}",
				Correct: "func main() {\n\tif err := run(); err != nil {\n\t\tlog.Fatal(err)\n\t}\n}\n\nfunc run() error {\n\tdefer stop()\n\treturn serve()\n}",
			},
		},
	}
}

func (exitAfterDeferRule) RunControlFlow(ctx *ControlFlowContext) ([]Finding, error) {
	if ctx == nil || ctx.Graph() == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("exit-after-defer requires a complete control-flow context")
	}
	info := ctx.Info()
	graph := ctx.Graph()
	// deferredBefore marks blocks that some path enters after a defer
	// statement has run.
	deferredBefore := make(map[*cfg.Block]bool)
	work := make([]*cfg.Block, 0)
	for _, block := range graph.Blocks {
		if !block.Live || !blockDefers(block) {
			continue
		}
		for _, successor := range block.Succs {
			if !deferredBefore[successor] {
				deferredBefore[successor] = true
				work = append(work, successor)
			}
		}
	}
	for len(work) > 0 {
		block := work[len(work) - 1]
		work = work[:len(work) - 1]
		for _, successor := range block.Succs {
			if !deferredBefore[successor] {
				deferredBefore[successor] = true
				work = append(work, successor)
			}
		}
	}
	findings := make([]Finding, 0)
	for _, block := range graph.Blocks {
		if !block.Live {
			continue
		}
		deferred := deferredBefore[block]
		for _, node := range block.Nodes {
			if !deferred {
				if _, isDefer := node.(*ast.DeferStmt); isDefer {
					deferred = true
				}
				continue
			}
			for _, call := range exitCalls(info, node) {
				range_, err := ctx.Range(call.expression)
				if err != nil {
					return nil, err
				}
				findings = append(
					findings,
					Finding{
						MessageKey: "exit-after-defer",
						Message: fmt.Sprintf(
							"%s exits without running the deferred calls registered earlier in this function",
							call.name,
						),
						Range: range_,
						Help: "return an error or exit code to a caller without live defers and exit there",
					},
				)
			}
			if _, isDefer := node.(*ast.DeferStmt); isDefer {
				deferred = true
			}
		}
	}
	return findings, nil
}

func blockDefers(block *cfg.Block) bool {
	for _, node := range block.Nodes {
		if _, isDefer := node.(*ast.DeferStmt); isDefer {
			return true
		}
	}
	return false
}

type exitCall struct {
	expression *ast.CallExpr
	name string
}

// exitCalls returns the process-exit calls a control-flow node evaluates or,
// for a defer statement, registers. A deferred exit runs before the defers
// registered earlier, so it skips them too. Calls inside function literals
// run in another function and are excluded.
func exitCalls(info *types.Info, node ast.Node) []exitCall {
	if deferred, isDefer := node.(*ast.DeferStmt); isDefer {
		node = deferred.Call
	}
	calls := make([]exitCall, 0)
	ast.Inspect(
		node,
		func(current ast.Node) bool {
			switch value := current.(type) {
			case *ast.FuncLit:
				return false
			case *ast.CallExpr:
				function := typeutil.StaticCallee(info, value)
				if processExitFunction(function) {
					name := function.Pkg().Name() + "." + function.Name()
					if signature, _ := function.Type().(*types.Signature);
						signature != nil && signature.Recv() != nil {
						name = "Logger." + function.Name()
					}
					calls = append(
						calls,
						exitCall{expression: value, name: name},
					)
				}
			}
			return true
		},
	)
	return calls
}
