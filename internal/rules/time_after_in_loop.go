package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/types/typeutil"

	"github.com/faustbrian/glippy/internal/source"
)

const timeAfterInLoopID = "time-after-in-loop"

type timeAfterInLoopRule struct{}

// NewTimeAfterInLoopRule constructs the rule that reports time.After in a
// select loop whose other cases keep the loop going, and time.Tick that a
// loop consumes on every iteration.
func NewTimeAfterInLoopRule() Rule {
	return timeAfterInLoopRule{}
}

func (timeAfterInLoopRule) Metadata() Metadata {
	return Metadata{
		ID: timeAfterInLoopID,
		Summary: "detects time.After in a select loop and time.Tick consumed on every loop iteration",
		Documentation: "time.After and time.Tick create a new timer or ticker on every call, so in a loop each iteration allocates another one, and a timer abandoned before it fires stays in the runtime's timer heap until it is collected. The rule reports time.After when it is the receive of a select case inside a for or range loop body and another case of that select, or its default, lets the loop run again, and reports time.Tick when the loop consumes it on the same iteration: as the operand of a receive, including a select case, or as the range expression of a nested loop. A time.After whose select's other cases all leave the loop, such as a polling loop whose only other case returns on ctx.Done, waits for each timer to fire and is not reported; neither is a time.Tick stored or passed on, such as one ticker started per worker goroutine, which each need their own. One time.Timer reset on each iteration, or one time.Ticker made with time.NewTicker before the loop, does the same work without a new timer per iteration. Before Go 1.23 an abandoned timer lived until it fired and an unstopped ticker forever; Glippy supports Go 1.25 and later, where unreferenced timers and tickers are collected, so a report is an avoidable allocation per iteration rather than a leak.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetPerformance},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeForStmt, NodeRangeStmt},
		Categories: []Category{CategoryPerformance},
		KnownLimitations: []string{
			"A case leaves the loop only when its last statement is a return, a call to panic, os.Exit or a Fatal or Panic function or method of the log package, or a goto or labelled break whose label is outside the loop body; a case that leaves through an if with a return in every branch, or through a helper that never returns, is taken to continue the loop and the time.After is reported.",
			"A select in an inner loop whose other case breaks out of the inner loop is not reported, although an outer loop that enters the inner one again abandons a timer each time.",
			"time.After assigned to a variable inside the loop and received later, or passed to a helper, is not followed and not reported.",
			"A program built with Go 1.25 or 1.26 that restores the old timers with the asynctimerchan=1 setting keeps abandoned timers until they fire and leaks tickers; the message still describes the allocation. Go 1.27 removed that setting.",
			"The rule does not know how often each case fires, so a loop whose other cases fire rarely compared with the timeout is reported although the waste is small.",
			"Loops in function literals are checked as their own loops; a time.After in a function literal that the loop calls on every iteration is not reported.",
			"Test files, generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Reset one timer instead of creating one per iteration",
				Incorrect: "for {\n\tselect {\n\tcase message := <-messages:\n\t\thandle(message)\n\tcase <-time.After(idle):\n\t\treturn\n\t}\n}",
				Correct: "timer := time.NewTimer(idle)\ndefer timer.Stop()\nfor {\n\tselect {\n\tcase message := <-messages:\n\t\thandle(message)\n\t\ttimer.Reset(idle)\n\tcase <-timer.C:\n\t\treturn\n\t}\n}",
			},
		},
	}
}

func (timeAfterInLoopRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("%s requires complete type information", timeAfterInLoopID)
	}
	var body *ast.BlockStmt
	switch loop := node.(type) {
	case *ast.ForStmt:
		body = loop.Body
	case *ast.RangeStmt:
		body = loop.Body
	default:
		return nil, fmt.Errorf("%s requires a for or range statement", timeAfterInLoopID)
	}
	if isTestSourceFile(ctx) {
		return nil, nil
	}
	calls := timerCallsInLoop(ctx.Info(), body)
	if len(calls) == 0 {
		return nil, nil
	}
	keyword, err := ctx.PositionRange(node.Pos(), node.Pos() + token.Pos(len("for")))
	if err != nil {
		return nil, err
	}
	findings := make([]Finding, 0, len(calls))
	for _, call := range calls {
		range_, err := ctx.Range(call.expression)
		if err != nil {
			return nil, err
		}
		findings = append(findings, timeAfterInLoopFinding(call, range_, keyword))
	}
	return findings, nil
}

// loopTimerCall is one time.After or time.Tick call that runs on every
// iteration of a loop.
type loopTimerCall struct {
	expression *ast.CallExpr
	// tick reports time.Tick rather than time.After.
	tick bool
}

// timerCallsInLoop returns the time.After calls received by a select case
// whose select lets the loop continue without the timer firing, and the
// time.Tick calls the loop consumes on the same iteration, in a loop body. It
// does not enter function literals or the bodies of nested loops, which are
// checked as loops of their own, but it does check the headers of nested
// loops, which run on every iteration of this one.
func timerCallsInLoop(info *types.Info, body *ast.BlockStmt) []loopTimerCall {
	labels := bodyLabels(body)
	var calls []loopTimerCall
	afters := make(map[*ast.CallExpr]bool)
	ticks := make(map[*ast.CallExpr]bool)
	consume := func(expression ast.Expr) {
		if call, isCall := ast.Unparen(expression).(*ast.CallExpr); isCall {
			ticks[call] = true
		}
	}
	var visit func(ast.Node) bool
	visit = func(current ast.Node) bool {
		switch current := current.(type) {
		case *ast.FuncLit:
			return false
		case *ast.ForStmt:
			for _, header := range
				[]ast.Node{current.Init, current.Cond, current.Post} {
				if header != nil {
					ast.Inspect(header, visit)
				}
			}
			return false
		case *ast.RangeStmt:
			consume(current.X)
			ast.Inspect(current.X, visit)
			return false
		case *ast.UnaryExpr:
			if current.Op == token.ARROW {
				consume(current.X)
			}
		case *ast.SelectStmt:
			for _, call := range continuingSelectTimers(info, current, labels) {
				afters[call] = true
			}
		case *ast.CallExpr:
			function, _ := typeutil.Callee(info, current).(*types.Func)
			switch {
			case function == nil:
			case isTimeFunction(function, "Tick") && ticks[current]:
				calls = append(
					calls,
					loopTimerCall{expression: current, tick: true},
				)
			case isTimeFunction(function, "After") && afters[current]:
				calls = append(calls, loopTimerCall{expression: current})
			}
		}
		return true
	}
	ast.Inspect(body, visit)
	return calls
}

// bodyLabels returns the labels declared in a loop body outside function
// literals. A goto or break to one of them stays in the loop.
func bodyLabels(body *ast.BlockStmt) map[string]bool {
	labels := make(map[string]bool)
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.LabeledStmt:
				labels[node.Label.Name] = true
			}
			return true
		},
	)
	return labels
}

// continuingSelectTimers returns the time.After calls that a select's cases
// receive from directly when another case, or the default, can let the
// enclosing loop run again before the timer fires. labels are the labels of
// the loop body.
func continuingSelectTimers(
	info *types.Info,
	statement *ast.SelectStmt,
	labels map[string]bool,
) []*ast.CallExpr {
	var reported []*ast.CallExpr
	for _, clause := range statement.Body.List {
		timer := receivedTimeAfter(info, clause.(*ast.CommClause).Comm)
		if timer == nil {
			continue
		}
		for _, other := range statement.Body.List {
			if other != clause &&
				!clauseLeavesLoop(info, other.(*ast.CommClause), labels) {
				reported = append(reported, timer)
				break
			}
		}
	}
	return reported
}

// receivedTimeAfter returns the time.After call a select case's
// communication receives from directly, as in case <-time.After(d) or
// case v := <-time.After(d).
func receivedTimeAfter(info *types.Info, communication ast.Stmt) *ast.CallExpr {
	var received ast.Expr
	switch communication := communication.(type) {
	case *ast.ExprStmt:
		received = communication.X
	case *ast.AssignStmt:
		if len(communication.Rhs) == 1 {
			received = communication.Rhs[0]
		}
	}
	receive, _ := ast.Unparen(received).(*ast.UnaryExpr)
	if receive == nil || receive.Op != token.ARROW {
		return nil
	}
	call, _ := ast.Unparen(receive.X).(*ast.CallExpr)
	if call == nil {
		return nil
	}
	function, _ := typeutil.Callee(info, call).(*types.Func)
	if function == nil || !isTimeFunction(function, "After") {
		return nil
	}
	return call
}

// clauseLeavesLoop reports whether the last statement of a select clause
// always leaves the enclosing loop: a return, a call that never returns, or
// a goto or labelled break to a label outside the loop body. A label in the
// body, such as the select's own, keeps the loop going.
func clauseLeavesLoop(info *types.Info, clause *ast.CommClause, labels map[string]bool) bool {
	if len(clause.Body) == 0 {
		return false
	}
	switch last := clause.Body[len(clause.Body) - 1].(type) {
	case *ast.ReturnStmt:
		return true
	case *ast.BranchStmt:
		if last.Tok != token.GOTO && last.Tok != token.BREAK || last.Label == nil {
			return false
		}
		return !labels[last.Label.Name]
	case *ast.ExprStmt:
		call, _ := ast.Unparen(last.X).(*ast.CallExpr)
		if call == nil {
			return false
		}
		switch callee := typeutil.Callee(info, call).(type) {
		case *types.Builtin:
			return callee.Name() == "panic"
		case *types.Func:
			if callee.Pkg() == nil {
				return false
			}
			path := callee.Pkg().Path()
			return path == "os" &&
				callee.Name() == "Exit" &&
				callee.Signature().Recv() == nil ||
				path == "log" && logTerminates[callee.Name()]
		}
	}
	return false
}

// logTerminates names the log package functions and Logger methods that
// never return.
var logTerminates = map[string]bool{
	"Fatal": true,
	"Fatalf": true,
	"Fatalln": true,
	"Panic": true,
	"Panicf": true,
	"Panicln": true,
}

func timeAfterInLoopFinding(call loopTimerCall, range_ source.Range, keyword source.Range) Finding {
	finding := Finding{
		MessageKey: timeAfterInLoopID,
		Range: range_,
		Related: []Related{
			{Range: keyword, Message: "the loop repeats the call", Label: "loop"},
		},
	}
	if call.tick {
		finding.Message = "time.Tick in a loop allocates a new ticker on every iteration"
		finding.Label = "new ticker on every iteration"
		finding.Help = "create one time.Ticker with time.NewTicker before the loop and stop it after the loop"
	} else {
		finding.Message = "time.After in a select loop allocates a new timer on every iteration"
		finding.Label = "new timer on every iteration"
		finding.Help = "create one time.Timer before the loop and Reset it when the loop goes round"
	}
	return finding
}
