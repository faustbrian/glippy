package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"strings"

	"github.com/faustbrian/glippy/internal/source"
	"golang.org/x/tools/go/cfg"
	"golang.org/x/tools/go/types/typeutil"
)

type sqlTransactionNotCommittedRule struct{}

// NewSQLTransactionNotCommittedRule constructs the rule that reports owned
// transactions that are not committed on a successful return or that are
// committed before an error return.
func NewSQLTransactionNotCommittedRule() Rule {
	return sqlTransactionNotCommittedRule{}
}

func (sqlTransactionNotCommittedRule) Metadata() Metadata {
	return Metadata{
		ID: "sql-transaction-not-committed",
		Summary: "detects transactions not committed on success or committed before an error return",
		Documentation: "A deferred Rollback ends a transaction on every path, so sql-transaction-not-completed accepts a function that defers Rollback, writes, and returns success without ever calling Commit; every write is rolled back when the function returns. The reverse is wrong too: a function that commits and then returns a non-nil error tells its caller the work failed after it was made durable, and a caller that retries repeats it. This rule follows the transactions sql-transaction-not-completed tracks, from pgx and pgxpool, database/sql and sqlx, through the shared control-flow graph. It reports a return that reports success, by returning nil or an error variable that may hold nil or by having no error result, after the transaction ran a write and deferred a Rollback, and before it was committed or explicitly rolled back. It reports a return of a proven non-nil error after a write and a successful Commit, and a Commit whose error is dropped. Returning, storing or handing the transaction to a helper whose effect summary is unknown transfers ownership and ends the check, as does a helper that the effect summaries prove completes it.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetCorrectness},
		MinimumGoVersion: "1.25",
		Requirement: RequireControlFlow,
		RequiresEffectFacts: true,
		Categories: []Category{CategoryCorrectness, CategorySafety},
		KnownLimitations: []string{
			"A Commit on the right of && or || in an if or for condition, a plain expression, an assignment's right-hand side, a return or a call argument, as in return ok && tx.Commit() == nil, directly or through a helper or method whose own Commit sits there, runs only on some paths, so it does not commit the transaction unless the left operand is the value's own nil guard, value == nil || or value != nil &&. A hand-off there, or a callee that may hand the value off, still ends the obligation.",
			"Taking the value's address, as in cleanup(&value) or p := &value, hands it off, without checking what the holder of the pointer does, except as a formatting argument.",
			"Transactions are the ones sql-transaction-not-completed recognizes: a call to a function or method whose name starts with begin and that returns (pgx.Tx, error), database/sql DB.Begin, DB.BeginTx and Conn.BeginTx, and sqlx Beginx and BeginTxx, each followed directly by a returning err != nil guard, and sqlx MustBegin and MustBeginTx. pgx.BeginFunc and pgx.BeginTxFunc callbacks are completed by pgx and are not checked.",
			"A missing Commit is reported only on a path that deferred a Rollback, or a function literal that only rolls back. A transaction with no deferred Rollback that is never completed belongs to sql-transaction-not-completed, so the two rules do not report the same return.",
			"A missing Commit, and an error return after Commit, are reported only after a write the rule can see on the path: Exec, ExecContext, MustExec, MustExecContext, NamedExec, NamedExecContext, CopyFrom or SendBatch on the transaction, unless the statement's leading constant starts with SELECT, SET, SHOW or RESET, or Query, QueryRow, Get or Select variants whose leading constant starts with INSERT, UPDATE, DELETE or MERGE. The leading constant is the whole constant, the left operand of a + chain, or the format of an fmt.Sprintf call; a query built any other way counts as a write for the Exec variants and as a read for the query variants. Read-only transactions that end with a deferred Rollback, or that commit and then return an error such as a not-found sentinel, stay silent.",
			"Writes the rule does not see: helpers that borrow the transaction, prepared statements run through tx.Prepare or tx.Stmt, package functions such as sqlx.NamedExec(tx, ...), and a query method running a WITH ... INSERT statement. A leading SQL comment hides the statement keyword, and LOCK, DECLARE and EXPLAIN statements run through Exec count as writes.",
			"An explicit Rollback that is not deferred ends the check, so a function that writes, rolls back on purpose and returns nil, such as a dry run, is not reported. A deferred Rollback, or a deferred function literal that only rolls the transaction back, does not end it.",
			"A return reports success when the function has no error result, or when its error is the nil literal or a local error variable, such as the err of the last statement, that was not proven non-nil on the path. Once a path proves any error non-nil, through an err != nil or err == sentinel test, a case other than nil in a switch on an error variable, or a true errors.Is or errors.As test, no later return on that path is checked for a missing Commit, even after the variable is reassigned, as in err = fmt.Errorf(\"save: %w\", err). Any other returned error, such as a call like return row.Scan(&v) or return failure(), is not treated as success. Type switches on the error prove nothing.",
			"A function without an error result reports success on every return, so its failure returns must roll the transaction back explicitly rather than rely on the deferred Rollback. Functions in _test.go files, including testify suite methods, and functions that receive a *testing.T, *testing.B or testing.TB, which are tests and their helpers, are skipped.",
			"A return reports an error after Commit when its error is proven non-nil after the Commit: a variable proven non-nil on the path after Commit, a package-level error variable, including qualified ones such as sql.ErrNoRows, a composite literal, an errors.New call, or an fmt.Errorf call that wraps no local error variable left unproven after the Commit. A variable proven non-nil before Commit, such as a processing error recorded in the transaction and then returned or wrapped, is not treated as proven.",
			"A Commit counts as successful on the path where its assigned error is not proven non-nil. A Commit used in any shape other than return, assignment to one variable, an expression statement, a blank assignment or a defer, such as tx.Commit() != nil, ends the check.",
			"A helper that the effect summaries prove completes the transaction ends the check whether it commits or rolls back, so a helper that only rolls back and a later successful return are not reported, and a helper commit followed by an error return is not reported either. Dynamic calls, interface dispatch and helpers outside the selected modules transfer ownership and end the check.",
			"A deferred function literal that uses the transaction for anything other than Rollback, such as one that commits when the named error result is nil, ends the check.",
			"The opt-in discarded-error and blank-error-discard rules also report a dropped Commit error, so enabling them adds a second diagnostic for the same call.",
			"Path states are bounded; when a function exceeds the bound, only its dropped Commit errors are reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Commit before reporting success",
				Incorrect: "tx, err := db.Begin()\nif err != nil { return err }\ndefer tx.Rollback()\nif _, err = tx.Exec(query); err != nil { return err }\nreturn nil",
				Correct: "tx, err := db.Begin()\nif err != nil { return err }\ndefer tx.Rollback()\nif _, err = tx.Exec(query); err != nil { return err }\nreturn tx.Commit()",
			},
			{
				Title: "Finish fallible work before committing",
				Incorrect: "if err := tx.Commit(ctx); err != nil { return err }\nif err := validate(); err != nil { return err }\nreturn nil",
				Correct: "if err := validate(); err != nil { return err }\nreturn tx.Commit(ctx)",
			},
		},
	}
}

func (sqlTransactionNotCommittedRule) RunControlFlow(ctx *ControlFlowContext) ([]Finding, error) {
	if ctx == nil ||
		ctx.Function() == nil ||
		ctx.Body() == nil ||
		ctx.Graph() == nil ||
		ctx.Info() == nil ||
		ctx.Package() == nil {
		return nil, fmt.Errorf(
			"sql-transaction-not-committed requires a complete control-flow context",
		)
	}
	signature := functionSignature(ctx.Info(), ctx.Function())
	if signature == nil {
		return nil, fmt.Errorf(
			"sql-transaction-not-committed requires a function signature",
		)
	}
	findings := make([]Finding, 0)
	if testingFunction(signature) || strings.HasSuffix(ctx.File().Path(), "_test.go") {
		return findings, nil
	}
	for _, candidate := range sqlTransactionCandidates(ctx.Body(), ctx.Graph(), ctx.Info()) {
		walk := newCommitWalk(ctx, candidate, signature)
		walk.run()
		for _, issue := range walk.issues {
			finding, err := walk.finding(issue)
			if err != nil {
				return nil, err
			}
			findings = append(findings, finding)
		}
	}
	return findings, nil
}

// testingFunction reports whether a function receives a *testing.T,
// *testing.B or testing.TB, as tests and their helpers do.
func testingFunction(signature *types.Signature) bool {
	for index := range signature.Params().Len() {
		type_ := signature.Params().At(index).Type()
		if pointer, isPointer := type_.(*types.Pointer); isPointer {
			type_ = pointer.Elem()
		}
		named, _ := types.Unalias(type_).(*types.Named)
		if named == nil ||
			named.Obj().Pkg() == nil ||
			named.Obj().Pkg().Path() != "testing" {
			continue
		}
		switch named.Obj().Name() {
		case "T", "B", "TB":
			return true
		}
	}
	return false
}

// functionSignature returns the signature of a function declaration or
// literal.
func functionSignature(info *types.Info, function ast.Node) *types.Signature {
	var type_ types.Type
	switch function := function.(type) {
	case *ast.FuncDecl:
		type_ = info.TypeOf(function.Name)
	case *ast.FuncLit:
		type_ = info.TypeOf(function)
	}
	signature, _ := type_.(*types.Signature)
	return signature
}

// commitWalkLimit bounds the path states one transaction explores.
const commitWalkLimit = 20000

type commitPhase uint8

const (
	// commitPhaseOpen is an owned transaction that is not committed.
	commitPhaseOpen commitPhase = iota
	// commitPhaseCommitted is a transaction after a Commit that did not
	// fail on this path.
	commitPhaseCommitted
	// commitPhaseSettled ends the check: the transaction was rolled back,
	// handed on, or completed in a way the rule does not follow.
	commitPhaseSettled
)

type commitState struct {
	phase commitPhase
	// written is true once the path ran a write on the transaction.
	written bool
	// commitError holds the error variable a Commit was assigned to.
	commitError types.Object
	// failed has one bit per error variable proven non-nil on the path.
	failed uint64
	// failurePath is true once the path proved any error non-nil. Unlike
	// failed it survives reassignment, so err = fmt.Errorf(..., err) on a
	// failure path is still a failure.
	failurePath bool
	// rollbackDeferred is true once the path deferred a Rollback.
	rollbackDeferred bool
}

type commitWork struct {
	block *cfg.Block
	offset int
	state commitState
}

type commitIssueKind uint8

const (
	commitIssueUncommitted commitIssueKind = iota
	commitIssueCommittedFailure
	commitIssueDroppedCommit
)

type commitIssue struct {
	kind commitIssueKind
	node ast.Node
}

type commitWalk struct {
	ctx *ControlFlowContext
	info *types.Info
	candidate sqlTransactionCandidate
	results *types.Tuple
	errorResult int
	errorBits map[types.Object]uint
	// caseTags maps each expression of a switch case to the switch tag.
	caseTags map[ast.Expr]ast.Expr
	issues []commitIssue
	reported map[commitIssue]bool
}

func newCommitWalk(
	ctx *ControlFlowContext,
	candidate sqlTransactionCandidate,
	signature *types.Signature,
) *commitWalk {
	walk := &commitWalk{
		ctx: ctx,
		info: ctx.Info(),
		candidate: candidate,
		results: signature.Results(),
		errorResult: -1,
		errorBits: make(map[types.Object]uint),
		reported: make(map[commitIssue]bool),
	}
	walk.caseTags = walk.switchCaseTags(ctx.Body())
	for index := walk.results.Len() - 1; index >= 0; index-- {
		if isErrorType(walk.results.At(index).Type()) {
			walk.errorResult = index
			break
		}
	}
	return walk
}

// switchCaseTags maps the expressions of every switch case in body whose
// tag is an error variable to the switch tag.
func (w *commitWalk) switchCaseTags(body *ast.BlockStmt) map[ast.Expr]ast.Expr {
	tags := make(map[ast.Expr]ast.Expr)
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			statement, _ := node.(*ast.SwitchStmt)
			if statement == nil || w.errorVariable(statement.Tag) == nil {
				return true
			}
			for _, clause := range statement.Body.List {
				for _, expression := range clause.(*ast.CaseClause).List {
					tags[expression] = statement.Tag
				}
			}
			return true
		},
	)
	return tags
}

func (w *commitWalk) run() {
	work := []commitWork{{block: w.candidate.start.block, offset: w.candidate.start.offset}}
	seen := make(map[commitWork]bool)
	for len(work) > 0 {
		if len(seen) > commitWalkLimit {
			w.keepCertainIssues()
			return
		}
		current := work[len(work) - 1]
		work = work[:len(work) - 1]
		current.state = w.dropEndedScopes(current.block, current.offset, current.state)
		if !current.block.Live || seen[current] {
			continue
		}
		seen[current] = true
		state := current.state
		ended := false
		for _, node := range current.block.Nodes[current.offset:] {
			state, ended = w.step(node, state)
			if ended {
				break
			}
		}
		if ended {
			continue
		}
		for index, successor := range current.block.Succs {
			next := w.refine(current.block, index, state)
			if next.phase == commitPhaseSettled {
				continue
			}
			work = append(work, commitWork{block: successor, state: next})
		}
	}
}

// keepCertainIssues keeps only the dropped Commit errors once the path
// states exceed the bound: each was found on a reachable path, while a
// missing or misplaced Commit depends on paths left unexplored.
func (w *commitWalk) keepCertainIssues() {
	certain := make([]commitIssue, 0, len(w.issues))
	for _, issue := range w.issues {
		if issue.kind == commitIssueDroppedCommit {
			certain = append(certain, issue)
		}
	}
	w.issues = certain
}

// dropEndedScopes forgets what the path proved about error variables whose
// scope does not contain the next node of block, so paths that differ only
// in variables that went out of scope share one state.
func (w *commitWalk) dropEndedScopes(block *cfg.Block, offset int, state commitState) commitState {
	if offset >= len(block.Nodes) {
		return state
	}
	position := block.Nodes[offset].Pos()
	for object, bit := range w.errorBits {
		scope := object.Parent()
		if scope == nil || scope.Pos() <= position && position < scope.End() {
			continue
		}
		state.failed &^= 1 << bit
		if object == state.commitError {
			state.commitError = nil
		}
	}
	return state
}

// step applies one control-flow node to the state and reports whether the
// path ends at it.
func (w *commitWalk) step(node ast.Node, state commitState) (commitState, bool) {
	if deferred, ok := node.(*ast.DeferStmt); ok {
		return w.deferred(deferred, state)
	}
	state = w.clearAssigned(node, state)
	if commit := w.findCall(node, "Commit"); commit != nil {
		return w.commit(node, commit, state)
	}
	if w.findCall(node, "Rollback") != nil {
		return commitState{phase: commitPhaseSettled}, true
	}
	effect := objectObligationEffect(
		w.info,
		node,
		w.candidate.object,
		nil,
		nil,
		w.ctx.ParameterEffect,
		ParameterEffectTransactionComplete | ParameterEffectTransfer,
		w.ctx.ReturnAliasesArgument,
	)
	if effect != obligationOpen {
		return commitState{phase: commitPhaseSettled}, true
	}
	if w.writes(node) {
		state.written = true
	}
	if returned, ok := node.(*ast.ReturnStmt); ok {
		w.checkReturn(returned, state)
		return state, true
	}
	return state, false
}

func (w *commitWalk) deferred(deferred *ast.DeferStmt, state commitState) (commitState, bool) {
	if w.completionCall(deferred.Call, "Rollback") || w.rollbackOnlyLiteral(deferred.Call) {
		state.rollbackDeferred = true
		return state, false
	}
	if w.completionCall(deferred.Call, "Commit") {
		w.report(commitIssueDroppedCommit, deferred.Call)
		return commitState{phase: commitPhaseSettled}, true
	}
	effect := objectObligationEffect(
		w.info,
		deferred,
		w.candidate.object,
		func(call *ast.CallExpr) bool {
			return sqlTransactionCompletionCall(w.info, call, w.candidate.object)
		},
		nil,
		w.ctx.ParameterEffect,
		ParameterEffectTransactionComplete | ParameterEffectTransfer,
		w.ctx.ReturnAliasesArgument,
	)
	if effect != obligationOpen {
		return commitState{phase: commitPhaseSettled}, true
	}
	return state, false
}

// commit applies a statement that contains a Commit of the transaction.
func (w *commitWalk) commit(
	node ast.Node,
	call *ast.CallExpr,
	state commitState,
) (commitState, bool) {
	switch node := node.(type) {
	case *ast.ReturnStmt:
		return commitState{phase: commitPhaseSettled}, true
	case *ast.ExprStmt:
		if ast.Unparen(node.X) == call {
			w.report(commitIssueDroppedCommit, call)
			state.phase = commitPhaseCommitted
			state.commitError = nil
			return state, false
		}
	case *ast.AssignStmt:
		if len(node.Lhs) == 1 && len(node.Rhs) == 1 && ast.Unparen(node.Rhs[0]) == call {
			state.phase = commitPhaseCommitted
			state.commitError = nil
			if identifier, named := ast.Unparen(node.Lhs[0]).(*ast.Ident); named {
				if identifier.Name == "_" {
					w.report(commitIssueDroppedCommit, call)
					return state, false
				}
				state.commitError = w.info.ObjectOf(identifier)
			}
			return state, false
		}
	}
	return commitState{phase: commitPhaseSettled}, true
}

// findCall returns the first Commit or Rollback, named by method, of the
// transaction in node outside nested function literals.
func (w *commitWalk) findCall(node ast.Node, method string) *ast.CallExpr {
	var found *ast.CallExpr
	ast.Inspect(
		node,
		func(current ast.Node) bool {
			if found != nil {
				return false
			}
			if _, nested := current.(*ast.FuncLit); nested {
				return false
			}
			call, _ := current.(*ast.CallExpr)
			if call != nil && w.completionCall(call, method) {
				found = call
				return false
			}
			return true
		},
	)
	return found
}

// completionCall reports whether call is the named Commit or Rollback
// method of the transaction.
func (w *commitWalk) completionCall(call *ast.CallExpr, method string) bool {
	if !sqlTransactionCompletionCall(w.info, call, w.candidate.object) {
		return false
	}
	return ast.Unparen(call.Fun).(*ast.SelectorExpr).Sel.Name == method
}

// rollbackOnlyLiteral reports whether a deferred call runs a function
// literal that uses the transaction only to roll it back.
func (w *commitWalk) rollbackOnlyLiteral(call *ast.CallExpr) bool {
	literal, _ := ast.Unparen(call.Fun).(*ast.FuncLit)
	if literal == nil || len(call.Args) != 0 {
		return false
	}
	rollbackUses := make(map[*ast.Ident]bool)
	ast.Inspect(
		literal.Body,
		func(current ast.Node) bool {
			call, _ := current.(*ast.CallExpr)
			if call != nil && w.completionCall(call, "Rollback") {
				receiver := ast.Unparen(call.Fun).(*ast.SelectorExpr).X
				ast.Inspect(
					receiver,
					func(inner ast.Node) bool {
						if identifier, ok := inner.(*ast.Ident); ok {
							rollbackUses[identifier] = true
						}
						return true
					},
				)
			}
			return true
		},
	)
	onlyRollback := len(rollbackUses) != 0
	ast.Inspect(
		literal.Body,
		func(current ast.Node) bool {
			identifier, ok := current.(*ast.Ident)
			if ok &&
				w.info.Uses[identifier] == w.candidate.object &&
				!rollbackUses[identifier] {
				onlyRollback = false
			}
			return onlyRollback
		},
	)
	return onlyRollback
}

// transactionWriteMethods lists the transaction methods that run a statement
// for its effect.
var transactionWriteMethods = map[string]bool{
	"CopyFrom": true,
	"Exec": true,
	"ExecContext": true,
	"MustExec": true,
	"MustExecContext": true,
	"NamedExec": true,
	"NamedExecContext": true,
	"SendBatch": true,
}

// transactionQueryMethods lists the transaction methods that run a statement
// for its rows.
var transactionQueryMethods = map[string]bool{
	"Get": true,
	"GetContext": true,
	"NamedQuery": true,
	"Query": true,
	"QueryContext": true,
	"QueryRow": true,
	"QueryRowContext": true,
	"QueryRowx": true,
	"QueryRowxContext": true,
	"Queryx": true,
	"QueryxContext": true,
	"Select": true,
	"SelectContext": true,
}

// writes reports whether node runs a write on the transaction outside nested
// function literals.
func (w *commitWalk) writes(node ast.Node) bool {
	found := false
	ast.Inspect(
		node,
		func(current ast.Node) bool {
			if found {
				return false
			}
			if _, nested := current.(*ast.FuncLit); nested {
				return false
			}
			call, _ := current.(*ast.CallExpr)
			if call == nil {
				return true
			}
			selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
			if selector == nil ||
				OwnedValueObject(w.info, selector.X) != w.candidate.object {
				return true
			}
			statement, constant := w.statementText(call)
			switch {
			case transactionWriteMethods[selector.Sel.Name]:
				found = !constant ||
					!statementStartsWith(
						statement,
						"SELECT",
						"SET",
						"SHOW",
						"RESET",
					)
			case transactionQueryMethods[selector.Sel.Name]:
				found = constant &&
					statementStartsWith(
						statement,
						"INSERT",
						"UPDATE",
						"DELETE",
						"MERGE",
					)
			}
			return !found
		},
	)
	return found
}

// statementText returns the leading constant text of the first string
// argument of call and whether it is known: the whole constant, the left
// operand of a + chain, or the format of an fmt.Sprintf call. A query built
// some other way has no known text.
func (w *commitWalk) statementText(call *ast.CallExpr) (string, bool) {
	for _, argument := range call.Args {
		basic, _ := types.Unalias(w.info.TypeOf(argument)).(*types.Basic)
		if basic == nil || basic.Info() & types.IsString == 0 {
			continue
		}
		return w.leadingText(argument)
	}
	return "", false
}

func (w *commitWalk) leadingText(expression ast.Expr) (string, bool) {
	expression = ast.Unparen(expression)
	if value := w.info.Types[expression].Value;
		value != nil && value.Kind() == constant.String {
		return constant.StringVal(value), true
	}
	switch expression := expression.(type) {
	case *ast.BinaryExpr:
		if expression.Op == token.ADD {
			return w.leadingText(expression.X)
		}
	case *ast.CallExpr:
		function, _ := typeutil.Callee(w.info, expression).(*types.Func)
		if function != nil &&
			function.Pkg() != nil &&
			function.Pkg().Path() == "fmt" &&
			function.Name() == "Sprintf" {
			return w.leadingText(expression.Args[0])
		}
	}
	return "", false
}

func statementStartsWith(statement string, keywords ...string) bool {
	statement = strings.TrimSpace(statement)
	for _, keyword := range keywords {
		if len(statement) >= len(keyword) &&
			strings.EqualFold(statement[:len(keyword)], keyword) {
			return true
		}
	}
	return false
}

// clearAssigned forgets what the path proved about error variables that node
// assigns.
func (w *commitWalk) clearAssigned(node ast.Node, state commitState) commitState {
	forget := func(expression ast.Expr) {
		object := directObject(w.info, expression)
		if object == nil {
			return
		}
		if bit, tracked := w.errorBits[object]; tracked {
			state.failed &^= 1 << bit
		}
		if object == state.commitError {
			state.commitError = nil
		}
	}
	switch node := node.(type) {
	case *ast.AssignStmt:
		for _, target := range node.Lhs {
			forget(target)
		}
	case *ast.ValueSpec:
		for _, name := range node.Names {
			forget(name)
		}
	}
	return state
}

// refine applies what taking successor index of block proves about error
// variables.
func (w *commitWalk) refine(block *cfg.Block, index int, state commitState) commitState {
	if len(block.Succs) != 2 || len(block.Nodes) == 0 {
		return state
	}
	condition, _ := block.Nodes[len(block.Nodes) - 1].(ast.Expr)
	if tag, found := w.caseTags[condition]; found {
		condition = &ast.BinaryExpr{X: tag, Op: token.EQL, Y: condition}
	}
	for _, fact := range w.conditionFacts(condition, index == 0) {
		if state.phase == commitPhaseOpen {
			// Before Commit only whether the path failed matters.
			state.failurePath = state.failurePath || fact.nonNil
			continue
		}
		bit, tracked := w.errorBits[fact.object]
		if !fact.nonNil {
			if tracked {
				state.failed &^= 1 << bit
			}
			continue
		}
		if !tracked {
			if len(w.errorBits) == 64 {
				return commitState{phase: commitPhaseSettled}
			}
			bit = uint(len(w.errorBits))
			w.errorBits[fact.object] = bit
		}
		state.failed |= 1 << bit
		state.failurePath = true
		if state.phase == commitPhaseCommitted && fact.object == state.commitError {
			return commitState{phase: commitPhaseSettled}
		}
	}
	return state
}

// nilnessFact says whether an error variable is nil or non-nil.
type nilnessFact struct {
	object types.Object
	nonNil bool
}

// conditionFacts returns what a condition with the given outcome proves
// about error variables: comparisons with nil, combined with !, && and ||,
// and true errors.Is and errors.As tests, which prove their error non-nil.
func (w *commitWalk) conditionFacts(condition ast.Expr, outcome bool) []nilnessFact {
	switch condition := ast.Unparen(condition).(type) {
	case *ast.UnaryExpr:
		if condition.Op == token.NOT {
			return w.conditionFacts(condition.X, !outcome)
		}
	case *ast.BinaryExpr:
		switch condition.Op {
		case token.LAND, token.LOR:
			if outcome != (condition.Op == token.LAND) {
				return nil
			}
			return append(
				w.conditionFacts(condition.X, outcome),
				w.conditionFacts(condition.Y, outcome)...,
			)
		case token.EQL, token.NEQ:
			nilObject := types.Universe.Lookup("nil")
			tested, other := condition.X, condition.Y
			if directObject(w.info, tested) == nilObject || w.sentinel(tested) {
				tested, other = other, tested
			}
			object := w.errorVariable(tested)
			if object == nil {
				return nil
			}
			equal := (condition.Op == token.EQL) == outcome
			switch {
			case directObject(w.info, other) == nilObject:
				return []nilnessFact{{object: object, nonNil: !equal}}
			case w.sentinel(other) && equal:
				return []nilnessFact{{object: object, nonNil: true}}
			}
			return nil
		}
	case *ast.CallExpr:
		function, _ := typeutil.Callee(w.info, condition).(*types.Func)
		if !outcome ||
			function == nil ||
			function.Pkg() == nil ||
			function.Pkg().Path() != "errors" ||
			function.Name() != "Is" && function.Name() != "As" {
			return nil
		}
		object := w.errorVariable(condition.Args[0])
		if object == nil {
			return nil
		}
		return []nilnessFact{{object: object, nonNil: true}}
	}
	return nil
}

// sentinel reports whether expression names a package-level error
// variable, such as errStale or sql.ErrNoRows.
func (w *commitWalk) sentinel(expression ast.Expr) bool {
	return packageErrorVariable(valueObject(w.info, expression))
}

func packageErrorVariable(object types.Object) bool {
	_, variable := object.(*types.Var)
	return variable && isPackageVariable(object) && isErrorType(object.Type())
}

func (w *commitWalk) errorVariable(expression ast.Expr) types.Object {
	variable, _ := directObject(w.info, expression).(*types.Var)
	if variable == nil || !isErrorType(variable.Type()) {
		return nil
	}
	return variable
}

func isPackageVariable(object types.Object) bool {
	return object.Pkg() != nil && object.Parent() == object.Pkg().Scope()
}

// checkReturn records an issue for a return the state shows is wrong.
func (w *commitWalk) checkReturn(returned *ast.ReturnStmt, state commitState) {
	errorExpression, errorObject, known := w.returnedError(returned)
	failure := known && w.provenNonNil(errorExpression, errorObject, state)
	switch state.phase {
	case commitPhaseOpen:
		success := w.errorResult < 0 ||
			known && !failure && w.successError(errorExpression, errorObject)
		if state.written && state.rollbackDeferred && !state.failurePath && success {
			w.report(commitIssueUncommitted, returned)
		}
	case commitPhaseCommitted:
		if state.written && failure {
			w.report(commitIssueCommittedFailure, returned)
		}
	}
}

// returnedError returns the expression, or for a bare return the named
// result, that a return statement gives as its error result.
func (w *commitWalk) returnedError(returned *ast.ReturnStmt) (ast.Expr, types.Object, bool) {
	if w.errorResult < 0 {
		return nil, nil, false
	}
	switch len(returned.Results) {
	case 0:
		return nil, w.results.At(w.errorResult), true
	case w.results.Len():
		return returned.Results[w.errorResult], nil, true
	}
	return nil, nil, false
}

// successError reports whether a returned error that is not proven
// non-nil reports success: the nil literal, or a local error variable, such
// as the err of the last statement, that may hold nil. Any other
// expression, such as a call to a helper that builds the failure, is not
// treated as success.
func (w *commitWalk) successError(expression ast.Expr, object types.Object) bool {
	if expression != nil {
		object = directObject(w.info, expression)
	}
	return object == types.Universe.Lookup("nil") || object != nil && !isPackageVariable(object)
}

// provenNonNil reports whether a returned error is non-nil on this path.
func (w *commitWalk) provenNonNil(
	expression ast.Expr,
	object types.Object,
	state commitState,
) bool {
	if expression != nil {
		object = valueObject(w.info, expression)
	}
	if object != nil {
		if bit, tracked := w.errorBits[object]; tracked && state.failed & (1 << bit) != 0 {
			return true
		}
		return packageErrorVariable(object)
	}
	switch expression := ast.Unparen(expression).(type) {
	case *ast.CompositeLit:
		return true
	case *ast.UnaryExpr:
		_, literal := ast.Unparen(expression.X).(*ast.CompositeLit)
		return expression.Op == token.AND && literal
	case *ast.CallExpr:
		function, _ := typeutil.Callee(w.info, expression).(*types.Func)
		if function == nil || function.Pkg() == nil {
			return false
		}
		switch function.Pkg().Path() + "." + function.Name() {
		case "errors.New":
			return true
		case "fmt.Errorf":
			// An error wrapped from a variable that was not proven
			// non-nil after Commit, such as a processing failure
			// recorded in the transaction before it, may describe work
			// the Commit made durable on purpose.
			for _, argument := range expression.Args {
				object := w.errorVariable(argument)
				bit, tracked := w.errorBits[object]
				if object != nil &&
					!isPackageVariable(object) &&
					(!tracked || state.failed & (1 << bit) == 0) {
					return false
				}
			}
			return true
		}
	}
	return false
}

func (w *commitWalk) report(kind commitIssueKind, node ast.Node) {
	issue := commitIssue{kind: kind, node: node}
	if w.reported[issue] {
		return
	}
	w.reported[issue] = true
	w.issues = append(w.issues, issue)
}

func (w *commitWalk) finding(issue commitIssue) (Finding, error) {
	name := w.candidate.identifier.Name
	switch issue.kind {
	case commitIssueUncommitted:
		range_, err := w.returnRange(issue.node.(*ast.ReturnStmt))
		return Finding{
			MessageKey: "transaction-not-committed",
			Message: fmt.Sprintf(
				"transaction %q runs a write but is not committed before this return reports success",
				name,
			),
			Range: range_,
			Help: "commit the transaction before returning success, or roll it back explicitly when discarding the writes is intended",
		}, err
	case commitIssueCommittedFailure:
		range_, err := w.ctx.Range(issue.node)
		return Finding{
			MessageKey: "transaction-committed-before-error",
			Message: fmt.Sprintf(
				"transaction %q is committed before this return reports an error",
				name,
			),
			Range: range_,
			Help: "run the fallible work before Commit, or do not report an error for work that is already committed",
		}, err
	}
	range_, err := w.ctx.Range(issue.node)
	return Finding{
		MessageKey: "transaction-commit-error-dropped",
		Message: fmt.Sprintf("transaction %q drops the error of Commit", name),
		Range: range_,
		Help: "check the error Commit returns; a failed Commit discards every write",
	}, err
}

// returnRange returns the range of a return statement, or of the closing
// brace for the implicit return at the end of the body.
func (w *commitWalk) returnRange(returned *ast.ReturnStmt) (source.Range, error) {
	if returned.Return == w.ctx.Body().Rbrace {
		return w.ctx.TokenRange(returned.Return)
	}
	return w.ctx.Range(returned)
}

// valueObject returns the variable an identifier or a package-qualified
// identifier, such as io.EOF, names.
func valueObject(info *types.Info, expression ast.Expr) types.Object {
	if selector, qualified := ast.Unparen(expression).(*ast.SelectorExpr); qualified {
		if _, selection := info.Selections[selector]; !selection {
			return info.ObjectOf(selector.Sel)
		}
		return nil
	}
	return directObject(info, expression)
}
