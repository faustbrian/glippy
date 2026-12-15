package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
)

type statementOutsideTransactionRule struct{}

// poolStatementMethods lists the statement methods of the connection pools
// whose calls borrow a different connection than an open transaction.
var poolStatementMethods = map[string]map[string]map[string]bool{
	pgxpoolPackagePath: {
		"Pool": {
			"Query": true,
			"QueryRow": true,
			"Exec": true,
			"SendBatch": true,
			"CopyFrom": true,
		},
	},
	databaseSQLPackagePath: {
		"DB": {
			"Query": true,
			"QueryContext": true,
			"QueryRow": true,
			"QueryRowContext": true,
			"Exec": true,
			"ExecContext": true,
		},
	},
	sqlxPackagePath: {
		"DB": {
			"Get": true,
			"GetContext": true,
			"Select": true,
			"SelectContext": true,
			"Queryx": true,
			"QueryxContext": true,
			"QueryRowx": true,
			"QueryRowxContext": true,
			"NamedExec": true,
			"NamedExecContext": true,
			"NamedQuery": true,
			"NamedQueryContext": true,
			"MustExec": true,
			"MustExecContext": true,
		},
	},
}

// NewStatementOutsideTransactionRule constructs the rule that reports pool
// statements issued while a transaction begun on the same pool is open.
func NewStatementOutsideTransactionRule() Rule {
	return statementOutsideTransactionRule{}
}

func (statementOutsideTransactionRule) Metadata() Metadata {
	return Metadata{
		ID: "statement-outside-transaction",
		Summary: "detects pool statements issued while a transaction from the same pool is open",
		Documentation: "A transaction begun on a *pgxpool.Pool, *sql.DB or *sqlx.DB holds one pooled connection. A Query, QueryRow, Exec, SendBatch or CopyFrom call made on the same pool before that transaction commits or rolls back borrows a second connection, so it does not see the transaction's uncommitted writes, and its own writes are not rolled back with the transaction. Each request on this path needs two connections at once; when as many requests as the pool has connections each hold their transaction and wait for a second connection, none can proceed, and every one of them waits until its context expires, or indefinitely without a deadline. This rule follows each transaction from its acquisition guard through the shared control-flow graph and reports statement calls on the same pool expression until Commit, Rollback, or an ownership transfer ends the transaction. A deferred Rollback does not end it early.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireControlFlow,
		RequiresEffectFacts: true,
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"A Commit or Rollback on the right of && or || in an if or for condition, a plain expression, an assignment's right-hand side, a return or a call argument, as in return ok && tx.Commit() == nil, directly or through a helper or method whose own Commit or Rollback sits there, runs only on some paths, so it does not end the transaction, and a pool statement after it is still reported unless the left operand is the value's own nil guard, value == nil || or value != nil &&. A hand-off there, or a callee that may hand the value off, still ends the obligation.",
			"Taking the transaction's address, as in run(&tx), ends the window in which statements outside it are reported, since the callee may complete it.",
			"On an *sqlx.DB, the statement methods are the promoted database/sql ones and sqlx Get, Select, Queryx, QueryRowx, NamedExec, NamedQuery and MustExec with their Context variants; package-level sqlx functions that receive the pool, such as sqlx.Get(db, &value, query), are not reported.",
			"The pool is matched by the identifier or field-selector path used to begin the transaction, such as pool or s.pool; a copy of the pool in another variable, a pool passed to a helper, and wrappers around the pool are not followed.",
			"Transactions are the ones sql-transaction-not-completed tracks: calls returning (pgx.Tx, error), database/sql Begin methods and sqlx Beginx and BeginTxx, followed by a returning error guard, and sqlx MustBegin and MustBeginTx; only a Begin made directly on a *pgxpool.Pool, *sql.DB or *sqlx.DB names the pool to watch.",
			"Statements inside function literals, goroutines and deferred calls are not reported.",
			"Passing the transaction to a fmt function, or as an any-typed argument of a log or log/slog function or method, only formats it, so the transaction stays open and later pool statements are still reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Run the statement inside the transaction",
				Incorrect: "tx, err := pool.Begin(ctx)\nif err != nil { return err }\ndefer tx.Rollback(ctx)\n_, err = pool.Exec(ctx, insertAudit)",
				Correct: "tx, err := pool.Begin(ctx)\nif err != nil { return err }\ndefer tx.Rollback(ctx)\n_, err = tx.Exec(ctx, insertAudit)",
			},
		},
	}
}

func (statementOutsideTransactionRule) RunControlFlow(ctx *ControlFlowContext) ([]Finding, error) {
	if ctx == nil ||
		ctx.Body() == nil ||
		ctx.Graph() == nil ||
		ctx.Info() == nil ||
		ctx.Package() == nil {
		return nil, fmt.Errorf(
			"statement-outside-transaction requires a complete control-flow context",
		)
	}
	info := ctx.Info()
	findings := make([]Finding, 0)
	reported := make(map[token.Pos]bool)
	for _, candidate := range sqlTransactionCandidates(ctx.Body(), ctx.Graph(), info) {
		pool, root, found := transactionPool(info, candidate.call)
		if !found {
			continue
		}
		for _, call := range statementsWhileTransactionOpen(ctx, candidate, pool, root) {
			if reported[call.Pos()] {
				continue
			}
			reported[call.Pos()] = true
			range_, err := ctx.Range(call)
			if err != nil {
				return nil, err
			}
			findings = append(
				findings,
				Finding{
					MessageKey: "statement-outside-transaction",
					Message: fmt.Sprintf(
						"statement on %s runs outside the open transaction %q",
						pool,
						candidate.identifier.Name,
					),
					Range: range_,
					Help: "run the statement on the transaction, or end the transaction before using the pool",
				},
			)
		}
	}
	return findings, nil
}

// transactionPool returns the stable expression path and root object of the
// *pgxpool.Pool or *sql.DB a transaction was begun on.
func transactionPool(info *types.Info, call *ast.CallExpr) (string, types.Object, bool) {
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil ||
		!stableSelectorPath(selector.X) ||
		!namedReceiver(info.TypeOf(selector.X), pgxpoolPackagePath, "Pool") &&
			!namedReceiver(info.TypeOf(selector.X), databaseSQLPackagePath, "DB") &&
			!namedReceiver(info.TypeOf(selector.X), sqlxPackagePath, "DB") {
		return "", nil, false
	}
	return types.ExprString(
		ast.Unparen(selector.X),
	), expressionRootObject(info, selector.X), true
}

// stableSelectorPath reports whether expression is an identifier or a chain
// of field selections rooted at one, such as s.store.pool.
func stableSelectorPath(expression ast.Expr) bool {
	switch expression := ast.Unparen(expression).(type) {
	case *ast.Ident:
		return true
	case *ast.SelectorExpr:
		return stableSelectorPath(expression.X)
	default:
		return false
	}
}

func statementsWhileTransactionOpen(
	ctx *ControlFlowContext,
	candidate sqlTransactionCandidate,
	pool string,
	root types.Object,
) []*ast.CallExpr {
	info := ctx.Info()
	result := make([]*ast.CallExpr, 0)
	work := []obligationWork{{block: candidate.start.block, offset: candidate.start.offset}}
	seen := make(map[obligationWork]bool)
	for len(work) > 0 {
		current := work[len(work) - 1]
		work = work[:len(work) - 1]
		if !current.block.Live || seen[current] {
			continue
		}
		seen[current] = true
		ended := false
		for _, node := range current.block.Nodes[current.offset:] {
			if transactionEndsAt(ctx, node, candidate.object) {
				ended = true
				break
			}
			result = append(result, poolStatementCalls(info, node, pool, root)...)
		}
		if ended {
			continue
		}
		for _, successor := range current.block.Succs {
			work = append(work, obligationWork{block: successor})
		}
	}
	return result
}

// transactionEndsAt reports whether node commits, rolls back, transfers or
// replaces the transaction. Deferred and asynchronous calls run later and do
// not end the transaction at this point.
func transactionEndsAt(ctx *ControlFlowContext, node ast.Node, transaction types.Object) bool {
	switch node.(type) {
	case *ast.DeferStmt, *ast.GoStmt:
		return false
	}
	info := ctx.Info()
	return objectObligationEffect(
		info,
		node,
		transaction,
		func(call *ast.CallExpr) bool {
			return sqlTransactionCompletionCall(info, call, transaction)
		},
		nil,
		ctx.ParameterEffect,
		ParameterEffectTransactionComplete | ParameterEffectTransfer,
		ctx.ReturnAliasesArgument,
	) !=
		obligationOpen
}

func poolStatementCalls(
	info *types.Info,
	node ast.Node,
	pool string,
	root types.Object,
) []*ast.CallExpr {
	result := make([]*ast.CallExpr, 0)
	ast.Inspect(
		node,
		func(current ast.Node) bool {
			switch current := current.(type) {
			case *ast.FuncLit, *ast.DeferStmt, *ast.GoStmt:
				return false
			case *ast.CallExpr:
				if poolStatementCall(info, current, pool, root) {
					result = append(result, current)
				}
			}
			return true
		},
	)
	return result
}

func poolStatementCall(info *types.Info, call *ast.CallExpr, pool string, root types.Object) bool {
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	function, _ := selectionObject(info.Selections[selector]).(*types.Func)
	if function == nil ||
		function.Pkg() == nil ||
		types.ExprString(ast.Unparen(selector.X)) != pool ||
		expressionRootObject(info, selector.X) != root {
		return false
	}
	receiver := declaredReceiver(function)
	for typeName, methods := range poolStatementMethods[function.Pkg().Path()] {
		if methods[function.Name()] &&
			namedReceiver(receiver, function.Pkg().Path(), typeName) {
			return true
		}
	}
	return false
}
