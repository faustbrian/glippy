package rules

import (
	"go/ast"
	"go/token"
	"go/types"
)

// loopExitStatements maps every statement in a loop body, outside nested
// loops and function literals, to whether control certainly leaves the loop
// after that statement completes, before the next iteration starts. A return,
// a built-in panic, or an unlabeled break that targets the loop leaves it.
// Any continue, goto, or labeled branch in between keeps the answer false,
// because it can start the next iteration or jump elsewhere.
func loopExitStatements(info *types.Info, body *ast.BlockStmt) map[ast.Stmt]bool {
	exits := make(map[ast.Stmt]bool)
	recordLoopExits(info, exits, body.List, false, true)
	return exits
}

func recordLoopExits(
	info *types.Info,
	exits map[ast.Stmt]bool,
	statements []ast.Stmt,
	parentExits bool,
	breakLeavesLoop bool,
) {
	for index, statement := range statements {
		tail := statements[index + 1:]
		after := statementsLeaveLoop(info, tail, breakLeavesLoop) ||
			parentExits && !statementsTransferControl(tail)
		exits[statement] = after
		recordNestedLoopExits(info, exits, statement, after, breakLeavesLoop)
	}
}

func recordNestedLoopExits(
	info *types.Info,
	exits map[ast.Stmt]bool,
	statement ast.Stmt,
	after bool,
	breakLeavesLoop bool,
) {
	switch value := statement.(type) {
	case *ast.BlockStmt:
		recordLoopExits(info, exits, value.List, after, breakLeavesLoop)
	case *ast.LabeledStmt:
		recordLoopExits(info, exits, []ast.Stmt{value.Stmt}, after, breakLeavesLoop)
	case *ast.IfStmt:
		recordLoopExits(info, exits, value.Body.List, after, breakLeavesLoop)
		if value.Else != nil {
			recordLoopExits(info, exits, []ast.Stmt{value.Else}, after, breakLeavesLoop)
		}
	case *ast.SwitchStmt:
		recordClauseExits(info, exits, value.Body, after)
	case *ast.TypeSwitchStmt:
		recordClauseExits(info, exits, value.Body, after)
	case *ast.SelectStmt:
		recordClauseExits(info, exits, value.Body, after)
	}
}

// recordClauseExits records switch and select clauses, where an unlabeled
// break leaves the clause statement instead of the loop.
func recordClauseExits(info *types.Info, exits map[ast.Stmt]bool, body *ast.BlockStmt, after bool) {
	for _, clause := range body.List {
		switch value := clause.(type) {
		case *ast.CaseClause:
			recordLoopExits(info, exits, value.Body, after, false)
		case *ast.CommClause:
			recordLoopExits(info, exits, value.Body, after, false)
		}
	}
}

// statementsLeaveLoop reports whether running the statements in order
// certainly leaves the loop: a top-level terminator is reached before any
// statement that can transfer control elsewhere.
func statementsLeaveLoop(info *types.Info, statements []ast.Stmt, breakLeavesLoop bool) bool {
	for _, statement := range statements {
		if statementTransfersControl(statement) {
			return false
		}
		if leavesLoop(info, statement, breakLeavesLoop) {
			return true
		}
	}
	return false
}

func leavesLoop(info *types.Info, statement ast.Stmt, breakLeavesLoop bool) bool {
	switch value := statement.(type) {
	case *ast.ReturnStmt:
		return true
	case *ast.BranchStmt:
		return breakLeavesLoop && value.Tok == token.BREAK && value.Label == nil
	case *ast.ExprStmt:
		call, _ := ast.Unparen(value.X).(*ast.CallExpr)
		return isBuiltinPanic(info, call)
	default:
		return false
	}
}

func statementsTransferControl(statements []ast.Stmt) bool {
	for _, statement := range statements {
		if statementTransfersControl(statement) {
			return true
		}
	}
	return false
}

// runsAtMostOncePerLoop reports whether a node inside a loop body is followed,
// on every path, by leaving the loop: its innermost statement is a return or
// panic, or the loop certainly ends after that statement and the statement
// itself cannot transfer control to the next iteration.
func runsAtMostOncePerLoop(info *types.Info, exits map[ast.Stmt]bool, node ast.Node) bool {
	statement := innermostStatement(exits, node)
	if statement == nil {
		return false
	}
	if leavesLoop(info, statement, false) {
		return true
	}
	return exits[statement] && !statementTransfersControl(statement)
}

// statementTransfersControl reports whether a statement contains a continue
// that targets the enclosing loop, a goto, or a labeled branch, any of which
// can skip the statements after it.
func statementTransfersControl(statement ast.Stmt) bool {
	transfers := false
	var visit func(node ast.Node, inNestedLoop bool)
	visit = func(node ast.Node, inNestedLoop bool) {
		ast.Inspect(
			node,
			func(current ast.Node) bool {
				if transfers {
					return false
				}
				switch value := current.(type) {
				case *ast.FuncLit:
					return false
				case *ast.ForStmt:
					visit(value.Body, true)
					return false
				case *ast.RangeStmt:
					visit(value.Body, true)
					return false
				case *ast.BranchStmt:
					switch {
					case value.Label != nil, value.Tok == token.GOTO:
						transfers = true
					case value.Tok == token.CONTINUE && !inNestedLoop:
						transfers = true
					}
				}
				return true
			},
		)
	}
	visit(statement, false)
	return transfers
}

// innermostStatement returns the innermost recorded statement that contains
// the node.
func innermostStatement(exits map[ast.Stmt]bool, node ast.Node) ast.Stmt {
	var innermost ast.Stmt
	for statement := range exits {
		if statement.Pos() > node.Pos() || statement.End() < node.End() {
			continue
		}
		if innermost == nil ||
			statement.End() - statement.Pos() < innermost.End() - innermost.Pos() {
			innermost = statement
		}
	}
	return innermost
}
