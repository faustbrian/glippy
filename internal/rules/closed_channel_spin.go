package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"
)

const closedChannelSpinID = "closed-channel-spin"

type closedChannelSpinRule struct{}

// NewClosedChannelSpinRule constructs the rule for select loops that keep
// receiving from a channel after it is closed.
func NewClosedChannelSpinRule() Rule {
	return closedChannelSpinRule{}
}

func (closedChannelSpinRule) Metadata() Metadata {
	return Metadata{
		ID: closedChannelSpinID,
		Summary: "detects select loops whose receive case keeps firing after the channel is closed",
		Documentation: "A receive from a closed channel never blocks: it returns the zero value and false at once. In a for loop around a select, a case `v, ok := <-ch` whose !ok path neither leaves the loop nor sets ch to nil is therefore ready on every iteration once ch is closed, so the loop spins, burning a CPU core, and keeps choosing that case at random among the ready ones. Setting a closed channel to nil disables its case, because a nil channel is never ready, and returning or breaking out of the loop ends it. The rule reports such a receive in a select that is a statement of a for loop without a condition when the path taken on !ok, including the rest of the loop body after the select unless the path ends in continue, then the loop's post statement and the loop body before the select, does nothing that could change the loop's course: it has no return, goto, labeled break or continue out of the case, panic, os.Exit, runtime.Goexit or log Fatal or Panic call, no assignment to a variable declared outside the case, no channel operation, select, go or defer statement, and no call other than conversions, builtins other than close, and functions of fmt, log, log/slog, strings, strconv and errors.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl, NodeFuncLit},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"The !ok path is found only for a case body whose if statement tests !ok, ok == false or ok directly, and it starts with the case statements before that if and the if's init statement; any other use of ok makes the whole case body the path.",
			"Only a select that is a statement of the body of a for loop without a condition is checked; a range loop, a loop with a condition, and a select nested in another statement are not.",
			"A call to any function outside the listed logging and formatting packages could stop the loop through another goroutine, so it suppresses the report.",
			"No fix is offered because the right handling of a closed channel, nil or return, is a design decision.",
		},
		Examples: []Example{
			{
				Title: "Disable the case once the channel is closed",
				Incorrect: "for {\n\tselect {\n\tcase value, ok := <-values:\n\t\tif !ok {\n\t\t\tcontinue\n\t\t}\n\t\thandle(value)\n\tcase <-ctx.Done():\n\t\treturn\n\t}\n}",
				Correct: "for {\n\tselect {\n\tcase value, ok := <-values:\n\t\tif !ok {\n\t\t\tvalues = nil\n\t\t\tcontinue\n\t\t}\n\t\thandle(value)\n\tcase <-ctx.Done():\n\t\treturn\n\t}\n}",
			},
		},
	}
}

func (closedChannelSpinRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	body, err := goroutineFunctionBody(ctx, node, closedChannelSpinID)
	if body == nil {
		return nil, err
	}
	findings := make([]Finding, 0)
	var failure error
	ast.Inspect(
		body,
		func(current ast.Node) bool {
			if _, ok := current.(*ast.FuncLit); ok {
				return false
			}
			loop, ok := current.(*ast.ForStmt)
			if !ok || loop.Cond != nil || failure != nil {
				return true
			}
			for index, statement := range loop.Body.List {
				selection, ok := statement.(*ast.SelectStmt)
				if !ok {
					continue
				}
				// After the select the loop runs the rest of its body, then
				// the post statement and the body up to the select again.
				next := make([]ast.Stmt, 0)
				if loop.Post != nil {
					next = append(next, loop.Post)
				}
				next = append(next, loop.Body.List[:index]...)
				after := append(
					append(make([]ast.Stmt, 0), loop.Body.List[index + 1:]...),
					next...,
				)
				for _, clause := range selection.Body.List {
					finding, found, err := closedChannelSpinFinding(
						ctx,
						loop,
						clause.(*ast.CommClause),
						after,
						next,
					)
					if err != nil {
						failure = err
					}
					if found {
						findings = append(findings, finding)
					}
				}
			}
			return true
		},
	)
	if failure != nil {
		return nil, failure
	}
	return findings, nil
}

func closedChannelSpinFinding(
	ctx *TypesContext,
	loop *ast.ForStmt,
	clause *ast.CommClause,
	after []ast.Stmt,
	next []ast.Stmt,
) (Finding, bool, error) {
	info := ctx.Info()
	receive, ok := clause.Comm.(*ast.AssignStmt)
	if !ok || len(receive.Lhs) != 2 {
		return Finding{}, false, nil
	}
	flag, _ := receive.Lhs[1].(*ast.Ident)
	operation, _ := receive.Rhs[0].(*ast.UnaryExpr)
	if flag == nil || flag.Name == "_" || operation == nil || operation.Op != token.ARROW {
		return Finding{}, false, nil
	}
	flagObject := info.ObjectOf(flag)
	path := closedPath(info, flagObject, clause.Body)
	if endsInContinue(path) {
		path = append(path, next...)
	} else {
		path = append(path, after...)
	}
	if closedPathActs(info, clause, path) {
		return Finding{}, false, nil
	}
	range_, err := ctx.Range(receive)
	if err != nil {
		return Finding{}, false, err
	}
	loopRange, err := ctx.PositionRange(loop.For, loop.For + token.Pos(len("for")))
	if err != nil {
		return Finding{}, false, err
	}
	text := ctx.File().Bytes()
	channel, err := ctx.Range(operation.X)
	if err != nil {
		return Finding{}, false, err
	}
	return Finding{
		MessageKey: closedChannelSpinID,
		Message: fmt.Sprintf(
			"once %s is closed this receive is always ready, so the loop spins",
			string(text[channel.Start:channel.End]),
		),
		Range: range_,
		Label: "ready forever once closed",
		Related: []Related{
			{
				Range: loopRange,
				Message: "loop keeps selecting",
				Label: "loop keeps selecting",
			},
		},
		Help: "when !ok, set the channel to nil to disable the case, or leave the loop",
	}, true, nil
}

// closedPath returns the statements of a case body that run when the receive
// reports a closed channel.
func closedPath(info *types.Info, flag types.Object, body []ast.Stmt) []ast.Stmt {
	for index, statement := range body {
		branch, ok := statement.(*ast.IfStmt)
		if !ok {
			continue
		}
		negated, tested := flagTest(info, flag, branch.Cond)
		if !tested {
			continue
		}
		// Statements before the test, and its init, run on every path.
		path := append(make([]ast.Stmt, 0), body[:index]...)
		if branch.Init != nil {
			path = append(path, branch.Init)
		}
		taken := make([]ast.Stmt, 0)
		if negated {
			taken = append(taken, branch.Body.List...)
		} else if branch.Else != nil {
			taken = append(taken, branch.Else)
		}
		path = append(path, taken...)
		if !endsInContinue(taken) {
			path = append(path, body[index + 1:]...)
		}
		return path
	}
	return body
}

// flagTest reports whether a condition tests the receive flag, and whether
// it is true when the flag is false.
func flagTest(info *types.Info, flag types.Object, condition ast.Expr) (bool, bool) {
	isFlag := func(expression ast.Expr) bool {
		identifier, ok := ast.Unparen(expression).(*ast.Ident)
		return ok && info.ObjectOf(identifier) == flag
	}
	switch condition := ast.Unparen(condition).(type) {
	case *ast.Ident:
		return false, isFlag(condition)
	case *ast.UnaryExpr:
		return true, condition.Op == token.NOT && isFlag(condition.X)
	case *ast.BinaryExpr:
		falseConstant := func(expression ast.Expr) bool {
			identifier, ok := ast.Unparen(expression).(*ast.Ident)
			return ok &&
				identifier.Name == "false" &&
				info.Uses[identifier] == types.Universe.Lookup("false")
		}
		return true, condition.Op == token.EQL &&
			(isFlag(condition.X) && falseConstant(condition.Y) ||
				falseConstant(condition.X) && isFlag(condition.Y))
	}
	return false, false
}

func endsInContinue(path []ast.Stmt) bool {
	if len(path) == 0 {
		return false
	}
	branch, ok := path[len(path) - 1].(*ast.BranchStmt)
	return ok && branch.Tok == token.CONTINUE && branch.Label == nil
}

// closedPathActs reports whether the statements could end the loop or change
// what it does next.
func closedPathActs(info *types.Info, clause *ast.CommClause, path []ast.Stmt) bool {
	acts := false
	outside := func(position token.Pos) bool {
		return position < clause.Pos() || position >= clause.End()
	}
	for _, statement := range path {
		ast.Inspect(
			statement,
			func(current ast.Node) bool {
				switch current := current.(type) {
				case *ast.FuncLit:
					return false
				case *ast.ReturnStmt,
					*ast.SendStmt,
					*ast.SelectStmt,
					*ast.GoStmt,
					*ast.DeferStmt:
					acts = true
				case *ast.BranchStmt:
					acts = acts ||
						current.Tok == token.GOTO ||
						current.Label != nil &&
							outside(info.Uses[current.Label].Pos())
				case *ast.UnaryExpr:
					acts = acts || current.Op == token.ARROW
				case *ast.IncDecStmt:
					acts = acts || outsideTarget(info, current.X, outside)
				case *ast.AssignStmt:
					for _, left := range current.Lhs {
						acts = acts || outsideTarget(info, left, outside)
					}
				case *ast.CallExpr:
					acts = acts || callActs(info, current)
				}
				return !acts
			},
		)
		if acts {
			return true
		}
	}
	return false
}

// outsideTarget reports whether an assignment target is anything other than
// a variable declared inside the case or the blank identifier.
func outsideTarget(info *types.Info, target ast.Expr, outside func(token.Pos) bool) bool {
	identifier, ok := ast.Unparen(target).(*ast.Ident)
	if !ok {
		return true
	}
	object := info.ObjectOf(identifier)
	return object != nil && outside(object.Pos())
}

// callActs reports whether a call could stop the loop or affect another
// goroutine: anything but a conversion, a builtin other than panic and
// close, or a function of the logging and formatting packages other than the
// log Fatal and Panic functions.
func callActs(info *types.Info, call *ast.CallExpr) bool {
	if info.Types[call.Fun].IsType() {
		return false
	}
	if name := builtinName(info, call); name != "" {
		return name == "panic" || name == "close"
	}
	function := calledFunction(info, call)
	if function == nil {
		return true
	}
	switch function.Pkg().Path() {
	case "fmt", "log/slog", "strings", "strconv", "errors":
		return false
	case "log":
		return strings.HasPrefix(function.Name(), "Fatal") ||
			strings.HasPrefix(function.Name(), "Panic")
	}
	return true
}
