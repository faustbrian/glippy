package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
)

type pgxBatchNotClosedRule struct{}

type pgxBatchResultCountRule struct{}

// NewPGXBatchNotClosedRule constructs the pgx v5 batch results lifecycle
// rule for product registry composition.
func NewPGXBatchNotClosedRule() Rule {
	return pgxBatchNotClosedRule{}
}

// NewPGXBatchResultCountRule constructs the rule that compares queued and
// read pgx v5 batch results.
func NewPGXBatchResultCountRule() Rule {
	return pgxBatchResultCountRule{}
}

func (pgxBatchNotClosedRule) Metadata() Metadata {
	return Metadata{
		ID: "pgx-batch-not-closed",
		Summary: "detects pgx batch results left open on a returning path",
		Documentation: "pgx v5 BatchResults hold their connection until Close runs. Until then the connection is busy, so the next query on it fails with conn busy, and on a pool the connection is never returned. This rule follows locally acquired pgx.BatchResults, from SendBatch on a connection, transaction or pool or from any call returning that type, through the shared control-flow graph and reports when a normally returning path reaches neither Close nor an ownership hand-off. A deferred Close covers every path.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetCorrectness},
		MinimumGoVersion: "1.25",
		Requirement: RequireControlFlow,
		RequiresEffectFacts: true,
		Categories: []Category{CategoryCorrectness, CategorySafety},
		KnownLimitations: []string{
			"Taking the value's address, as in cleanup(&value) or p := &value, hands it off, without checking what the holder of the pointer does, except as a formatting argument.",
			"Candidates are identifier-backed local assignments or one-spec initialized local var declarations of a call whose result has the exact type pgx.BatchResults; results stored in fields or containers transfer ownership and are not followed.",
			"A statically resolved helper in a selected local-source module that provably borrows the results leaves the obligation open; helpers outside those modules, dynamic calls, and function literals that capture the results transfer ownership conservatively.",
			"A deferred function literal declared before the acquisition, in a block or case body that encloses it and is not a loop body reusing a variable declared outside the loop, counts as closing the results on every return when it calls Close on them anywhere in its body, even conditionally, though overwriting the results still reports; results acquired in case bodies and if init statements are followed too.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Close batch results",
				Incorrect: "results := pool.SendBatch(ctx, batch)\n_, err := results.Exec()\nreturn err",
				Correct: "results := pool.SendBatch(ctx, batch)\ndefer results.Close()\n_, err := results.Exec()\nreturn err",
			},
		},
	}
}

var pgxBatchResource = pgxResourceSpec{
	ruleID: "pgx-batch-not-closed",
	acquired: func(_ *ControlFlowContext, _ *ast.CallExpr, result types.Type) bool {
		return namedReceiver(result, pgxPackagePath, "BatchResults")
	},
	released: func(info *types.Info, call *ast.CallExpr, object types.Object) bool {
		return pgxMethodCallOn(info, call, object, "Close")
	},
	acceptedEffects: ParameterEffectClose | ParameterEffectTransfer,
	messageKey: "batch-not-closed",
	message: "batch results %q are not closed on every normally returning path",
	help: "defer results.Close() right after SendBatch",
}

func (pgxBatchNotClosedRule) RunControlFlow(ctx *ControlFlowContext) ([]Finding, error) {
	return runPGXResourceNotReleased(ctx, pgxBatchResource)
}

func (pgxBatchResultCountRule) Metadata() Metadata {
	return Metadata{
		ID: "pgx-batch-result-count",
		Summary: "detects pgx batches read a different number of times than they were queued",
		Documentation: "pgx v5 returns one result per queued statement, in queue order. Reading fewer results than were queued leaves the errors of the remaining statements to Close, where they are often ignored; reading more returns an error that names no statement. Either way an error is attributed to the wrong statement or lost. This rule reports a pgx.Batch built in one function with a fixed number of Queue calls, sent with SendBatch, whose results are read with Exec, Query or QueryRow a different fixed number of times in the same function. Reading fewer results is reported only when no Close call on the results has its error used, since a checked Close returns the remaining statements' first error.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetCorrectness},
		MinimumGoVersion: "1.25",
		Requirement: RequireControlFlow,
		Categories: []Category{CategoryCorrectness},
		KnownLimitations: []string{
			"Counts are taken only when the batch is a local variable declared once as var b pgx.Batch, an element-free pgx.Batch{} or &pgx.Batch{} literal, or new(pgx.Batch) and never reassigned, so a batch built by a helper or from a QueuedQueries literal is skipped; every Queue call and every result read is outside loops and function literals, no Queue result is used for a callback, and neither the batch nor the results are passed elsewhere; any other shape is skipped.",
			"A Queue call or result read inside an if or else branch or a switch or select case skips the batch, because the number of times it runs is not fixed.",
			"Reading fewer results than were queued is not reported when the error of a Close call on the results is used, because Close reads the remaining results and returns their first error.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Read every queued result",
				Incorrect: "batch.Queue(insertA)\nbatch.Queue(insertB)\nresults := tx.SendBatch(ctx, batch)\ndefer results.Close()\n_, err := results.Exec()\nreturn err",
				Correct: "batch.Queue(insertA)\nbatch.Queue(insertB)\nresults := tx.SendBatch(ctx, batch)\ndefer results.Close()\nif _, err := results.Exec(); err != nil { return err }\n_, err := results.Exec()\nreturn err",
			},
		},
	}
}

func (pgxBatchResultCountRule) RunControlFlow(ctx *ControlFlowContext) ([]Finding, error) {
	if ctx == nil || ctx.Body() == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"pgx-batch-result-count requires a complete control-flow context",
		)
	}
	info := ctx.Info()
	body := ctx.Body()
	findings := make([]Finding, 0)
	sends := batchSends(info, body)
	sendCalls := make(map[*ast.CallExpr]bool, len(sends))
	for _, send := range sends {
		sendCalls[send.call] = true
	}
	for _, send := range sends {
		if !batchDeclaredEmpty(info, body, send.batch) {
			continue
		}
		queued, readable := countBatchUses(info, body, send.batch, batchQueueUse(sendCalls))
		read, countable := countBatchUses(info, body, send.results, batchReadUse)
		if !readable ||
			!countable ||
			queued == read ||
			read < queued && batchCloseChecked(info, body, send.results) {
			continue
		}
		range_, err := ctx.Range(send.call)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "batch-result-count",
				Message: fmt.Sprintf(
					"batch queues %d statements but its results are read %d times",
					queued,
					read,
				),
				Range: range_,
				Help: "read exactly one result per queued statement, in queue order, before closing the results",
			},
		)
	}
	return findings, nil
}

type batchSend struct {
	call *ast.CallExpr
	batch types.Object
	results types.Object
}

// batchSends returns the SendBatch calls in body whose batch argument is a
// variable declared in body, passed directly or by address, and whose
// results are assigned to a local variable. A batch received as a parameter
// was built elsewhere, so its queue count is unknown.
func batchSends(info *types.Info, body *ast.BlockStmt) []batchSend {
	result := make([]batchSend, 0)
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if _, nested := node.(*ast.FuncLit); nested {
				return false
			}
			statement, _ := node.(ast.Stmt)
			acquisition, found := localCallAcquisitionAtStatement(statement)
			if !found ||
				len(acquisition.identifiers) != 1 ||
				len(acquisition.call.Args) != 2 ||
				!namedReceiver(
					info.TypeOf(acquisition.call),
					pgxPackagePath,
					"BatchResults",
				) {
				return true
			}
			argument := ast.Unparen(acquisition.call.Args[1])
			if unary, address := argument.(*ast.UnaryExpr); address {
				argument = unary.X
			}
			batch := directObject(info, argument)
			results := info.ObjectOf(acquisition.identifiers[0])
			if batch != nil &&
				results != nil &&
				body.Pos() <= batch.Pos() &&
				batch.Pos() < body.End() {
				result = append(
					result,
					batchSend{
						call: acquisition.call,
						batch: batch,
						results: results,
					},
				)
			}
			return true
		},
	)
	return result
}

type batchUse int

const (
	batchOtherUse batchUse = iota
	batchCountedUse
	batchNeutralUse
)

// countBatchUses counts the uses of object that classify reports as
// counted, and reports false when any use is in a loop or function literal
// or is not understood.
func countBatchUses(
	info *types.Info,
	body *ast.BlockStmt,
	object types.Object,
	classify func(*types.Info, ast.Node, []ast.Node) batchUse,
) (int, bool) {
	count := 0
	countable := true
	ast.PreorderStack(
		body,
		nil,
		func(node ast.Node, stack []ast.Node) bool {
			identifier, _ := node.(*ast.Ident)
			if identifier == nil || info.Uses[identifier] != object || !countable {
				return countable
			}
			switch classify(info, identifier, stack) {
			case batchCountedUse:
				count++
				countable = !insideLoopLiteralOrBranch(stack)
			case batchOtherUse:
				countable = false
			}
			return countable
		},
	)
	return count, countable
}

// batchQueueUse classifies a use of the batch: a Queue call whose result is
// discarded counts, the address or value passed to SendBatch is neutral,
// and anything else, including a Queue call whose QueuedQuery is used for a
// callback, is not understood.
func batchQueueUse(
	sendCalls map[*ast.CallExpr]bool,
) func(*types.Info, ast.Node, []ast.Node) batchUse {
	return func(_ *types.Info, identifier ast.Node, stack []ast.Node) batchUse {
		parent := stackParent(stack, 0)
		if unary, address := parent.(*ast.UnaryExpr); address && unary.X == identifier {
			parent = stackParent(stack, 1)
		}
		if call, isCall := parent.(*ast.CallExpr); isCall && sendCalls[call] {
			return batchNeutralUse
		}
		selector, _ := parent.(*ast.SelectorExpr)
		statement, _ := stackParent(stack, 2).(*ast.ExprStmt)
		if selector != nil && selector.Sel.Name == "Queue" && statement != nil {
			return batchCountedUse
		}
		return batchOtherUse
	}
}

// batchDeclaredEmpty reports whether the batch is declared exactly once in
// body, as var b pgx.Batch, an element-free pgx.Batch{} or &pgx.Batch{}
// literal, or new(pgx.Batch), and never assigned again. A batch built by a
// helper or from a QueuedQueries literal holds statements this function
// cannot count.
func batchDeclaredEmpty(info *types.Info, body *ast.BlockStmt, batch types.Object) bool {
	declarations := 0
	empty := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.AssignStmt:
				for index, target := range node.Lhs {
					identifier, _ := target.(*ast.Ident)
					if identifier == nil || info.ObjectOf(identifier) != batch {
						continue
					}
					declarations++
					empty = len(node.Lhs) == len(node.Rhs) &&
						emptyBatchExpression(info, node.Rhs[index])
				}
			case *ast.ValueSpec:
				for index, name := range node.Names {
					if info.ObjectOf(name) != batch {
						continue
					}
					declarations++
					empty = len(node.Values) == 0 ||
						len(node.Values) == len(node.Names) &&
							emptyBatchExpression(
								info,
								node.Values[index],
							)
				}
			}
			return true
		},
	)
	return declarations == 1 && empty
}

func emptyBatchExpression(info *types.Info, expression ast.Expr) bool {
	expression = ast.Unparen(expression)
	if unary, address := expression.(*ast.UnaryExpr); address && unary.Op == token.AND {
		expression = ast.Unparen(unary.X)
	}
	switch expression := expression.(type) {
	case *ast.CompositeLit:
		return len(expression.Elts) == 0
	case *ast.CallExpr:
		function, _ := ast.Unparen(expression.Fun).(*ast.Ident)
		builtin, _ := info.Uses[function].(*types.Builtin)
		return builtin != nil && builtin.Name() == "new"
	}
	return false
}

var batchReadMethods = map[string]bool{"Exec": true, "Query": true, "QueryRow": true}

// batchReadUse classifies a use of the batch results: an Exec, Query or
// QueryRow call counts, Close and a nil comparison are neutral, and
// anything else is not understood.
func batchReadUse(info *types.Info, _ ast.Node, stack []ast.Node) batchUse {
	selector, _ := stackParent(stack, 0).(*ast.SelectorExpr)
	_, called := stackParent(stack, 1).(*ast.CallExpr)
	comparison, _ := stackParent(stack, 0).(*ast.BinaryExpr)
	switch {
	case comparison != nil &&
		(comparison.Op == token.EQL || comparison.Op == token.NEQ) &&
		(isNilIdentifierExpression(info, comparison.X) ||
			isNilIdentifierExpression(info, comparison.Y)):
		return batchNeutralUse
	case selector != nil && called && batchReadMethods[selector.Sel.Name]:
		return batchCountedUse
	case selector != nil && called && selector.Sel.Name == "Close":
		return batchNeutralUse
	default:
		return batchOtherUse
	}
}

// stackParent returns the ancestor depth levels above the current node's
// parent, or nil.
func stackParent(stack []ast.Node, depth int) ast.Node {
	index := len(stack) - 1 - depth
	if index < 0 {
		return nil
	}
	return stack[index]
}

// insideLoopLiteralOrBranch reports whether the node whose ancestors are
// stack runs a variable number of times: in a loop, a function literal, a
// branch of an if statement or a case of a switch or select. The init and
// condition of an if statement run unconditionally.
func insideLoopLiteralOrBranch(stack []ast.Node) bool {
	for index, node := range stack {
		switch node := node.(type) {
		case *ast.ForStmt, *ast.RangeStmt, *ast.FuncLit, *ast.CaseClause, *ast.CommClause:
			return true
		case *ast.IfStmt:
			if index + 1 < len(stack) &&
				(stack[index + 1] == node.Body || stack[index + 1] == node.Else) {
				return true
			}
		}
	}
	return false
}

// batchCloseChecked reports whether any Close call on the results has its
// error used, as in return results.Close() or err = results.Close(). Close
// reads every unread result and returns the first error, so reading fewer
// results than were queued and checking Close loses nothing.
func batchCloseChecked(info *types.Info, body *ast.BlockStmt, results types.Object) bool {
	checked := false
	ast.PreorderStack(
		body,
		nil,
		func(node ast.Node, stack []ast.Node) bool {
			call, _ := node.(*ast.CallExpr)
			if checked ||
				call == nil ||
				!pgxMethodCallOn(info, call, results, "Close") {
				return !checked
			}
			switch parent := stackParent(stack, 0).(type) {
			case *ast.ExprStmt, *ast.DeferStmt, *ast.GoStmt:
			case *ast.AssignStmt:
				for _, target := range parent.Lhs {
					identifier, _ := target.(*ast.Ident)
					checked = checked ||
						identifier == nil ||
						identifier.Name != "_"
				}
			default:
				checked = true
			}
			return !checked
		},
	)
	return checked
}
