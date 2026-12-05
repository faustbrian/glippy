package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
)

type obsoleteTimerDrainRule struct{}

const obsoleteTimerDrainFix = "remove-timer-drain"

// NewObsoleteTimerDrainRule constructs the rule for the pre-Go 1.23 timer
// channel drain after Stop.
func NewObsoleteTimerDrainRule() Rule {
	return obsoleteTimerDrainRule{}
}

func (obsoleteTimerDrainRule) Metadata() Metadata {
	return Metadata{
		ID: "obsolete-timer-drain",
		Summary: "detects the obsolete channel drain after time.Timer.Stop",
		Documentation: "Before Go 1.23 a stopped timer could leave a stale value in its buffered channel, so code wrote if !t.Stop() { <-t.C } before reusing the timer. Since Go 1.23 the channel is unbuffered and the time package guarantees that a receive from t.C after Stop blocks rather than returning a stale value, and that Stop returns true while the timer is running and its value has not been received. With the default synchronous timer channels the drain is dead in the case it was written for; a non-blocking drain does nothing, and a blocking drain hangs forever when the value was already received.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeIfStmt},
		Categories: []Category{CategoryStyle, CategoryComplexity},
		Fixes: []FixMetadata{
			{
				Name: obsoleteTimerDrainFix,
				Description: "replace the if statement and its drain with the Stop call",
				Safety: FixSuggestion,
			},
		},
		KnownLimitations: []string{
			"Only an if statement without an initializer or else branch whose condition is !t.Stop() on a time.Timer and whose body is exactly <-t.C, or a select with an empty case <-t.C and an empty default, is recognized.",
			"The timer must be the same variable, or the same field chain over one, in the condition and the drain; a timer qualified by another package's name is not recognized.",
			"A program built with asynctimerchan=1, set by GODEBUG, a godebug line or default=go1.22 or older, or a //go:debug directive, restores the buffered channel of Go 1.22 and earlier on Go 1.25 and 1.26, where the drain still removes a stale value; the rule still reports there and needs a reasoned suppression, and the setting has no effect from Go 1.27.",
			"The fix is a suggestion because it removes a receive that, without asynctimerchan=1, blocks forever.",
			"A diagnostic has no automatic fix when removing the drain would discard a comment.",
		},
		Examples: []Example{
			{
				Title: "Stop the timer without draining",
				Incorrect: "if !timer.Stop() {\n\t<-timer.C\n}\ntimer.Reset(delay)",
				Correct: "timer.Stop()\ntimer.Reset(delay)",
			},
		},
	}
}

func (obsoleteTimerDrainRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("obsolete-timer-drain requires type information")
	}
	statement, ok := node.(*ast.IfStmt)
	if !ok {
		return nil, fmt.Errorf("obsolete-timer-drain requires an if statement")
	}
	info := ctx.Info()
	if statement.Init != nil || statement.Else != nil || len(statement.Body.List) != 1 {
		return nil, nil
	}
	negation, _ := ast.Unparen(statement.Cond).(*ast.UnaryExpr)
	if negation == nil || negation.Op != token.NOT {
		return nil, nil
	}
	stop, _ := ast.Unparen(negation.X).(*ast.CallExpr)
	if stop == nil || len(stop.Args) != 0 {
		return nil, nil
	}
	selector, _ := ast.Unparen(stop.Fun).(*ast.SelectorExpr)
	if selector == nil || !timerStopMethod(info, selector) {
		return nil, nil
	}
	timer := selector.X
	blocking := false
	switch drain := statement.Body.List[0].(type) {
	case *ast.ExprStmt:
		if !timerChannelReceive(info, drain.X, timer) {
			return nil, nil
		}
		blocking = true
	case *ast.SelectStmt:
		if !nonBlockingTimerDrain(info, drain, timer) {
			return nil, nil
		}
	default:
		return nil, nil
	}
	statementRange, err := ctx.Range(statement)
	if err != nil {
		return nil, err
	}
	stopRange, err := ctx.Range(stop)
	if err != nil {
		return nil, err
	}
	message := "the non-blocking drain after Stop never receives since Go 1.23"
	if blocking {
		message = "the drain after Stop never receives a stale value since Go 1.23 and blocks forever if it runs"
	}
	finding := Finding{
		MessageKey: "obsolete-timer-drain",
		Message: message,
		Range: statementRange,
		Help: "call Stop without draining the channel",
	}
	if commentsOutsideRetainedRange(ctx.File().Comments(), statementRange, stopRange) {
		finding.WithheldFixes = commentWithheldFix(
			obsoleteTimerDrainFix,
			"removing the drain would remove comments",
		)
		return []Finding{finding}, nil
	}
	replacement, found := ctx.File().Slice(stopRange)
	if !found {
		return nil, fmt.Errorf("obsolete-timer-drain Stop call has an invalid source range")
	}
	if isElseBranch(ctx.Syntax(), statement) {
		// An else branch must stay a block or an if statement.
		replacement = "{\n" + replacement + "\n}"
	}
	finding.Fixes = []Fix{
		{
			Name: obsoleteTimerDrainFix,
			Safety: FixSuggestion,
			Edits: []Edit{{Range: statementRange, NewText: replacement}},
		},
	}
	return []Finding{finding}, nil
}

// timerStopMethod reports whether the selector names the Stop method of
// time.Timer.
func timerStopMethod(info *types.Info, selector *ast.SelectorExpr) bool {
	if selector.Sel.Name != "Stop" {
		return false
	}
	function, _ := info.Uses[selector.Sel].(*types.Func)
	if function == nil {
		return false
	}
	signature, _ := function.Type().(*types.Signature)
	return signature != nil &&
		signature.Recv() != nil &&
		isNamedReceiver(signature.Recv().Type(), "time", "Timer")
}

// timerChannelReceive reports whether the expression is <-timer.C for the
// same timer expression, with C the field declared by time.Timer.
func timerChannelReceive(info *types.Info, expression ast.Expr, timer ast.Expr) bool {
	receive, _ := ast.Unparen(expression).(*ast.UnaryExpr)
	if receive == nil || receive.Op != token.ARROW {
		return false
	}
	channel, _ := ast.Unparen(receive.X).(*ast.SelectorExpr)
	return channel != nil &&
		channel.Sel.Name == "C" &&
		timerOwner(info.Selections[channel]) == "Timer" &&
		sameReference(info, channel.X, timer)
}

// nonBlockingTimerDrain reports whether the select is exactly an empty
// case <-timer.C and an empty default.
func nonBlockingTimerDrain(info *types.Info, statement *ast.SelectStmt, timer ast.Expr) bool {
	if len(statement.Body.List) != 2 {
		return false
	}
	receive, fallback := false, false
	for _, clause := range statement.Body.List {
		comm := clause.(*ast.CommClause)
		if len(comm.Body) != 0 {
			return false
		}
		switch value := comm.Comm.(type) {
		case nil:
			fallback = true
		case *ast.ExprStmt:
			if !timerChannelReceive(info, value.X, timer) {
				return false
			}
			receive = true
		default:
			return false
		}
	}
	return receive && fallback
}

// sameReference reports whether two expressions name the same variable or
// the same field chain over it, without calls or indexing.
func sameReference(info *types.Info, left ast.Expr, right ast.Expr) bool {
	left, right = ast.Unparen(left), ast.Unparen(right)
	switch first := left.(type) {
	case *ast.Ident:
		second, _ := right.(*ast.Ident)
		object := info.Uses[first]
		return second != nil && object != nil && object == info.Uses[second]
	case *ast.SelectorExpr:
		second, _ := right.(*ast.SelectorExpr)
		if second == nil {
			return false
		}
		object := info.Uses[first.Sel]
		field, _ := object.(*types.Var)
		return field != nil &&
			field.IsField() &&
			object == info.Uses[second.Sel] &&
			sameReference(info, first.X, second.X)
	case *ast.StarExpr:
		second, _ := right.(*ast.StarExpr)
		return second != nil && sameReference(info, first.X, second.X)
	default:
		return false
	}
}

// isElseBranch reports whether the if statement is the else branch of
// another if statement in the file.
func isElseBranch(file *ast.File, statement *ast.IfStmt) bool {
	found := false
	ast.Inspect(
		file,
		func(current ast.Node) bool {
			if found {
				return false
			}
			if parent, _ := current.(*ast.IfStmt);
				parent != nil && parent.Else == statement {
				found = true
			}
			return true
		},
	)
	return found
}
