package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"go/version"

	"golang.org/x/tools/go/types/typeutil"

	"github.com/faustbrian/glippy/internal/source"
)

const timeAfterInLoopID = "time-after-in-loop"

type timeAfterInLoopRule struct{}

// NewTimeAfterInLoopRule constructs the rule that reports time.After in a
// select loop whose other cases keep the loop going, and time.Tick anywhere
// in a loop body.
func NewTimeAfterInLoopRule() Rule {
	return timeAfterInLoopRule{}
}

func (timeAfterInLoopRule) Metadata() Metadata {
	return Metadata{
		ID: timeAfterInLoopID,
		Summary: "detects time.After in a select loop and time.Tick in any loop",
		Documentation: "time.After and time.Tick create a new timer or ticker on every call. In a loop, each iteration creates another one. Before Go 1.23 the runtime collects a timer only once it fires and never collects a ticker, so a select loop whose other cases keep firing before a long time.After timeout piles up live timers, and time.Tick in a loop leaks a ticker on every iteration. From Go 1.23, which the module's go directive or the file's //go:build go version selects, unreferenced timers and tickers are collected, but each iteration still allocates one. The rule reports time.After when it is the receive of a select case inside a for or range loop body and another case of that select, or its default, lets the loop run again, and reports time.Tick anywhere in a loop body, including the headers of nested loops. A time.After whose select's other cases all leave the loop, such as a polling loop whose only other case returns on ctx.Done, waits for each timer to fire and is not reported. One time.Timer reset on each iteration, or one time.Ticker made with time.NewTicker before the loop, does the same work without a new timer per iteration. The message says whether the module's Go version leaks the timer or only allocates it.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetPerformance},
		MinimumGoVersion: "1.21",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeForStmt, NodeRangeStmt},
		Categories: []Category{CategoryPerformance},
		KnownLimitations: []string{
			"A case leaves the loop only when its last statement is a return, a call to panic, os.Exit or a log.Fatal or log.Panic function, a goto, or a labelled break that does not name the select itself; a case that leaves through an if with a return in every branch, or through a helper that never returns, is taken to continue the loop and the time.After is reported.",
			"time.After assigned to a variable inside the loop and received later, or passed to a helper, is not followed and not reported.",
			"The runtime picks the timer behaviour from the go line of the main module that builds the program, while the rule reads the version of the file it checks; a library on an older go line built into a newer program gets the 1.23 behaviour, so its message overstates the cost.",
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
	collected := timersCollectedEarly(ctx)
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
		findings = append(
			findings,
			timeAfterInLoopFinding(call, collected, range_, keyword),
		)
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
// whose select lets the loop continue without the timer firing, and every
// time.Tick call, in a loop body. It does not enter function literals or the
// bodies of nested loops, which are checked as loops of their own, but it
// does check the headers of nested loops, which run on every iteration of
// this one.
func timerCallsInLoop(info *types.Info, body *ast.BlockStmt) []loopTimerCall {
	var calls []loopTimerCall
	selectCalls := make(map[*ast.CallExpr]bool)
	selectLabels := make(map[*ast.SelectStmt]string)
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
			ast.Inspect(current.X, visit)
			return false
		case *ast.LabeledStmt:
			if statement, isSelect := current.Stmt.(*ast.SelectStmt); isSelect {
				selectLabels[statement] = current.Label.Name
			}
		case *ast.SelectStmt:
			for _, call := range
				continuingSelectTimers(info, current, selectLabels[current]) {
				selectCalls[call] = true
			}
		case *ast.CallExpr:
			function, _ := typeutil.Callee(info, current).(*types.Func)
			switch {
			case function == nil:
			case isTimeFunction(function, "Tick"):
				calls = append(
					calls,
					loopTimerCall{expression: current, tick: true},
				)
			case isTimeFunction(function, "After") && selectCalls[current]:
				calls = append(calls, loopTimerCall{expression: current})
			}
		}
		return true
	}
	ast.Inspect(body, visit)
	return calls
}

// continuingSelectTimers returns the time.After calls that a select's cases
// receive from directly when another case, or the default, can let the
// enclosing loop run again before the timer fires. label is the select's own
// label, or empty.
func continuingSelectTimers(
	info *types.Info,
	statement *ast.SelectStmt,
	label string,
) []*ast.CallExpr {
	var reported []*ast.CallExpr
	for _, clause := range statement.Body.List {
		timer := receivedTimeAfter(info, clause.(*ast.CommClause).Comm)
		if timer == nil {
			continue
		}
		for _, other := range statement.Body.List {
			if other != clause &&
				!clauseLeavesLoop(info, other.(*ast.CommClause), label) {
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
// always leaves the enclosing loop. selectLabel is the select's own label,
// which a break leaves only the select by.
func clauseLeavesLoop(info *types.Info, clause *ast.CommClause, selectLabel string) bool {
	if len(clause.Body) == 0 {
		return false
	}
	switch last := clause.Body[len(clause.Body) - 1].(type) {
	case *ast.ReturnStmt:
		return true
	case *ast.BranchStmt:
		switch last.Tok {
		case token.GOTO:
			return true
		case token.BREAK:
			return last.Label != nil && last.Label.Name != selectLabel
		}
	case *ast.ExprStmt:
		call, _ := ast.Unparen(last.X).(*ast.CallExpr)
		if call == nil {
			return false
		}
		switch callee := typeutil.Callee(info, call).(type) {
		case *types.Builtin:
			return callee.Name() == "panic"
		case *types.Func:
			return callee.Pkg() != nil &&
				callee.Signature().Recv() == nil &&
				(callee.Pkg().Path() == "os" && callee.Name() == "Exit" ||
					callee.Pkg().Path() == "log" &&
						logTerminates[callee.Name()])
		}
	}
	return false
}

// logTerminates names the log package functions that never return.
var logTerminates = map[string]bool{
	"Fatal": true,
	"Fatalf": true,
	"Fatalln": true,
	"Panic": true,
	"Panicf": true,
	"Panicln": true,
}

// timersCollectedEarly reports whether the file's Go version is 1.23 or
// later, from which the runtime collects unreferenced timers and tickers
// before they fire.
func timersCollectedEarly(ctx *TypesContext) bool {
	fileVersion := ctx.Info().FileVersions[ctx.Syntax()]
	if fileVersion == "" && ctx.Package() != nil {
		fileVersion = ctx.Package().GoVersion()
	}
	return fileVersion == "" || version.Compare(fileVersion, "go1.23") >= 0
}

func timeAfterInLoopFinding(
	call loopTimerCall,
	collected bool,
	range_ source.Range,
	keyword source.Range,
) Finding {
	finding := Finding{
		MessageKey: timeAfterInLoopID,
		Range: range_,
		Related: []Related{
			{Range: keyword, Message: "the loop repeats the call", Label: "loop"},
		},
	}
	switch {
	case call.tick && collected:
		finding.Message = "time.Tick in a loop allocates a new ticker on every iteration"
	case call.tick:
		finding.Message = "time.Tick in a loop leaks a ticker on every iteration: before Go 1.23 a ticker is never stopped or collected"
	case collected:
		finding.Message = "time.After in a select loop allocates a new timer on every iteration"
	default:
		finding.Message = "time.After in a select loop leaves a timer on every iteration: before Go 1.23 it is not collected until it fires"
	}
	if call.tick {
		finding.Label = "new ticker on every iteration"
		finding.Help = "create one time.Ticker with time.NewTicker before the loop and stop it after the loop"
	} else {
		finding.Label = "new timer on every iteration"
		finding.Help = "create one time.Timer before the loop and Reset it when the loop goes round"
	}
	return finding
}
