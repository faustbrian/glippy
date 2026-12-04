package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"
)

type sleepInTestRule struct{}

// NewSleepInTestRule constructs the rule for tests that wait with
// time.Sleep.
func NewSleepInTestRule() Rule {
	return sleepInTestRule{}
}

func (sleepInTestRule) Metadata() Metadata {
	return Metadata{
		ID: "sleep-in-test",
		Summary: "detects tests that wait with time.Sleep",
		Documentation: "A test that sleeps to wait for something guesses how long it takes. Too short a sleep fails when the machine is loaded, as in CI under the race detector, and too long a sleep slows every run, so sleep-based tests are both flaky and slow. Wait for the event itself: receive from a channel the code signals, wait on a sync.WaitGroup, poll a condition with a deadline, or run the test inside testing/synctest, whose fake clock makes time.Sleep return as soon as every goroutine in the bubble is blocked.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetPedantic},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryMaintainability, CategorySuspicious},
		KnownLimitations: []string{
			"Only _test.go files are checked, and only direct calls to time.Sleep, not calls through a function value such as sleep := time.Sleep, made directly by a function or function literal with a *testing.T, *testing.F, or testing.TB parameter, such as a test, a subtest, a fuzz target, or a test helper. Sleeps started by a go statement or made in goroutines, handlers, fakes, and other function literals without a testing parameter simulate work rather than wait for it and are not reported, nor are sleeps in benchmarks, which usually model the measured work.",
			"Sleeps inside a function literal passed directly to synctest.Test, at any depth, are not reported, because they advance the bubble's fake clock. A sleep in a helper that only a synctest bubble calls, or in a literal bound to a variable before it is passed to synctest.Test, is still reported.",
			"A sleep inside a polling loop of the test function, a for loop with a condition or any for or range loop whose body can leave it early with a return, an unlabelled break outside nested loops, switches, and selects, or a labelled break, continue, or goto to a label outside the body other than a continue or goto to the loop's own label, is not reported, because it paces a loop that waits for a condition; whether that loop has a deadline is not checked, and a table loop that exits early hides its sleeps too. Other waits on wall-clock time, such as receiving from time.After or a time.Ticker, are not reported either.",
			"No fix is offered because what the test should wait for is a test decision.",
		},
		Examples: []Example{
			{
				Title: "Wait for the event instead of sleeping",
				Incorrect: "go worker.Start()\ntime.Sleep(100 * time.Millisecond)\nif !worker.Ready() {\n\tt.Fatal(\"worker not ready\")\n}",
				Correct: "go worker.Start()\nselect {\ncase <-worker.ReadyChan():\ncase <-time.After(5 * time.Second):\n\tt.Fatal(\"worker not ready\")\n}",
			},
		},
	}
}

func (sleepInTestRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil || ctx.File() == nil {
		return nil, fmt.Errorf("sleep-in-test requires type information and a source file")
	}
	file, _ := node.(*ast.File)
	if file == nil {
		return nil, fmt.Errorf("sleep-in-test requires a file")
	}
	if !strings.HasSuffix(ctx.File().Path(), "_test.go") {
		return nil, nil
	}
	info := ctx.Info()
	bubbles := synctestBubbles(info, file)
	findings := make([]Finding, 0)
	var stack []ast.Node
	var rangeErr error
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			if rangeErr != nil {
				return false
			}
			if node == nil {
				stack = stack[:len(stack) - 1]
				return true
			}
			if bubbles[node] {
				return false
			}
			stack = append(stack, node)
			call, _ := node.(*ast.CallExpr)
			if call == nil ||
				!exactPackageFunction(
					restrictionCallObject(info, call),
					"time",
					"Sleep",
				) ||
				!sleepWaitsInTest(info, stack) {
				return true
			}
			range_, err := ctx.Range(call)
			if err != nil {
				rangeErr = err
				return false
			}
			findings = append(
				findings,
				Finding{
					MessageKey: "sleep-in-test",
					Message: "test waits with time.Sleep, which is flaky under load and slows every run",
					Range: range_,
					Help: "wait for the event itself through a channel, a sync.WaitGroup, or a polled condition with a deadline, or run the test in testing/synctest",
				},
			)
			return true
		},
	)
	if rangeErr != nil {
		return nil, rangeErr
	}
	return findings, nil
}

// sleepWaitsInTest reports whether the innermost function around the call
// has a *testing.T, *testing.F, or testing.TB parameter, so the test itself
// is waiting. A call started by a go statement, or inside a polling loop of
// that function, does not make the test wait a guessed delay.
func sleepWaitsInTest(info *types.Info, stack []ast.Node) bool {
	for index := len(stack) - 1; index >= 0; index-- {
		var function *ast.FuncType
		switch value := stack[index].(type) {
		case *ast.GoStmt:
			return false
		case *ast.ForStmt:
			if value.Cond != nil || loopExits(value.Body, ownLabel(stack, index)) {
				return false
			}
			continue
		case *ast.RangeStmt:
			if loopExits(value.Body, ownLabel(stack, index)) {
				return false
			}
			continue
		case *ast.FuncDecl:
			function = value.Type
		case *ast.FuncLit:
			function = value.Type
		default:
			continue
		}
		_, kind, found := testingContextParameter(info, function)
		return found && kind != "B"
	}
	return false
}

// loopExits reports whether a loop body can leave the loop early, the shape
// of a loop that polls until a condition holds: a return, an unlabelled
// break outside nested loops, switches, and selects, a break to a label
// outside the body, or a continue or goto to a label outside the body other
// than the loop's own label, which only continue or restart the loop. Nested
// function literals are skipped.
func loopExits(body *ast.BlockStmt, own string) bool {
	inside := make(map[string]bool)
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if labeled, ok := node.(*ast.LabeledStmt); ok {
				inside[labeled.Label.Name] = true
			}
			_, literal := node.(*ast.FuncLit)
			return !literal
		},
	)
	found := false
	var walk func(node ast.Node, nested bool)
	walk = func(node ast.Node, nested bool) {
		ast.Inspect(
			node,
			func(child ast.Node) bool {
				if found || child == nil {
					return false
				}
				switch value := child.(type) {
				case *ast.FuncLit:
					return false
				case *ast.ReturnStmt:
					found = true
				case *ast.BranchStmt:
					if value.Label != nil {
						name := value.Label.Name
						found = !inside[name] &&
							(value.Tok == token.BREAK || name != own)
					} else {
						found = value.Tok == token.BREAK && !nested
					}
				case *ast.ForStmt,
					*ast.RangeStmt,
					*ast.SwitchStmt,
					*ast.TypeSwitchStmt,
					*ast.SelectStmt:
					if child != node {
						walk(child, true)
						return false
					}
				}
				return !found
			},
		)
	}
	walk(body, false)
	return found
}

// ownLabel returns the label of the loop at stack[index], or an empty
// string.
func ownLabel(stack []ast.Node, index int) string {
	if index == 0 {
		return ""
	}
	labeled, _ := stack[index - 1].(*ast.LabeledStmt)
	if labeled == nil || labeled.Stmt != stack[index] {
		return ""
	}
	return labeled.Label.Name
}

// synctestBubbles returns the function literals passed to synctest.Test,
// whose time.Sleep calls advance a fake clock.
func synctestBubbles(info *types.Info, file *ast.File) map[ast.Node]bool {
	bubbles := make(map[ast.Node]bool)
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			call, _ := node.(*ast.CallExpr)
			if call == nil ||
				!exactPackageFunction(
					restrictionCallObject(info, call),
					"testing/synctest",
					"Test",
				) {
				return true
			}
			for _, argument := range call.Args {
				if literal, ok := ast.Unparen(argument).(*ast.FuncLit); ok {
					bubbles[literal] = true
				}
			}
			return true
		},
	)
	return bubbles
}
