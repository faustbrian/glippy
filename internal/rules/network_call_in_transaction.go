package rules

import (
	"fmt"
	"go/ast"
	"go/types"
	"sort"

	"golang.org/x/tools/go/cfg"
)

const (
	networkCallInTransactionID = "network-call-in-transaction"
	grpcPackagePath = "google.golang.org/grpc"
)

type networkCallInTransactionRule struct{}

type openTransaction struct {
	identifier *ast.Ident
	object types.Object
	entry *cfg.Block
	parameter bool
}

type networkTransactionIssue struct {
	call *ast.CallExpr
	name string
	transaction openTransaction
}

type networkTransactionState struct {
	open *bool
}

// NewNetworkCallInTransactionRule constructs the rule for network and RPC
// calls made while a database transaction is open.
func NewNetworkCallInTransactionRule() Rule {
	return networkCallInTransactionRule{}
}

func (networkCallInTransactionRule) Metadata() Metadata {
	return Metadata{
		ID: networkCallInTransactionID,
		Summary: "detects network and RPC calls made while a database transaction is open",
		Documentation: "A transaction holds its pooled connection and every row lock it has taken until Commit or Rollback. An HTTP, gRPC or raw network call made while it is open holds them for the remote side's whole latency, so under load the pool runs dry and other work waits on the locked rows. If the call succeeds and the transaction then rolls back, the remote side has acted on state that never existed. The rule follows pgx v5 transactions first, then database/sql and sqlx transactions: one begun in the function and checked with a returning err != nil guard, or one the function receives as a parameter, which its caller holds open. It reports a call to net/http, gRPC or net dialing on any path where that transaction may still be open.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetPerformance},
		MinimumGoVersion: "1.25",
		Requirement: RequireControlFlow,
		RequiresEffectFacts: true,
		Categories: []Category{CategoryPerformance, CategoryCorrectness},
		KnownLimitations: []string{
			"Transactions are pgx.Tx, *sql.Tx and *sqlx.Tx values; a *pgxpool.Tx is not tracked, since pgxpool.Pool.Begin returns pgx.Tx. One is tracked when it comes from a call that sql-transaction-not-completed also recognizes, followed directly by a returning err != nil guard: a function or method whose name starts with begin, in any letter case, and that returns (pgx.Tx, error); database/sql DB.Begin, DB.BeginTx and Conn.BeginTx; or sqlx Beginx and BeginTxx on DB and Conn. Wrappers returning (*sql.Tx, error) or (*sqlx.Tx, error) are not followed. sqlx MustBegin and MustBeginTx transactions are not tracked. On an *sqlx.Tx, the embedded tx.Tx and the copy tx.Unsafe() are the same transaction: Commit or Rollback through either, such as tx.Tx.Commit(), and a helper that receives tx.Tx and guarantees completion, complete it. A named transaction parameter of the function or function literal is tracked too, which covers pgx.BeginFunc callbacks.",
			"Network calls are net/http Get, Head, Post and PostForm; http.Client Do, Get, Head, Post and PostForm, matched on the method's declared receiver so an embedded *http.Client counts; any method named Do or RoundTrip with the signature func(*http.Request) (*http.Response, error), which covers doer interfaces, http.RoundTripper and concrete transports; gRPC ClientConn Invoke and NewStream; generated gRPC client methods recognized by a trailing ...grpc.CallOption parameter; and net.Dial, net.DialTimeout and net.Dialer Dial and DialContext. Calls inside project helpers are not followed, so a helper that makes an HTTP request is not reported at its call site.",
			"SDK, Redis and message broker clients are not sinks: their calls have no common shape to recognize them by, and broker publishing belongs in the transactional outbox, which messaging/outbox-only covers.",
			"A deferred Rollback or Commit does not close the transaction, because it runs only when the function returns. A Commit or Rollback, or a helper whose effect summary guarantees completion, closes it on that path; reassigning the transaction variable or taking its address stops tracking it.",
			"Calls inside deferred calls, goroutines and nested function literals are not reported at the outer transaction; a function literal with its own transaction parameter is checked on its own.",
			"There is no configuration to exempt adapters such as an outbox relay; suppress a reviewed call with a reason.",
			"Test files are checked, because a test that holds a transaction across a network call holds the same locks and connection. Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Call the remote service after the transaction ends",
				Incorrect: "tx, err := pool.Begin(ctx)\nif err != nil { return err }\ndefer tx.Rollback(ctx)\nif _, err := tx.Exec(ctx, insertOrder, id); err != nil { return err }\nresp, err := client.Do(request)\nif err != nil { return err }\ndefer resp.Body.Close()\nreturn tx.Commit(ctx)",
				Correct: "tx, err := pool.Begin(ctx)\nif err != nil { return err }\ndefer tx.Rollback(ctx)\nif _, err := tx.Exec(ctx, insertOrder, id); err != nil { return err }\nif err := tx.Commit(ctx); err != nil { return err }\nresp, err := client.Do(request)\nif err != nil { return err }\nreturn resp.Body.Close()",
			},
		},
	}
}

func (networkCallInTransactionRule) RunControlFlow(ctx *ControlFlowContext) ([]Finding, error) {
	if ctx == nil ||
		ctx.Body() == nil ||
		ctx.Graph() == nil ||
		ctx.Info() == nil ||
		ctx.Package() == nil {
		return nil, fmt.Errorf(
			"%s requires a complete control-flow context",
			networkCallInTransactionID,
		)
	}
	transactions := openTransactions(ctx)
	if len(transactions) == 0 || len(transactions) > maxTrackedFunctionTransactions {
		return nil, nil
	}
	issues := make(map[*ast.CallExpr]networkTransactionIssue)
	for _, transaction := range transactions {
		if !collectNetworkTransactionIssues(ctx, transaction, issues) {
			return nil, nil
		}
	}
	ordered := make([]networkTransactionIssue, 0, len(issues))
	for _, issue := range issues {
		ordered = append(ordered, issue)
	}
	sort.Slice(
		ordered,
		func(left, right int) bool {
			return ordered[left].call.Pos() < ordered[right].call.Pos()
		},
	)
	findings := make([]Finding, 0, len(ordered))
	for _, issue := range ordered {
		range_, err := ctx.Range(issue.call)
		if err != nil {
			return nil, err
		}
		related, err := ctx.Range(issue.transaction.identifier)
		if err != nil {
			return nil, err
		}
		origin := "transaction begun here"
		if issue.transaction.parameter {
			origin = "transaction received here"
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "network-call-in-transaction",
				Message: fmt.Sprintf(
					"%s is called while transaction %q may be open",
					issue.name,
					issue.transaction.identifier.Name,
				),
				Range: range_,
				Related: []Related{{Range: related, Message: origin}},
				Help: "make the call before the transaction begins or after it commits, or record the request in the transaction and send it afterwards",
			},
		)
	}
	return findings, nil
}

// collectNetworkTransactionIssues records every network call reached while
// the transaction may be open. It returns false when the bounded data flow
// did not finish.
func collectNetworkTransactionIssues(
	ctx *ControlFlowContext,
	transaction openTransaction,
	issues map[*ast.CallExpr]networkTransactionIssue,
) bool {
	record := false
	transfer := func(state networkTransactionState, node ast.Node) bool {
		if !*state.open {
			return true
		}
		if transactionAddressTaken(ctx.Info(), node, transaction.object) ||
			assignmentReplacesObject(
				ctx.Info(),
				node,
				transaction.object,
				ctx.ReturnAliasesArgument,
			) {
			*state.open = false
			return true
		}
		_, deferred := node.(*ast.DeferStmt)
		_, asynchronous := node.(*ast.GoStmt)
		calls := callsInLockNode(node)
		sort.Slice(
			calls,
			func(left, right int) bool {
				return calls[left].End() < calls[right].End()
			},
		)
		for _, call := range calls {
			if !*state.open {
				break
			}
			if name := networkCallName(ctx.Info(), call); name != "" {
				if record {
					if _, found := issues[call]; !found {
						issues[call] = networkTransactionIssue{
							call: call,
							name: name,
							transaction: transaction,
						}
					}
				}
				continue
			}
			if !deferred &&
				!asynchronous &&
				completesTransaction(ctx, call, transaction.object) {
				*state.open = false
			}
		}
		return true
	}
	changeBound := len(ctx.Graph().Blocks) * 4
	if changeBound <= 0 || changeBound > maxStateTransitionChanges {
		changeBound = maxStateTransitionChanges
	}
	open := true
	snapshot, complete := runStateTransitions(
		ctx.Graph(),
		stateTransitionModel[networkTransactionState]{
			Initial: networkTransactionState{open: &open},
			Entry: transaction.entry,
			Clone: func(state networkTransactionState) networkTransactionState {
				value := *state.open
				return networkTransactionState{open: &value}
			},
			Merge: func(
				existing *networkTransactionState,
				incoming networkTransactionState,
			) bool {
				if *existing.open || !*incoming.open {
					return false
				}
				*existing.open = true
				return true
			},
			Transfer: transfer,
			MaxChanges: changeBound,
		},
	)
	if !complete {
		return false
	}
	record = true
	for _, block := range ctx.Graph().Blocks {
		if block == nil ||
			!block.Live ||
			block.Index < 0 ||
			int(block.Index) >= len(snapshot.entries) ||
			!snapshot.present[block.Index] {
			continue
		}
		state := snapshot.entries[block.Index]
		value := *state.open
		state = networkTransactionState{open: &value}
		for _, node := range block.Nodes {
			transfer(state, node)
		}
	}
	return true
}

// completesTransaction reports whether a call commits or rolls back the
// transaction, directly or through a helper whose effect summary guarantees
// completion.
// embeddedFieldRoot strips embedded field selections, so tx.Tx.Commit() on
// an *sqlx.Tx, which embeds *sql.Tx, completes tx.
func embeddedFieldRoot(info *types.Info, expression ast.Expr) ast.Expr {
	for {
		selector, isSelector := ast.Unparen(expression).(*ast.SelectorExpr)
		if !isSelector {
			return expression
		}
		selection := info.Selections[selector]
		if selection == nil ||
			selection.Kind() != types.FieldVal ||
			!selection.Obj().(*types.Var).Embedded() {
			return expression
		}
		expression = selector.X
	}
}

func completesTransaction(ctx *ControlFlowContext, call *ast.CallExpr, object types.Object) bool {
	if selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr);
		selector != nil &&
			(OwnedValueObject(ctx.Info(), selector.X) == object ||
				directObject(
					ctx.Info(),
					embeddedFieldRoot(ctx.Info(), selector.X),
				) ==
					object) &&
			(selector.Sel.Name == "Commit" || selector.Sel.Name == "Rollback") {
		return true
	}
	return helperGuaranteesTransactionCompletion(ctx, call, object)
}

// openTransactions returns the transactions the function holds open: named
// transaction parameters from the function's entry, and transactions begun
// in its body from the block after their acquisition-error guard.
func openTransactions(ctx *ControlFlowContext) []openTransaction {
	info := ctx.Info()
	graph := ctx.Graph()
	result := make([]openTransaction, 0)
	var parameters *ast.FieldList
	switch function := ctx.Function().(type) {
	case *ast.FuncDecl:
		parameters = function.Type.Params
	case *ast.FuncLit:
		parameters = function.Type.Params
	}
	if parameters != nil && len(graph.Blocks) > 0 {
		for _, field := range parameters.List {
			if !transactionType(info.TypeOf(field.Type)) {
				continue
			}
			for _, name := range field.Names {
				object := info.Defs[name]
				if name.Name == "_" || object == nil {
					continue
				}
				result = append(
					result,
					openTransaction{
						identifier: name,
						object: object,
						entry: graph.Blocks[0],
						parameter: true,
					},
				)
			}
		}
	}
	doneBlocks := make(map[*ast.IfStmt]*cfg.Block)
	for _, block := range graph.Blocks {
		statement, ok := block.Stmt.(*ast.IfStmt)
		if block.Live && ok && block.Kind == cfg.KindIfDone {
			doneBlocks[statement] = block
		}
	}
	ast.Inspect(
		ctx.Body(),
		func(node ast.Node) bool {
			if _, nested := node.(*ast.FuncLit); nested {
				return false
			}
			block, ok := node.(*ast.BlockStmt)
			if !ok {
				return true
			}
			for index := 0; index + 1 < len(block.List); index++ {
				acquisition, found := localCallAcquisitionAtStatement(
					block.List[index],
				)
				if !found ||
					len(acquisition.identifiers) != 2 ||
					!databaseBeginCall(
						info,
						acquisition.call,
						info.TypeOf(acquisition.identifiers[0]),
					) {
					continue
				}
				transaction := acquisition.identifiers[0]
				failure := acquisition.identifiers[1]
				if transaction == nil ||
					transaction.Name == "_" ||
					failure == nil ||
					failure.Name == "_" {
					continue
				}
				object := info.ObjectOf(transaction)
				guard, _ := block.List[index + 1].(*ast.IfStmt)
				entry := doneBlocks[guard]
				if object == nil ||
					!transactionType(object.Type()) ||
					entry == nil ||
					!returningNonNilErrorGuard(
						info,
						guard,
						info.ObjectOf(failure),
					) {
					continue
				}
				result = append(
					result,
					openTransaction{
						identifier: transaction,
						object: object,
						entry: entry,
					},
				)
			}
			return true
		},
	)
	return result
}

// transactionType reports whether a type is a pgx, database/sql or sqlx
// transaction.
func transactionType(type_ types.Type) bool {
	if type_ == nil {
		return false
	}
	type_ = types.Unalias(type_)
	pointer, isPointer := type_.(*types.Pointer)
	if isPointer {
		type_ = types.Unalias(pointer.Elem())
	}
	named, _ := type_.(*types.Named)
	if named == nil || named.Obj().Pkg() == nil || named.Obj().Name() != "Tx" {
		return false
	}
	switch named.Obj().Pkg().Path() {
	case pgxPackagePath:
		return !isPointer
	case databaseSQLPackagePath, sqlxPackagePath:
		return isPointer
	}
	return false
}

// networkCallName names a call that crosses the network, or returns an
// empty string.
func networkCallName(info *types.Info, call *ast.CallExpr) string {
	var function *types.Func
	var receiver types.Type
	switch callee := ast.Unparen(call.Fun).(type) {
	case *ast.SelectorExpr:
		if selection := info.Selections[callee]; selection != nil {
			if selection.Kind() != types.MethodVal {
				return ""
			}
			function, _ = selection.Obj().(*types.Func)
			receiver = selection.Recv()
		} else {
			function, _ = info.Uses[callee.Sel].(*types.Func)
		}
	case *ast.Ident:
		function, _ = info.Uses[callee].(*types.Func)
	}
	if function == nil {
		return ""
	}
	signature, _ := function.Type().(*types.Signature)
	if signature == nil {
		return ""
	}
	name := function.Name()
	path := ""
	if function.Pkg() != nil {
		path = function.Pkg().Path()
	}
	var declared types.Type
	if signature.Recv() != nil {
		declared = signature.Recv().Type()
	}
	switch {
	case path == "net/http" && declared == nil:
		switch name {
		case "Get", "Head", "Post", "PostForm":
			return "http." + name
		}
	case path == "net/http" && namedReceiver(declared, "net/http", "Client"):
		switch name {
		case "Do", "Get", "Head", "Post", "PostForm":
			return "http.Client." + name
		}
	case path == "net" && declared == nil:
		switch name {
		case "Dial", "DialTimeout":
			return "net." + name
		}
	case path == "net" && namedReceiver(declared, "net", "Dialer"):
		switch name {
		case "Dial", "DialContext":
			return "net.Dialer." + name
		}
	case path == grpcPackagePath &&
		declared != nil &&
		(name == "Invoke" || name == "NewStream"):
		return networkReceiverName(declared, name)
	}
	if receiver == nil {
		return ""
	}
	if (name == "Do" || name == "RoundTrip") && httpExchangeSignature(signature) {
		return networkReceiverName(receiver, name)
	}
	if signature.Variadic() {
		last := signature.Params().At(signature.Params().Len() - 1).Type()
		if slice, ok := last.(*types.Slice);
			ok && namedReceiver(slice.Elem(), grpcPackagePath, "CallOption") {
			return networkReceiverName(receiver, name)
		}
	}
	return ""
}

// httpExchangeSignature reports whether a method has the signature
// func(*http.Request) (*http.Response, error) of http.Client.Do and
// http.RoundTripper.RoundTrip.
func httpExchangeSignature(signature *types.Signature) bool {
	if signature.Params().Len() != 1 || signature.Results().Len() != 2 {
		return false
	}
	request, isPointer := types.Unalias(signature.Params().At(0).Type()).(*types.Pointer)
	response, isResponse := types.Unalias(signature.Results().At(0).Type()).(*types.Pointer)
	return isPointer &&
		isResponse &&
		namedReceiver(request.Elem(), "net/http", "Request") &&
		namedReceiver(response.Elem(), "net/http", "Response") &&
		types.Identical(
			signature.Results().At(1).Type(),
			types.Universe.Lookup("error").Type(),
		)
}

func networkReceiverName(receiver types.Type, method string) string {
	type_ := types.Unalias(receiver)
	if pointer, ok := type_.(*types.Pointer); ok {
		type_ = types.Unalias(pointer.Elem())
	}
	if named, ok := type_.(*types.Named); ok && named.Obj().Pkg() != nil {
		return named.Obj().Pkg().Name() + "." + named.Obj().Name() + "." + method
	}
	return method
}
