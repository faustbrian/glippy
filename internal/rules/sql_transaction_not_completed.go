package rules

import (
	"fmt"
	"go/ast"
	"go/types"

	"golang.org/x/tools/go/cfg"
)

type sqlTransactionNotCompletedRule struct{}

type sqlTransactionCandidate struct {
	identifier *ast.Ident
	object types.Object
	call *ast.CallExpr
	start obligationStart
	// acquisition is the statement that begins a transaction without an
	// acquisition error, such as tx := db.MustBegin(); it is nil for a
	// transaction followed by an err != nil guard.
	acquisition ast.Node
}

// NewSQLTransactionNotCompletedRule constructs the database transaction
// lifecycle rule for product registry composition.
func NewSQLTransactionNotCompletedRule() Rule {
	return sqlTransactionNotCompletedRule{}
}

func (sqlTransactionNotCompletedRule) Metadata() Metadata {
	return Metadata{
		ID: "sql-transaction-not-completed",
		Summary: "detects database transactions left without commit or rollback",
		Documentation: "pgx v5 and database/sql both require every successful transaction to end with Commit or Rollback. A locally owned transaction that reaches a normal return without either call can retain a pooled connection, locks, and transaction state. This rule follows the result of any function or method whose name starts with begin, in any letter case, and that returns (pgx.Tx, error), which covers pgx and pgxpool Begin and BeginTx, savepoints from Tx.Begin, and application wrappers around them, of database/sql DB.Begin, DB.BeginTx, and Conn.BeginTx, including methods promoted through embedding, and of sqlx Beginx, BeginTxx, MustBegin, and MustBeginTx. It follows the transaction through the shared control-flow graph after a conventional acquisition-error guard and consumes versioned helper effects and returned-alias contracts. A deferred Rollback covers every path.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetCorrectness},
		MinimumGoVersion: "1.25",
		Requirement: RequireControlFlow,
		RequiresEffectFacts: true,
		Categories: []Category{CategoryCorrectness, CategorySafety},
		KnownLimitations: []string{
			"A Commit or Rollback on the right of && or || in an if or for condition, a plain expression, an assignment's right-hand side, a return or a call argument, as in return ok && tx.Commit() == nil, directly or through a helper or method whose own Commit or Rollback sits there, runs only on some paths, so it does not complete the transaction unless the left operand is the value's own nil guard, value == nil || or value != nil &&. A hand-off there, or a callee that may hand the value off, still ends the obligation.",
			"Taking the value's address, as in cleanup(&value) or p := &value, hands it off, without checking what the holder of the pointer does, except as a formatting argument.",
			"The contract recognizes calls to a function or method whose name starts with begin, in any letter case, and that returns (pgx.Tx, error), database/sql DB.Begin, DB.BeginTx, and Conn.BeginTx calls, in assignments or one-spec initialized local var declarations followed immediately by an err != nil guard whose body returns; declarations containing multiple specifications and parallel multi-expression declarations remain conservative.",
			"A statically resolved helper in a selected local-source module that provably borrows the transaction leaves the obligation open; guaranteed Commit, Rollback, or transfer must cover every normally returning helper path.",
			"An exact returned-alias contract preserves the obligation when the result is assigned back to the same transaction variable; new alias bindings remain outside the tracked ownership identity.",
			"Dynamic calls, interface dispatch, recursion, wrapper finalizers, and helpers outside selected modules retain the conservative ownership-transfer behavior when no summary is available.",
			"pgx.BeginFunc and pgx.BeginTxFunc manage completion inside the callback and are not candidates. A function or method whose name starts with begin, in any letter case, and that returns (pgx.Tx, error) is assumed to start a transaction the caller owns; getters such as Tx, Current or TxFromContext are not candidates, and wrappers named otherwise, such as StartTx or NewTx, are missed. A transaction stored in a field transfers ownership and is not followed further.",
			"database/sql transactions are recognized only from DB.Begin, DB.BeginTx and Conn.BeginTx, including promoted methods; wrapper functions or interface methods returning (*sql.Tx, error) are not followed.",
			"sqlx transactions come from Beginx and BeginTxx on sqlx.DB and sqlx.Conn, followed by the same err != nil guard, and from DB.MustBegin and DB.MustBeginTx, which panic instead of returning an error. The embedded *sql.Tx, tx.Tx, and the copy tx.Unsafe() returns are the same transaction: tx.Tx.Commit() and tx.Unsafe().Rollback() complete it, and returning, storing or passing either one hands it on like tx itself. Passing the transaction to a package-level sqlx function as its query interface, as in sqlx.Get(tx, &value, query), only runs a statement and leaves the obligation open.",
			"Passing the value to a fmt function, or as an any-typed argument of a log or log/slog function or method such as log.Printf, slog.Info or slog.Any, only lends it for formatting and leaves the obligation open; a writer or handler passed to log.New, slog.New or a handler constructor is kept and transfers ownership.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Roll back an uncommitted pgx transaction",
				Incorrect: "tx, err := pool.Begin(ctx)\nif err != nil { return err }\n_, err = tx.Exec(ctx, query)\nreturn err",
				Correct: "tx, err := pool.Begin(ctx)\nif err != nil { return err }\ndefer tx.Rollback(ctx)\nif _, err = tx.Exec(ctx, query); err != nil { return err }\nreturn tx.Commit(ctx)",
			},
			{
				Title: "Rollback an uncommitted transaction",
				Incorrect: "tx, err := db.Begin()\nif err != nil { return err }\n_, err = tx.Exec(query)\nreturn err",
				Correct: "tx, err := db.Begin()\nif err != nil { return err }\ndefer tx.Rollback()\nif _, err = tx.Exec(query); err != nil { return err }\nreturn tx.Commit()",
			},
		},
	}
}

func (sqlTransactionNotCompletedRule) RunControlFlow(ctx *ControlFlowContext) ([]Finding, error) {
	if ctx == nil ||
		ctx.Body() == nil ||
		ctx.Graph() == nil ||
		ctx.Info() == nil ||
		ctx.Package() == nil {
		return nil, fmt.Errorf(
			"sql-transaction-not-completed requires a complete control-flow context",
		)
	}
	findings := make([]Finding, 0)
	for _, candidate := range sqlTransactionCandidates(ctx.Body(), ctx.Graph(), ctx.Info()) {
		if !sqlTransactionReturnsOpen(candidate, ctx) {
			continue
		}
		range_, err := ctx.Range(candidate.identifier)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "transaction-not-completed",
				Message: fmt.Sprintf(
					"transaction %q is not committed or rolled back on every normally returning path",
					candidate.identifier.Name,
				),
				Range: range_,
				Help: "defer tx.Rollback after the acquisition error check and commit on the successful path",
			},
		)
	}
	return findings, nil
}

func sqlTransactionCandidates(
	body *ast.BlockStmt,
	graph *cfg.CFG,
	info *types.Info,
) []sqlTransactionCandidate {
	doneBlocks := make(map[*ast.IfStmt]*cfg.Block)
	for _, block := range graph.Blocks {
		statement, ok := block.Stmt.(*ast.IfStmt)
		if block.Live && ok && block.Kind == cfg.KindIfDone {
			doneBlocks[statement] = block
		}
	}
	result := make([]sqlTransactionCandidate, 0)
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if _, nested := node.(*ast.FuncLit); nested {
				return false
			}
			block, ok := node.(*ast.BlockStmt)
			if !ok {
				return true
			}
			for index := 0; index < len(block.List); index++ {
				acquisition, found := localCallAcquisitionAtStatement(
					block.List[index],
				)
				if !found {
					continue
				}
				if candidate, panicking := sqlMustBeginCandidate(
					info,
					graph,
					acquisition,
				);
					panicking {
					result = append(result, candidate)
					continue
				}
				if index + 1 == len(block.List) {
					continue
				}
				identifier, object, errorObject, matched := sqlBeginAcquisition(
					info,
					acquisition,
				)
				guard, _ := block.List[index + 1].(*ast.IfStmt)
				start := doneBlocks[guard]
				if !matched ||
					!returningNonNilErrorGuard(info, guard, errorObject) ||
					start == nil ||
					!start.Live {
					continue
				}
				result = append(
					result,
					sqlTransactionCandidate{
						identifier: identifier,
						object: object,
						call: acquisition.call,
						start: obligationStartAt(start),
					},
				)
			}
			return true
		},
	)
	return result
}

func sqlBeginAcquisition(
	info *types.Info,
	acquisition localCallAcquisition,
) (*ast.Ident, types.Object, types.Object, bool) {
	if info == nil || acquisition.call == nil || len(acquisition.identifiers) != 2 {
		return nil, nil, nil, false
	}
	transaction := acquisition.identifiers[0]
	errorIdentifier := acquisition.identifiers[1]
	call := acquisition.call
	if transaction == nil ||
		transaction.Name == "_" ||
		errorIdentifier == nil ||
		errorIdentifier.Name == "_" ||
		call == nil ||
		!databaseBeginCall(info, call, info.TypeOf(transaction)) {
		return nil, nil, nil, false
	}
	transactionObject := info.ObjectOf(transaction)
	errorObject := info.ObjectOf(errorIdentifier)
	if transactionObject == nil || errorObject == nil {
		return nil, nil, nil, false
	}
	return transaction, transactionObject, errorObject, true
}

// sqlMustBeginCandidate returns the transaction an sqlx MustBegin or
// MustBeginTx call begins. The call panics instead of returning an error,
// so the transaction is open from the statement after the acquisition.
func sqlMustBeginCandidate(
	info *types.Info,
	graph *cfg.CFG,
	acquisition localCallAcquisition,
) (sqlTransactionCandidate, bool) {
	if len(acquisition.identifiers) != 1 || !sqlxMustBeginCall(info, acquisition.call) {
		return sqlTransactionCandidate{}, false
	}
	identifier := acquisition.identifiers[0]
	if identifier == nil || identifier.Name == "_" {
		return sqlTransactionCandidate{}, false
	}
	object := info.ObjectOf(identifier)
	start, found := obligationStartAfter(graph, acquisition.node)
	if object == nil || !found || !start.block.Live {
		return sqlTransactionCandidate{}, false
	}
	return sqlTransactionCandidate{
		identifier: identifier,
		object: object,
		call: acquisition.call,
		start: start,
		acquisition: acquisition.node,
	}, true
}

func sqlTransactionReturnsOpen(candidate sqlTransactionCandidate, ctx *ControlFlowContext) bool {
	info := ctx.Info()
	return obligationReachesOpenReturn(
		candidate.start,
		func(node ast.Node) obligationEffect {
			return objectObligationEffect(
				info,
				node,
				candidate.object,
				func(call *ast.CallExpr) bool {
					return sqlTransactionCompletionCall(
						info,
						call,
						candidate.object,
					)
				},
				nil,
				ctx.ParameterEffect,
				ParameterEffectTransactionComplete | ParameterEffectTransfer,
				ctx.ReturnAliasesArgument,
			)
		},
	)
}

func sqlTransactionCompletionCall(info *types.Info, call *ast.CallExpr, object types.Object) bool {
	if call == nil || len(call.Args) > 1 {
		return false
	}
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil || OwnedValueObject(info, selector.X) != object {
		return false
	}
	function, _ := selectionObject(info.Selections[selector]).(*types.Func)
	if function == nil ||
		function.Pkg() == nil ||
		function.Name() != "Commit" && function.Name() != "Rollback" {
		return false
	}
	return CompletesTransaction(function.Pkg().Path(), len(call.Args))
}
