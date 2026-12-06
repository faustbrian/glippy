package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/cfg"
	"golang.org/x/tools/go/types/typeutil"

	"github.com/faustbrian/glippy/internal/sqlscan"
)

type iterationErrorSpec struct {
	packagePath string
	typeName string
	iterationMethod string
	errorMethod string
	// exemptBorrowedParameters skips a receiver that is a parameter the
	// function never closes; its owner checks the error. The same specs
	// treat passing the receiver to a call or returning it after the loop
	// as a hand-off to the code that will check the error.
	exemptBorrowedParameters bool
	// requireCloseBeforeError accepts an error observation after a loop
	// that can exit through break only when the receiver was closed
	// first on that path, because the error of a stream abandoned early
	// is only final after Close. It applies to rows of a data-modifying
	// statement with RETURNING, where an error after the last row read
	// means the write failed.
	requireCloseBeforeError bool
}

type iterationErrorCandidate struct {
	call *ast.CallExpr
	receiver types.Object
	head *cfg.Block
	done *cfg.Block
	breaks bool
}

type iterationErrorPathState struct {
	block *cfg.Block
	invalidated bool
	closed bool
}

func runUncheckedIterationError(
	ctx *ControlFlowContext,
	ruleID string,
	specs []iterationErrorSpec,
	messageKey string,
	message string,
	help string,
) ([]Finding, error) {
	if ctx == nil ||
		ctx.Body() == nil ||
		ctx.Graph() == nil ||
		ctx.Info() == nil ||
		ctx.Package() == nil {
		return nil, fmt.Errorf("%s requires a complete control-flow context", ruleID)
	}
	findings := make([]Finding, 0)
	for _, spec := range specs {
		for _, candidate := range
			iterationErrorCandidates(ctx.Body(), ctx.Graph(), ctx.Info(), spec) {
			if spec.exemptBorrowedParameters &&
				borrowedIterationParameter(ctx, candidate.receiver) ||
				!iterationErrorPathReturnsUnchecked(candidate, ctx, spec) {
				continue
			}
			range_, err := ctx.Range(candidate.call)
			if err != nil {
				return nil, err
			}
			findings = append(
				findings,
				Finding{
					MessageKey: messageKey,
					Message: message,
					Range: range_,
					Help: help,
				},
			)
		}
	}
	return findings, nil
}

func iterationErrorCandidates(
	body *ast.BlockStmt,
	graph *cfg.CFG,
	info *types.Info,
	spec iterationErrorSpec,
) []iterationErrorCandidate {
	doneBlocks := make(map[*ast.ForStmt]*cfg.Block)
	for _, block := range graph.Blocks {
		loop, ok := block.Stmt.(*ast.ForStmt)
		if block.Live && ok && block.Kind == cfg.KindForDone {
			doneBlocks[loop] = block
		}
	}

	result := make([]iterationErrorCandidate, 0)
	for _, block := range graph.Blocks {
		loop, ok := block.Stmt.(*ast.ForStmt)
		if !block.Live || !ok || block.Kind != cfg.KindForLoop || loop.Cond == nil {
			continue
		}
		call, _ := ast.Unparen(loop.Cond).(*ast.CallExpr)
		receiver, matched := iterationMethodReceiver(info, call, spec, spec.iterationMethod)
		done := doneBlocks[loop]
		if !matched ||
			done == nil ||
			!done.Live ||
			nodeInsideConstantUnreachableBranch(body, info, call) {
			continue
		}
		result = append(
			result,
			iterationErrorCandidate{
				call: call,
				receiver: receiver,
				head: block,
				done: done,
				breaks: loopBreaksWithoutClose(info, body, loop, receiver),
			},
		)
	}
	return result
}

func iterationMethodReceiver(
	info *types.Info,
	call *ast.CallExpr,
	spec iterationErrorSpec,
	methodName string,
) (types.Object, bool) {
	if info == nil || call == nil || len(call.Args) != 0 {
		return nil, false
	}
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	function, _ := selectionObject(info.Selections[selector]).(*types.Func)
	if function == nil ||
		function.Pkg() == nil ||
		function.Pkg().Path() != spec.packagePath ||
		function.Name() != methodName ||
		!namedReceiver(declaredReceiver(function), spec.packagePath, spec.typeName) {
		return nil, false
	}
	receiver := directObject(info, selector.X)
	return receiver, receiver != nil
}

func iterationErrorPathReturnsUnchecked(
	candidate iterationErrorCandidate,
	ctx *ControlFlowContext,
	spec iterationErrorSpec,
) bool {
	info := ctx.Info()
	closeFirst := spec.requireCloseBeforeError &&
		candidate.breaks &&
		returningQueryResult(info, ctx.Graph(), candidate.head, candidate.receiver)
	work := []iterationErrorPathState{{block: candidate.done}}
	seen := make(map[iterationErrorPathState]bool)
	for len(work) > 0 {
		state := work[len(work) - 1]
		work = work[:len(work) - 1]
		if state.block == nil || !state.block.Live || seen[state] {
			continue
		}
		seen[state] = true

		checked := false
		for _, node := range state.block.Nodes {
			if spec.exemptBorrowedParameters &&
				!state.invalidated &&
				iterationReceiverHandedOff(ctx, node, candidate.receiver) {
				checked = true
				break
			}
			state.closed = state.closed ||
				!state.invalidated &&
					nodeClosesIterationObject(info, node, candidate.receiver)
			if !state.invalidated &&
				(!closeFirst || state.closed) &&
				nodeUsesIterationError(info, node, candidate.receiver, spec) {
				checked = true
				break
			}
			if nodeReassignsIterationObject(info, node, candidate.receiver) {
				state.invalidated = true
			}
		}
		if checked {
			continue
		}
		if state.block.Return() != nil {
			return true
		}
		for _, successor := range state.block.Succs {
			work = append(
				work,
				iterationErrorPathState{
					block: successor,
					invalidated: state.invalidated,
					closed: state.closed,
				},
			)
		}
	}
	return false
}

// iterationReceiverHandedOff reports whether node returns the receiver or
// passes it to a call; the code that receives it is then responsible for
// checking the error.
func iterationReceiverHandedOff(
	ctx *ControlFlowContext,
	node ast.Node,
	receiver types.Object,
) bool {
	info := ctx.Info()
	handedOff := false
	ast.Inspect(
		node,
		func(current ast.Node) bool {
			switch current := current.(type) {
			case *ast.FuncLit:
				return false
			case *ast.ReturnStmt:
				for _, result := range current.Results {
					handedOff = handedOff ||
						directObject(info, result) == receiver
				}
			case *ast.CallExpr:
				if formattingCall(info, current) {
					return true
				}
				for _, argument := range current.Args {
					handedOff = handedOff ||
						directObject(info, argument) == receiver
				}
			}
			return !handedOff
		},
	)
	return handedOff
}

// formattingCall reports whether call is a function or method of fmt, log
// or log/slog, which only format their arguments and never take ownership.
func formattingCall(info *types.Info, call *ast.CallExpr) bool {
	callee := typeutil.Callee(info, call)
	return callee != nil && callee.Pkg() != nil && formattingPackages[callee.Pkg().Path()]
}

var formattingPackages = map[string]bool{"fmt": true, "log": true, "log/slog": true}

// nodeClosesIterationObject reports whether node calls Close directly on
// the receiver. A deferred Close runs only at return, after any error
// check in the function body.
func nodeClosesIterationObject(info *types.Info, node ast.Node, receiver types.Object) bool {
	if _, deferred := node.(*ast.DeferStmt); deferred {
		return false
	}
	closed := false
	ast.Inspect(
		node,
		func(current ast.Node) bool {
			if _, nested := current.(*ast.FuncLit); nested {
				return false
			}
			call, _ := current.(*ast.CallExpr)
			closed = closed || call != nil && closeCallUsesObject(info, call, receiver)
			return !closed
		},
	)
	return closed
}

// returningQueryResult reports whether any acquisition of object that
// reaches the loop head on the control-flow graph is a call whose constant
// query has a RETURNING clause.
func returningQueryResult(
	info *types.Info,
	graph *cfg.CFG,
	head *cfg.Block,
	object types.Object,
) bool {
	return slices.ContainsFunc(
		reachingAcquisitions(info, graph, head, object),
		func(call *ast.CallExpr) bool {
			return callQueryHasReturning(info, call)
		},
	)
}

// reachingAcquisitions returns the calls whose results are assigned to
// object by the assignments that reach head: walking each path backward
// from head, the last node that assigns object ends that path, and it
// contributes its call when it assigns object from a single call. An
// assignment nested in a function literal is not followed.
func reachingAcquisitions(
	info *types.Info,
	graph *cfg.CFG,
	head *cfg.Block,
	object types.Object,
) []*ast.CallExpr {
	predecessors := make(map[*cfg.Block][]*cfg.Block)
	for _, block := range graph.Blocks {
		for _, successor := range block.Succs {
			predecessors[successor] = append(predecessors[successor], block)
		}
	}
	calls := make([]*ast.CallExpr, 0)
	seen := make(map[*cfg.Block]bool)
	work := slices.Clone(predecessors[head])
	for len(work) > 0 {
		block := work[len(work) - 1]
		work = work[:len(work) - 1]
		if seen[block] || !block.Live {
			continue
		}
		seen[block] = true
		assigned := false
		for index := len(block.Nodes) - 1; index >= 0 && !assigned; index-- {
			node := block.Nodes[index]
			if !nodeAssignsObject(info, node, object) {
				continue
			}
			assigned = true
			acquisition, found := localCallAcquisitionAtNode(node)
			if found &&
				acquisition.identifiers[0] != nil &&
				info.ObjectOf(acquisition.identifiers[0]) == object {
				calls = append(calls, acquisition.call)
			}
		}
		if !assigned {
			work = append(work, predecessors[block]...)
		}
	}
	return calls
}

// nodeAssignsObject reports whether node is an assignment or variable
// specification whose left side names object directly.
func nodeAssignsObject(info *types.Info, node ast.Node, object types.Object) bool {
	switch node := node.(type) {
	case *ast.AssignStmt:
		return slices.ContainsFunc(
			node.Lhs,
			func(expression ast.Expr) bool {
				identifier, _ := ast.Unparen(expression).(*ast.Ident)
				return identifier != nil && info.ObjectOf(identifier) == object
			},
		)
	case *ast.ValueSpec:
		return slices.ContainsFunc(
			node.Names,
			func(identifier *ast.Ident) bool {
				return info.ObjectOf(identifier) == object
			},
		)
	}
	return false
}

// callQueryHasReturning reports whether the constant query of call has a
// RETURNING clause at any query level, read from the scanned statement so
// comments, string literals and dollar-quoted bodies never match. The query
// is the argument of a recognized database call, or otherwise the string
// parameter directly before a final variadic parameter, as in a local
// query(ctx, sql, args...) helper.
func callQueryHasReturning(info *types.Info, call *ast.CallExpr) bool {
	text, ok := callQueryText(info, call)
	if !ok {
		return false
	}
	returning := false
	for _, statement := range sqlscan.Scan(text).Statements {
		statement.Query.Walk(
			func(query *sqlscan.Query) {
				returning = returning ||
					query.Clause(sqlscan.ClauseReturning) != nil
			},
		)
	}
	return returning
}

// callQueryText returns the constant query text of a recognized database
// call, or of a call whose string parameter directly precedes a final
// variadic parameter.
func callQueryText(info *types.Info, call *ast.CallExpr) (string, bool) {
	if source, ok := callQuerySource(info, call); ok {
		return source.Text, true
	}
	signature, _ := types.Unalias(info.TypeOf(call.Fun)).(*types.Signature)
	if signature == nil ||
		!signature.Variadic() ||
		signature.Params().Len() < 2 ||
		len(call.Args) < signature.Params().Len() - 1 {
		return "", false
	}
	query := signature.Params().Len() - 2
	if !types.Identical(signature.Params().At(query).Type(), types.Typ[types.String]) {
		return "", false
	}
	return constantStringValue(info, call.Args[query])
}

// loopBreaksWithoutClose reports whether body contains a break that leaves
// loop, unlabeled at the loop's own level or labeled with the loop's label,
// and is not directly preceded in its statement list by a non-deferred
// Close on the receiver.
func loopBreaksWithoutClose(
	info *types.Info,
	body *ast.BlockStmt,
	loop *ast.ForStmt,
	receiver types.Object,
) bool {
	label := ""
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			labeled, _ := node.(*ast.LabeledStmt)
			if labeled != nil && labeled.Stmt == loop {
				label = labeled.Label.Name
			}
			return label == ""
		},
	)
	found := false
	ast.PreorderStack(
		loop.Body,
		nil,
		func(node ast.Node, stack []ast.Node) bool {
			branch, _ := node.(*ast.BranchStmt)
			found = found ||
				branch != nil &&
					branch.Tok == token.BREAK &&
					(branch.Label == nil && !breakTargetBetween(stack) ||
						branch.Label != nil &&
							branch.Label.Name == label) &&
					!closedBeforeBreak(
						info,
						stack[len(stack) - 1],
						branch,
						receiver,
					)
			_, literal := node.(*ast.FuncLit)
			return !found && !literal
		},
	)
	return found
}

// closedBeforeBreak reports whether the statement directly before branch in
// its enclosing statement list is a call to Close on the receiver.
func closedBeforeBreak(
	info *types.Info,
	parent ast.Node,
	branch ast.Stmt,
	receiver types.Object,
) bool {
	var statements []ast.Stmt
	switch parent := parent.(type) {
	case *ast.BlockStmt:
		statements = parent.List
	case *ast.CaseClause:
		statements = parent.Body
	case *ast.CommClause:
		statements = parent.Body
	}
	index := slices.Index(statements, branch)
	if index < 1 {
		return false
	}
	expression, _ := statements[index - 1].(*ast.ExprStmt)
	call, _ := ast.Unparen(expressionOf(expression)).(*ast.CallExpr)
	return call != nil && closeCallUsesObject(info, call, receiver)
}

func expressionOf(statement *ast.ExprStmt) ast.Expr {
	if statement == nil {
		return nil
	}
	return statement.X
}

// breakTargetBetween reports whether an unlabeled break under stack would
// leave an inner for, range, switch or select statement instead.
func breakTargetBetween(stack []ast.Node) bool {
	for _, node := range stack {
		switch node.(type) {
		case *ast.ForStmt,
			*ast.RangeStmt,
			*ast.SwitchStmt,
			*ast.TypeSwitchStmt,
			*ast.SelectStmt:
			return true
		}
	}
	return false
}

func nodeUsesIterationError(
	info *types.Info,
	node ast.Node,
	receiver types.Object,
	spec iterationErrorSpec,
) bool {
	used := false
	ast.PreorderStack(
		node,
		nil,
		func(current ast.Node, stack []ast.Node) bool {
			if _, nested := current.(*ast.FuncLit); nested {
				return false
			}
			call, ok := current.(*ast.CallExpr)
			if !ok {
				return !used
			}
			callReceiver, matched := iterationMethodReceiver(
				info,
				call,
				spec,
				spec.errorMethod,
			)
			if matched &&
				callReceiver == receiver &&
				iterationCallResultIsUsed(call, stack) {
				used = true
				return false
			}
			return !used
		},
	)
	return used
}

func iterationCallResultIsUsed(call *ast.CallExpr, stack []ast.Node) bool {
	if len(stack) == 0 {
		return true
	}
	for index := len(stack) - 1; index >= 0; index-- {
		switch parent := stack[index].(type) {
		case *ast.ParenExpr:
			continue
		case *ast.ExprStmt:
			return ast.Unparen(parent.X) != call
		case *ast.DeferStmt:
			return parent.Call != call
		case *ast.GoStmt:
			return parent.Call != call
		case *ast.AssignStmt:
			return iterationAssignmentCallResultIsUsed(parent, call)
		case *ast.ValueSpec:
			return iterationValueSpecCallResultIsUsed(parent, call)
		default:
			return true
		}
	}
	return true
}

func iterationAssignmentCallResultIsUsed(assignment *ast.AssignStmt, call *ast.CallExpr) bool {
	for index, expression := range assignment.Rhs {
		if ast.Unparen(expression) != call {
			continue
		}
		if len(assignment.Lhs) != len(assignment.Rhs) {
			return true
		}
		identifier, _ := assignment.Lhs[index].(*ast.Ident)
		return identifier == nil || identifier.Name != "_"
	}
	return true
}

func iterationValueSpecCallResultIsUsed(specification *ast.ValueSpec, call *ast.CallExpr) bool {
	for index, expression := range specification.Values {
		if ast.Unparen(expression) != call {
			continue
		}
		return len(specification.Names) != len(specification.Values) ||
			specification.Names[index].Name != "_"
	}
	return true
}

func nodeReassignsIterationObject(info *types.Info, node ast.Node, object types.Object) bool {
	assignment, ok := node.(*ast.AssignStmt)
	if !ok {
		return false
	}
	for _, expression := range assignment.Lhs {
		if directObject(info, expression) == object {
			return true
		}
	}
	return false
}

// borrowedIterationParameter reports whether receiver is a parameter of the
// analyzed function that the function never closes. Such a value is
// borrowed: the owner that closes it is expected to check its error.
func borrowedIterationParameter(ctx *ControlFlowContext, receiver types.Object) bool {
	var parameters *ast.FieldList
	switch function := ctx.Function().(type) {
	case *ast.FuncDecl:
		parameters = function.Type.Params
	case *ast.FuncLit:
		parameters = function.Type.Params
	}
	if parameters == nil ||
		receiver.Pos() < parameters.Pos() ||
		receiver.Pos() >= parameters.End() {
		return false
	}
	closed := false
	ast.Inspect(
		ctx.Body(),
		func(node ast.Node) bool {
			call, _ := node.(*ast.CallExpr)
			closed = closed ||
				call != nil && closeCallUsesObject(ctx.Info(), call, receiver)
			return !closed
		},
	)
	return !closed
}
