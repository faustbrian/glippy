package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/cfg"
)

type resourceNotClosedRule struct{}

type localCloserCandidate struct {
	identifier *ast.Ident
	object types.Object
	acquisition ast.Node
	acquisitionGuard *ast.IfStmt
	guard *ast.IfStmt
	// successGuards are the returning guards before an err != nil guard
	// whose bodies may run while the acquisition's error is nil.
	successGuards []*ast.IfStmt
}

// NewResourceNotClosedRule constructs the local closer-ownership rule for
// product registry composition.
func NewResourceNotClosedRule() Rule {
	return resourceNotClosedRule{}
}

func (resourceNotClosedRule) Metadata() Metadata {
	return Metadata{
		ID: "resource-not-closed",
		Summary: "detects locally owned closers that are neither closed nor transferred",
		Documentation: "A call result with a conventional Close method usually owns a file, connection, compressor, or similar resource. A locally owned result that reaches a normal return without being closed or transferred can retain descriptors, connections, buffers, or other external state until process termination or garbage collection. Exact nil-result branches carry no ownership obligation. Versioned parameter-effect, receiver-effect, returned-alias, and cleanup-managed-result summaries distinguish retained obligations from guaranteed closure, ownership transfer, or test-lifetime cleanup.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireControlFlow,
		RequiresEffectFacts: true,
		Categories: []Category{CategoryCorrectness, CategorySafety, CategorySuspicious},
		KnownLimitations: []string{
			"Taking the value's address, as in cleanup(&value) or p := &value, hands it off, without checking what the holder of the pointer does, except as a formatting argument.",
			"Only direct resource == nil and resource != nil conditions discharge the nil branch; compound nilness, aliases, and indirect comparisons remain conservative.",
			"Acquisitions recognize one call returning into an assignment or a one-spec initialized local var declaration; declarations containing multiple specifications and parallel multi-expression declarations remain conservative.",
			"Exact tar, gzip, multipart, and streaming encoder writer constructors, and same-package helpers that always return a fresh one over the same sink, belong to writer-not-finalized, and pgx.BatchResults belongs to pgx-batch-not-closed; both are excluded from this generic closer rule.",
			"An exact selected-module Close() error method whose complete body only returns a field reached directly from its receiver is treated as a no-op closer. Returning nil or another expression, mutation, calls, additional statements, unavailable source, and package-variant disagreement retain the resource obligation.",
			"A direct function-literal constructor argument, or the final stable direct same-block assignment to a local argument, that captures the assigned resource conservatively transfers ownership because callback retention and execution are unknown; intervening mutation, call exposure, address escape, and conditional or nested assignments do not prove transfer.",
			"A statically resolved helper in a selected local-source module that provably borrows the resource leaves the obligation open; guaranteed closure or transfer must cover every normally returning helper path.",
			"An exact returned-alias contract preserves the obligation when the result is assigned back to the same resource variable; new alias bindings remain outside the tracked ownership identity.",
			"Cleanup-managed results require one stable direct local result, or bounded exact static delegation from one, plus an exact Cleanup call on *testing.T, testing.TB, *testing.B, or *testing.F with a function-literal callback and direct Close, or parameter-effect or receiver-effect proven Close or hand-off, on every normally returning callback path on which the value may be non-nil: an edge on which a direct value == nil or value != nil comparison proves the value nil needs no close, as in t.Cleanup(func() { if file != nil { file.Close() } }) or if file == nil { return }. Registration must cover every return on which the result may be non-nil: a return of literal nil, a direct result == nil or result != nil guard, or an err == nil or err != nil guard on the error defined beside the result by one static call whose return-state facts prove the result nil whenever that error is non-nil, discharges a path. Return-state facts come from the nil-error relations of the standard library models and from error returns that are literal nil, errors.New, fmt.Errorf, a delegated static call that itself has facts, or a local interface-typed error variable that an err != nil or err == nil guard proves non-nil on every path to the return while it is never reassigned there, referenced by a closure or address-taken; any closure reference to a named result, or taking its address, drops them, and drops the helper's own result the same way. A configured nil_error contract wins over the callee's own summary for the pair it names, wherever the callee is analyzed. Recursive or dynamic delegation, copied testing values, named interfaces embedding testing.TB, registration under any other condition, a reassigned, closure-referenced or address-taken error, asynchronous or nested closure, reassignment, aliases, and non-testing cleanup APIs remain conservative.",
			"A method result that is nil or the address of one local copy of its receiver, made by peer := receiver or peer := *receiver and changed only by assigning a never-reassigned parameter or a literal to a direct basic-typed field other than uintptr or unsafe.Pointer, shares the receiver's resources. Such a copy is skipped only when its declaring scope proves the receiver unowned: a package variable, or a variable, possibly captured by a closure, that its declaring function binds with := to a cleanup-managed result or to a skipped copy and otherwise rebinds only to a cleanup-managed result or to a copy of itself. Only := bindings are recognized. Every other copy is an obligation, as for any closer result, including a copy of a parameter, a receiver, an alias, a type-assertion, range or parallel-assignment local, a reassigned or address-taken variable, a field read, or any receiver that is not a plain variable, even a cleanup-managed call result written inline, so an unclosed original is reported at its copy. A copy call hands the original's obligation to the copy only when something takes the copy over: a binding other than the blank identifier, a Close call on it, or a callee parameter or method receiver that closes or keeps it or has no summary. A copy used inline, discarded, or lent to a formatting call or a borrowing callee or method, as in c.WithName(\"x\").Ping() or _, _ = c.WithTimeout(5), leaves the original's obligation open. A helper's parameter or receiver summary reads a copy of that value the same way, so a helper that only uses the copy that way borrows the value. When the copy method returns a nil copy with every non-nil error and the error is compared to nil right after the call, the original keeps its obligation on the failing branch. An original and its copies, including copies of copies, form one alias group: closing any member, directly, inside a function literal that is deferred, launched, called in place or passed to an exact Cleanup call on *testing.T, testing.TB, *testing.B or *testing.F, even under a condition inside the literal, as in defer func() { if err != nil { c.Close() } }(), inside such a literal bound with := or var to a local that is never rebound or address-taken and is then called, deferred, launched or passed to such a Cleanup, as in closer := func() { c.Close() }; defer closer(), or through a call whose summary guarantees closing it, discharges every member, a Close deferred on every path before a copy is taken included, and an unclosed group reports once, at its first reported member. Handing a member off, making another copy, closing a copy that its checked call may leave nil, storing a closing literal without calling it, calling it or registering it only on some paths, passing it to any other callee, calling it through another local or through a local that is rebound or address-taken, registering it with Cleanup on any other type, such as an interface embedding testing.TB, and registering it with Cleanup from a goroutine, directly or through a literal the goroutine runs, which may come too late to run, do not discharge the others, and a variable that is bound more than once to anything but a copy of itself, counting a parameter, receiver or named result as bound on entry, rebound by a range clause, or address-taken joins no group. A copy made from anything but the receiver, any other use of the copy, a receiver used other than as the copy source or in a nil comparison, and any other field change keep the result an obligation. An integer field holding a handle remains a known limit.",
			"Cleanup-managed results and receiver-copy groups read a condition inside a function literal differently (DEVELOP-7561). A Cleanup callback must close or hand off the value on every path on which the value may be non-nil, so a nil guard, as in if file != nil { file.Close() }, manages the result, while a close under any other condition, as in if keep { file.Close() }, leaves it unmanaged, so its caller must close it. This catches a callback that forgets the close on a non-nil branch; the cost is a report for a deliberate condition such as an already-closed flag. A receiver-copy group counts a Close inside a literal that runs on any path through the literal, as in defer func() { if err != nil { c.Close() } }(), because that literal sits beside the value and a close on failure while success hands the value on is common; the cost is that a literal forgetting the close on one branch discharges the group. The literal itself must still run, or be registered, on every normally returning path.",
			"A helper that closes a field of its value, as in value.file.Close(), and returns without ending the value hands the value off, unless it assigns that field a non-nil value anywhere in the function. A field replaced through an alias of the value, through the field's address, through a dereferenced value as in (*l).file = f or *l = Log{...}, or by a method such as l.open(path) is not seen, so such a helper still hands the value off and its caller's missing Close is not reported.",
			"A method promoted from an embedded field proves its receiver effect for the outer value only when it is a concrete method with a known summary and every Close, Release, Commit and Rollback method of the outer value comes through the same embedded field. A method of an embedded interface, or of the standard library other than (*http.Server).Shutdown and Close, has no summary and proves nothing, so a value ended only by calling such a promoted standard library method is still reported, while its method-expression form passes the value to a callee without a summary, which hands it off. Shutdown and Close of an *http.Server close it under an exact model of their documented contract, called directly, promoted or through a forwarding method or function. A promoted local callee whose summary stays unknown, as in a cycle, is skipped the same way, so a method that only calls it still borrows its receiver and passing it as a method value is no hand-off. A method that passes its own receiver to a helper analyzed from source whose parameter summary is unknown, as in func (l *Local) Park() { Keep(l) }, hands it off, as calling the helper directly does. A helper that calls the method back, as in a recursion, leaves the method unknown, so its callers are still reported, and so does a callee without source, such as json.NewEncoder.",
			"A call on the right of && or || in an if or for condition, a plain expression, an assignment's right-hand side, a return or a call argument, as in _ = flag && closeIt(), runs only on some paths, unless the left operand is the value's own nil guard, value == nil || or value != nil &&, so a Close there, a call whose parameter or receiver summary closes the value, a bound literal that closes it, and a test cleanup that closes it only that way neither end the value, discharge a receiver-copy group nor manage a cleanup result, and a helper that closes its value only that way closes it on some paths only. Inside a function literal that runs with a receiver-copy group, a close on either side discharges the group, as a close under a condition there does. A hand-off there, or a call whose callee may hand the value off, still takes the value over, and a call on the left still runs on every path. Whether the operand ran is not correlated with a later check of the expression's result, so closing the value again only when the result shows the first close did not run still reports.",
			"Dynamic calls, interface dispatch, recursion, local aliases, and helpers outside selected modules retain the conservative ownership-transfer behavior when no summary is available.",
			"Passing the value to a fmt function, or as an any-typed argument of a log or log/slog function or method such as log.Printf, slog.Info or slog.Any, only lends it for formatting and leaves the obligation open; a writer or handler passed to log.New, slog.New or a handler constructor is kept and transfers ownership.",
			"Pipes returned by os/exec.Cmd are owned by Cmd.Start and Cmd.Wait under the standard-library contract and are not treated as caller-owned closers.",
			"A cleanup callback does not manage the value through a method or function that, on some path and after only comparing the value or lending it to calls that borrow it, replaces it, ranges into it, passes its address to a call that may write through it, or hands it to such a method or function. A replacement on a path where a comparison proves the value nil, as in if c == nil { c = def }, still counts as a hand-off, and so does passing the address to a callee that only reads the value through the pointer, as in release(&value) or a callee that copies or stores *p. A callee that only compares *p or lends it to calls that borrow it, as in peek(&value), ends nothing, so a later replacement still keeps the cleanup from managing the value; any other read through the pointer, including one in a function literal, counts as ending it.",
			"Cleanup and ownership transfer must cover every normally returning path after a conventional acquisition guard when one is present. When the acquisition's error is compared with nil right after the call, and return-state facts prove the resource nil whenever that error is non-nil, as the standard library models do for os.Open, os.Create and os.OpenFile, the obligation holds only on the nil-error branch, as in if err == nil { defer file.Close() }. A comparison of another error, one after any other statement, or one without that proof keeps the obligation on both branches, as for net.Dial, sql.Open and DB.QueryContext, whose documentation does not say what they return beside an error. Returning guards on the acquisition's error that come before an err != nil guard are skipped, except one whose condition is err == nil or !(err != nil), alone or in a chain of && and || whose other operands do not use the error, whose body must close or transfer the resource, as in if err == nil && cached { return nil } or if err == nil || cached { return nil }. Such a body is not checked when the condition uses the resource other than as a resource != nil operand of that chain, as in err == nil && resource == nil or err == nil && !(resource != nil). A condition such as errors.Is(err, fs.ErrNotExist) does not show a nil error, so its body is not checked.",
			"Only call results whose static type has Close() error are considered resources; zero-result Close methods are too broad for the initial ownership contract.",
		},
		Examples: []Example{
			{
				Title: "Close an opened resource after the error check",
				Incorrect: "file, err := os.Open(path)\nif err != nil { return err }\nuse(file)",
				Correct: "file, err := os.Open(path)\nif err != nil { return err }\ndefer file.Close()",
			},
			{
				Title: "Register cleanup before returning a test resource",
				Incorrect: "func open(t *testing.T) *os.File {\n\tfile, _ := os.Open(path)\n\treturn file\n}",
				Correct: "func open(t *testing.T) *os.File {\n\tfile, _ := os.Open(path)\n\tt.Cleanup(func() { _ = file.Close() })\n\treturn file\n}",
			},
		},
	}
}

func (resourceNotClosedRule) RunControlFlow(ctx *ControlFlowContext) ([]Finding, error) {
	if ctx == nil || ctx.Body() == nil || ctx.Graph() == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"resource-not-closed requires a complete control-flow context",
		)
	}
	findings := make([]Finding, 0)
	copies := newReceiverCopies(ctx)
	groups := newReceiverCopyGroups(ctx, copies.failures)
	for _, candidate := range resourceNotClosedCandidates(ctx) {
		leaks := func(start obligationStart) bool {
			return !groups.dischargedBefore(candidate.object, start) &&
				obligationReachesOpenReturnWithEdgeDischarge(
					start,
					func(node ast.Node) obligationEffect {
						failure := copies.failures[node]
						if failure != nil &&
							failure.receiver == candidate.object {
							return obligationOpen
						}
						return groups.extend(
							candidate.object,
							node,
							objectObligationEffect(
								ctx.Info(),
								node,
								candidate.object,
								func(call *ast.CallExpr) bool {
									return closeCallUsesObject(
										ctx.Info(),
										call,
										candidate.object,
									)
								},
								copies.receiverEffect,
								ctx.ParameterEffect,
								ParameterEffectClose |
									ParameterEffectTransfer,
								ctx.ReturnAliasesArgument,
							),
						)
					},
					func(from, to *cfg.Block) bool {
						return edgeProvesResourceNil(
							ctx.Info(),
							from,
							to,
							candidate.object,
						) ||
							acquisitionFails(
								ctx,
								candidate,
								from,
								to,
							) ||
							copies.succeeds(from, to, candidate.object)
					},
				)
		}
		starts, found := localCloserObligationStarts(ctx.Graph(), ctx.Info(), candidate)
		if !found ||
			groups.reportedBefore(candidate.object) ||
			!slices.ContainsFunc(starts, leaks) {
			continue
		}
		range_, err := ctx.Range(candidate.identifier)
		if err != nil {
			return nil, err
		}
		groups.report(candidate.object)
		findings = append(
			findings,
			Finding{
				MessageKey: "resource-not-closed",
				Message: fmt.Sprintf(
					"resource %q is not closed or transferred on every normally returning path",
					candidate.identifier.Name,
				),
				Range: range_,
				Help: "close the resource after checking the constructor error or transfer ownership explicitly",
			},
		)
	}
	return findings, nil
}

// acquisitionFails reports whether an edge leaves the nil comparison of
// the acquisition's error that directly follows the acquiring call on the
// branch where that error is non-nil, while return-state facts prove the
// resource nil whenever the error is non-nil.
// The obligation then exists only on the nil-error edge, as after an
// err != nil early return.
func acquisitionFails(
	ctx *ControlFlowContext,
	candidate localCloserCandidate,
	from *cfg.Block,
	to *cfg.Block,
) bool {
	if len(from.Nodes) < 2 || from.Nodes[len(from.Nodes) - 2] != candidate.acquisition {
		return false
	}
	info := ctx.Info()
	errorObject := acquisitionErrorObject(info, candidate.acquisition)
	if nilness, _ := ExactObjectNilStateOnEdge(info, from, to, errorObject);
		nilness != NilStateNonNil {
		return false
	}
	acquisition, _ := localCallAcquisitionAtNode(candidate.acquisition)
	error_ := slices.IndexFunc(
		acquisition.identifiers,
		func(identifier *ast.Ident) bool {
			return info.ObjectOf(identifier) == errorObject
		},
	)
	return ctx.
		ReturnState(
			acquisition.call,
			slices.Index(acquisition.identifiers, candidate.identifier),
			error_,
		).
		WhenErrorNonNil ==
		NilStateNil
}

// receiverCopies decides when a receiver-copy call hands its receiver's
// obligation to the copy. The receiver summary of a copy method is a
// hand-off, which holds only when something takes over the copy.
type receiverCopies struct {
	ctx *ControlFlowContext
	parents map[ast.Node]ast.Node
	failures map[ast.Node]*copyFailure
}

// copyFailure is a bound receiver copy whose error is checked right after
// the call, where the copy is proven nil whenever that error is non-nil, so
// the receiver keeps its obligation on the failing branch.
type copyFailure struct {
	receiver types.Object
	error types.Object
}

func newReceiverCopies(ctx *ControlFlowContext) receiverCopies {
	copies := receiverCopies{
		ctx: ctx,
		parents: make(map[ast.Node]ast.Node),
		failures: make(map[ast.Node]*copyFailure),
	}
	ast.PreorderStack(
		ctx.Body(),
		nil,
		func(node ast.Node, stack []ast.Node) bool {
			if len(stack) != 0 {
				copies.parents[node] = stack[len(stack) - 1]
			}
			return true
		},
	)
	for _, block := range ctx.Graph().Blocks {
		if len(block.Nodes) < 2 {
			continue
		}
		node := block.Nodes[len(block.Nodes) - 2]
		if failure := copies.failure(block, node); failure != nil {
			copies.failures[node] = failure
		}
	}
	return copies
}

// failure returns the copy failure a node makes when it is the last
// statement before its block's closing branch.
func (r receiverCopies) failure(block *cfg.Block, node ast.Node) *copyFailure {
	// The graph holds a var declaration as its ValueSpec.
	acquisition, found := localCallAcquisitionAtNode(node)
	if !found {
		return nil
	}
	info := r.ctx.Info()
	receiver, _ := staticReceiverArgument(info, acquisition.call)
	copyResult := r.copyResult(acquisition.call)
	if receiver == nil ||
		copyResult < 0 ||
		!r.taken(acquisition.call) ||
		slices.ContainsFunc(
			acquisition.call.Args,
			func(argument ast.Expr) bool {
				return expressionUsesObject(info, argument, receiver)
			},
		) {
		return nil
	}
	for index, identifier := range acquisition.identifiers {
		// The blank identifier and a non-identifier target have no
		// object, so no edge proves them non-nil.
		object := info.ObjectOf(identifier)
		state := r.ctx.ReturnState(acquisition.call, copyResult, index)
		if state.WhenErrorNonNil != NilStateNil {
			continue
		}
		for _, successor := range block.Succs {
			if _, proven := ExactObjectNilStateOnEdge(info, block, successor, object);
				proven {
				return &copyFailure{receiver: receiver, error: object}
			}
		}
	}
	return nil
}

// succeeds reports whether an edge leaves a copy failure of the receiver
// on the branch where the copy succeeded, which hands the obligation to
// the copy.
func (r receiverCopies) succeeds(from, to *cfg.Block, receiver types.Object) bool {
	if len(from.Nodes) < 2 {
		return false
	}
	failure := r.failures[from.Nodes[len(from.Nodes) - 2]]
	if failure == nil || failure.receiver != receiver {
		return false
	}
	nilness, proven := ExactObjectNilStateOnEdge(r.ctx.Info(), from, to, failure.error)
	return proven && nilness == NilStateNil
}

// receiverEffect is the receiver summary of a call, which a receiver-copy
// call keeps only when something takes over its copy.
func (r receiverCopies) receiverEffect(call *ast.CallExpr) ParameterEffectSummary {
	if r.copyResult(call) >= 0 && !r.taken(call) {
		return ParameterEffectSummary{}
	}
	return r.ctx.ReceiverEffect(call)
}

// copyResult returns the result of a receiver-copy call that is the copy,
// or -1.
func (r receiverCopies) copyResult(call *ast.CallExpr) int {
	for result := range callResultCount(r.ctx.Info(), call) {
		if r.ctx.ReceiverCopyResult(call, result) {
			return result
		}
	}
	return -1
}

// taken reports whether something takes over the copy a receiver-copy
// call returns, as ReceiverCopyTaken decides.
func (r receiverCopies) taken(call *ast.CallExpr) bool {
	return ReceiverCopyTaken(
		r.ctx.Info(),
		call,
		ReceiverCopyUses{
			Parent: func(node ast.Node) ast.Node {
				return r.parents[node]
			},
			CopyResult: r.copyResult,
			ParameterEffect: r.ctx.ParameterEffect,
			ReceiverEffect: r.ctx.ReceiverEffect,
		},
	)
}

// resourceNotClosedCandidates returns the acquisitions the function owns.
func resourceNotClosedCandidates(ctx *ControlFlowContext) []localCloserCandidate {
	return localCloserCandidates(
		ctx.Info(),
		ctx.PackageSyntax(),
		ctx.Body(),
		ctx.ReturnAliasesArgument,
		unownedResults(ctx),
		ctx.NoOpCloser,
		true,
	)
}

// unownedResults reports the call results the function does not own: a
// cleanup-managed result, and a receiver copy whose receiver is proven
// unowned by its declaring scope. That receiver is a package variable, or
// a variable the enclosing declaration binds once with := to such a result
// and otherwise only rebinds to one, which covers variables captured by a
// closure. Every other copy, including one of a parameter or receiver,
// shares resources some caller may own, so it stays an obligation, as on
// main.
func unownedResults(ctx *ControlFlowContext) func(*ast.CallExpr, int) bool {
	info, body := ctx.Info(), declaringBody(ctx)
	locals := make(map[types.Object]bool)
	rebound := make(map[types.Object]bool)
	receiverUnowned := func(object types.Object) bool {
		_, variable := object.(*types.Var)
		return variable &&
			!rebound[object] &&
			(locals[object] || object.Parent() == object.Pkg().Scope())
	}
	unowned := func(call *ast.CallExpr, result int) bool {
		receiver, _ := staticReceiverArgument(info, call)
		return ctx.CleanupManagedResult(call, result) ||
			ctx.ReceiverCopyResult(call, result) && receiverUnowned(receiver)
	}
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.AssignStmt:
				call, _ := ast.Unparen(node.Rhs[0]).(*ast.CallExpr)
				receiver, _ := staticReceiverArgument(info, call)
				for index, target := range node.Lhs {
					object := info.Uses[plainIdentifier(target)]
					keeps := len(node.Rhs) == 1 &&
						call != nil &&
						(ctx.CleanupManagedResult(call, index) ||
							receiver == object &&
								ctx.ReceiverCopyResult(call, index))
					rebound[object] = rebound[object] || !keeps
				}
			case *ast.UnaryExpr:
				object := directObject(info, node.X)
				rebound[object] = rebound[object] || node.Op == token.AND
			case *ast.RangeStmt:
				rebound[directObject(info, node.Key)] = true
				rebound[directObject(info, node.Value)] = true
			}
			return true
		},
	)
	for grown := true; grown; {
		grown = false
		ast.Inspect(
			body,
			func(node ast.Node) bool {
				assignment, _ := node.(*ast.AssignStmt)
				if assignment == nil ||
					assignment.Tok != token.DEFINE ||
					len(assignment.Rhs) != 1 {
					return true
				}
				call, _ := ast.Unparen(assignment.Rhs[0]).(*ast.CallExpr)
				for index, target := range assignment.Lhs {
					object := info.Defs[plainIdentifier(target)]
					if object != nil &&
						call != nil &&
						!locals[object] &&
						unowned(call, index) {
						locals[object], grown = true, true
					}
				}
				return true
			},
		)
	}
	return unowned
}

// declaringBody returns the body of the declaration that contains the
// analysed function, so a closure sees how its captured variables were
// bound.
func declaringBody(ctx *ControlFlowContext) *ast.BlockStmt {
	enclosing := ctx.Body()
	for index := range ctx.PackageSyntax().Len() {
		file := ctx.PackageSyntax().At(index)
		if file.Pos() <= ctx.Body().Pos() && ctx.Body().End() <= file.End() {
			enclosing = enclosingDeclarationBody(file, ctx.Body())
		}
	}
	return enclosing
}

func plainIdentifier(expression ast.Expr) *ast.Ident {
	identifier, _ := ast.Unparen(expression).(*ast.Ident)
	return identifier
}

func edgeProvesResourceNil(
	info *types.Info,
	from *cfg.Block,
	to *cfg.Block,
	resourceObject types.Object,
) bool {
	state, proven := ExactObjectNilStateOnEdge(info, from, to, resourceObject)
	return proven && state == NilStateNil
}

func localCloserCandidates(
	info *types.Info,
	files *PackageSyntax,
	body *ast.BlockStmt,
	returnsAlias func(*ast.CallExpr, int, int) bool,
	unowned func(*ast.CallExpr, int) bool,
	noOpCloser func(types.Type) bool,
	constructorCallbacksTransfer bool,
) []localCloserCandidate {
	result := make([]localCloserCandidate, 0)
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
			for statementIndex, statement := range block.List {
				acquisition, found := localCallAcquisitionAtStatement(statement)
				if !found {
					continue
				}
				call := acquisition.call
				_, _, specializedWriter := writerLifecycleConstructor(info, call)
				// A helper acquisition belongs to writer-not-finalized only
				// when that rule can map its sink to an argument of this call.
				_, sink, helperWriter := writerLifecycleHelper(info, files, call)
				if call == nil ||
					commandManagedPipe(info, call) ||
					specializedWriter ||
					helperWriter && sink < len(call.Args) {
					continue
				}
				signature, _ := types.Unalias(
					info.TypeOf(call.Fun),
				).(*types.Signature)
				if signature == nil ||
					signature.Results() == nil ||
					signature.Results().Len() != len(acquisition.identifiers) {
					continue
				}
				for index, identifier := range acquisition.identifiers {
					resultType := signature.Results().At(index).Type()
					if identifier == nil ||
						identifier.Name == "_" ||
						unowned != nil && unowned(call, index) ||
						callResultAliasesArgument(
							call,
							index,
							returnsAlias,
						) ||
						!conventionalCloser(resultType) ||
						namedReceiver(
							resultType,
							pgxPackagePath,
							"BatchResults",
						) ||
						noOpCloser != nil && noOpCloser(resultType) {
						continue
					}
					object := info.ObjectOf(identifier)
					if object != nil &&
						(!constructorCallbacksTransfer ||
							!constructorCallbackCapturesObject(
								info,
								block,
								call,
								object,
							)) {
						acquisitionGuard := immediateFollowingGuard(
							block.List,
							statementIndex,
						)
						guard, successGuards := followingAcquisitionErrorGuard(
							info,
							block.List[statementIndex + 1:],
							acquisition.node,
						)
						result = append(
							result,
							localCloserCandidate{
								identifier: identifier,
								object: object,
								acquisition: acquisition.node,
								acquisitionGuard: acquisitionGuard,
								guard: guard,
								successGuards: successGuards,
							},
						)
					}
				}
			}
			return true
		},
	)
	return result
}

func constructorCallbackCapturesObject(
	info *types.Info,
	body *ast.BlockStmt,
	call *ast.CallExpr,
	object types.Object,
) bool {
	if info == nil || body == nil || call == nil || object == nil {
		return false
	}
	for _, argument := range call.Args {
		if expressionContainsCapturingCallback(info, argument, object) {
			return true
		}
	}
	references := make(map[types.Object]struct{})
	for _, argument := range call.Args {
		ast.Inspect(
			argument,
			func(node ast.Node) bool {
				identifier, found := node.(*ast.Ident)
				if !found {
					return true
				}
				reference := info.ObjectOf(identifier)
				if _, local := reference.(*types.Var);
					local && reference != object {
					references[reference] = struct{}{}
				}
				return true
			},
		)
	}
	for reference := range references {
		expression := finalLocalValueBefore(info, body, reference, call.Pos())
		if expressionContainsCapturingCallback(info, expression, object) {
			return true
		}
	}
	return false
}

func expressionContainsCapturingCallback(
	info *types.Info,
	expression ast.Expr,
	object types.Object,
) bool {
	if info == nil || expression == nil || object == nil {
		return false
	}
	captured := false
	ast.Inspect(
		expression,
		func(node ast.Node) bool {
			literal, nested := node.(*ast.FuncLit)
			if !nested {
				return true
			}
			if expressionUsesObject(info, literal.Body, object) {
				captured = true
			}
			return false
		},
	)
	return captured
}

func finalLocalValueBefore(
	info *types.Info,
	body *ast.BlockStmt,
	object types.Object,
	before token.Pos,
) ast.Expr {
	if info == nil || body == nil || object == nil || !before.IsValid() {
		return nil
	}
	var expression ast.Expr
	assignmentIndex := -1
	for statementIndex, statement := range body.List {
		if statement.Pos() <= before && before < statement.End() {
			break
		}
		assignment, assigned := statement.(*ast.AssignStmt)
		if !assigned ||
			assignment.Pos() >= before ||
			len(assignment.Lhs) != len(assignment.Rhs) {
			continue
		}
		for index, target := range assignment.Lhs {
			if directObject(info, target) == object {
				expression = assignment.Rhs[index]
				assignmentIndex = statementIndex
			}
		}
	}
	if assignmentIndex < 0 {
		return nil
	}
	for _, statement := range body.List[assignmentIndex + 1:] {
		if statement.Pos() <= before && before < statement.End() {
			break
		}
		if statementChangesOrEscapesObject(info, statement, object) {
			return nil
		}
	}
	return expression
}

func statementChangesOrEscapesObject(
	info *types.Info,
	statement ast.Stmt,
	object types.Object,
) bool {
	if info == nil || statement == nil || object == nil {
		return false
	}
	changed := false
	ast.Inspect(
		statement,
		func(node ast.Node) bool {
			if changed || node == nil {
				return false
			}
			if _, nested := node.(*ast.FuncLit); nested {
				return false
			}
			switch node := node.(type) {
			case *ast.AssignStmt:
				for _, target := range node.Lhs {
					if expressionRootObject(info, target) == object {
						changed = true
						return false
					}
				}
			case *ast.IncDecStmt:
				changed = expressionRootObject(info, node.X) == object
			case *ast.RangeStmt:
				changed = expressionRootObject(info, node.Key) == object ||
					expressionRootObject(info, node.Value) == object
			case *ast.CallExpr:
				changed = expressionUsesObject(info, node, object)
			case *ast.SendStmt:
				changed = expressionUsesObject(info, node.Value, object)
			case *ast.UnaryExpr:
				changed = node.Op == token.AND &&
					expressionRootObject(info, node.X) == object
			}
			return !changed
		},
	)
	return changed
}

func expressionRootObject(info *types.Info, expression ast.Expr) types.Object {
	switch expression := ast.Unparen(expression).(type) {
	case *ast.Ident:
		return info.ObjectOf(expression)
	case *ast.SelectorExpr:
		return expressionRootObject(info, expression.X)
	case *ast.IndexExpr:
		return expressionRootObject(info, expression.X)
	case *ast.IndexListExpr:
		return expressionRootObject(info, expression.X)
	case *ast.StarExpr:
		return expressionRootObject(info, expression.X)
	default:
		return nil
	}
}

func callResultAliasesArgument(
	call *ast.CallExpr,
	result int,
	returnsAlias func(*ast.CallExpr, int, int) bool,
) bool {
	if call == nil || result < 0 || returnsAlias == nil {
		return false
	}
	for argument := range call.Args {
		if returnsAlias(call, result, argument) {
			return true
		}
	}
	return false
}

func commandManagedPipe(info *types.Info, call *ast.CallExpr) bool {
	if info == nil || call == nil {
		return false
	}
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil {
		return false
	}
	function, _ := info.ObjectOf(selector.Sel).(*types.Func)
	if function == nil || function.Pkg() == nil || function.Pkg().Path() != "os/exec" {
		return false
	}
	switch function.Name() {
	case "StdinPipe", "StdoutPipe", "StderrPipe":
		selection := info.Selections[selector]
		return selection != nil && namedTypeName(selection.Recv()) == "Cmd"
	default:
		return false
	}
}

func immediateFollowingGuard(statements []ast.Stmt, index int) *ast.IfStmt {
	if index < 0 || index + 1 >= len(statements) {
		return nil
	}
	guard, _ := statements[index + 1].(*ast.IfStmt)
	return guard
}

// followingAcquisitionErrorGuard returns the err != nil guard among the
// returning guards on the acquisition's error that directly follow it, or
// else the first of those guards. With an err != nil guard it also returns
// the earlier guards whose bodies may run while the error is nil, which
// the obligation must cover although it starts after the err != nil guard.
func followingAcquisitionErrorGuard(
	info *types.Info,
	statements []ast.Stmt,
	acquisition ast.Node,
) (*ast.IfStmt, []*ast.IfStmt) {
	errorObject := acquisitionErrorObject(info, acquisition)
	if errorObject == nil {
		return nil, nil
	}
	var first *ast.IfStmt
	var successGuards []*ast.IfStmt
	for _, statement := range statements {
		guard, ok := statement.(*ast.IfStmt)
		if !ok || !returningErrorBranch(info, guard, errorObject) {
			return first, nil
		}
		if first == nil {
			first = guard
		}
		if returningNonNilErrorGuard(info, guard, errorObject) {
			return guard, successGuards
		}
		if conditionAdmitsNilObject(info, guard.Cond, errorObject) {
			successGuards = append(successGuards, guard)
		}
	}
	return first, nil
}

// conditionAdmitsNilObject reports whether a condition that uses object
// can hold while object is nil: every operand of its chain of && and ||
// conditions that uses object is a direct object == nil comparison or
// !(object != nil), so no other operand's truth depends on object.
func conditionAdmitsNilObject(info *types.Info, condition ast.Expr, object types.Object) bool {
	for _, operand := range logicalOperands(condition) {
		if !comparesObjectWithNil(info, operand, object, token.EQL) &&
			expressionUsesObject(info, operand, object) {
			return false
		}
	}
	return true
}

// logicalOperands returns the operands of a condition's chain of && and ||
// conditions, through parentheses.
func logicalOperands(condition ast.Expr) []ast.Expr {
	condition = ast.Unparen(condition)
	if binary, _ := condition.(*ast.BinaryExpr);
		binary != nil && (binary.Op == token.LAND || binary.Op == token.LOR) {
		return append(logicalOperands(binary.X), logicalOperands(binary.Y)...)
	}
	return []ast.Expr{condition}
}

// comparesObjectWithNil reports whether an expression is object == nil,
// when operator is ==, or object != nil, when operator is !=, either way
// round, or the negation of the other comparison.
func comparesObjectWithNil(
	info *types.Info,
	expression ast.Expr,
	object types.Object,
	operator token.Token,
) bool {
	expression = ast.Unparen(expression)
	if negation, _ := expression.(*ast.UnaryExpr); negation != nil && negation.Op == token.NOT {
		expression = ast.Unparen(negation.X)
		operator = map[token.Token]token.Token{
			token.EQL: token.NEQ,
			token.NEQ: token.EQL,
		}[operator]
	}
	comparison, _ := expression.(*ast.BinaryExpr)
	nilObject := types.Universe.Lookup("nil")
	return comparison != nil &&
		comparison.Op == operator &&
		(directObject(info, comparison.X) == object &&
			directObject(info, comparison.Y) == nilObject ||
			directObject(info, comparison.Y) == object &&
				directObject(info, comparison.X) == nilObject)
}

func returningErrorBranch(info *types.Info, guard *ast.IfStmt, errorObject types.Object) bool {
	if info == nil ||
		guard == nil ||
		errorObject == nil ||
		guard.Init != nil ||
		guard.Else != nil ||
		guard.Body == nil ||
		len(guard.Body.List) == 0 ||
		!expressionUsesObject(info, guard.Cond, errorObject) {
		return false
	}
	_, returns := guard.Body.List[len(guard.Body.List) - 1].(*ast.ReturnStmt)
	return returns
}

// localCloserObligationStarts returns where a candidate's obligation
// starts: after its err != nil guard, when one follows the acquisition,
// and at the body of each earlier guard that may run while the error is
// nil and whose condition uses the resource at most as a resource != nil
// operand, or else right after the acquisition.
func localCloserObligationStarts(
	graph *cfg.CFG,
	info *types.Info,
	candidate localCloserCandidate,
) ([]obligationStart, bool) {
	if constructionFailureProvesNil(graph, info, candidate.acquisitionGuard, candidate.object) {
		return nil, false
	}
	errorObject := acquisitionErrorObject(info, candidate.acquisition)
	if successfulAcquisitionTransfers(info, candidate.guard, errorObject, candidate.object) {
		return nil, false
	}
	if errorObject != nil && returningNonNilErrorGuard(info, candidate.guard, errorObject) {
		var starts []obligationStart
		done := false
		for _, block := range graph.Blocks {
			if !block.Live {
				continue
			}
			if block.Kind == cfg.KindIfDone && block.Stmt == candidate.guard {
				done = true
				starts = append(starts, obligationStartAt(block))
			}
			// A condition on the resource, such as value == nil or
			// !rows.Next(), may prove its body owes nothing, so only a
			// condition that leaves the resource alone, or only proves it
			// non-nil, starts there.
			if guard, _ := block.Stmt.(*ast.IfStmt);
				block.Kind == cfg.KindIfThen &&
					slices.Contains(candidate.successGuards, guard) &&
					!usesObjectBeyondNonNilCheck(
						info,
						guard.Cond,
						candidate.object,
					) {
				starts = append(starts, obligationStartAt(block))
			}
		}
		if done {
			return starts, true
		}
	}
	start, found := obligationStartAfter(graph, candidate.acquisition)
	return []obligationStart{start}, found
}

// usesObjectBeyondNonNilCheck reports whether a condition uses object
// other than in an operand of its chain of && and || conditions that is a
// direct object != nil or nil != object comparison.
func usesObjectBeyondNonNilCheck(info *types.Info, condition ast.Expr, object types.Object) bool {
	for _, operand := range logicalOperands(condition) {
		if !comparesObjectWithNil(info, operand, object, token.NEQ) &&
			expressionUsesObject(info, operand, object) {
			return true
		}
	}
	return false
}

func constructionFailureProvesNil(
	graph *cfg.CFG,
	info *types.Info,
	guard *ast.IfStmt,
	resourceObject types.Object,
) bool {
	if graph == nil ||
		info == nil ||
		guard == nil ||
		resourceObject == nil ||
		guard.Init != nil ||
		guard.Else != nil ||
		!trueWhenObjectIsNonNil(info, guard.Cond, resourceObject) {
		return false
	}
	var thenBlock *cfg.Block
	var doneBlock *cfg.Block
	for _, block := range graph.Blocks {
		if !block.Live || block.Stmt != guard {
			continue
		}
		switch block.Kind {
		case cfg.KindIfThen:
			thenBlock = block
		case cfg.KindIfDone:
			doneBlock = block
		}
	}
	if thenBlock == nil || doneBlock == nil {
		return false
	}
	seen := make(map[*cfg.Block]bool)
	work := []*cfg.Block{thenBlock}
	for len(work) > 0 {
		block := work[len(work) - 1]
		work = work[:len(work) - 1]
		if block == nil || !block.Live || seen[block] {
			continue
		}
		if block == doneBlock {
			return false
		}
		seen[block] = true
		work = append(work, block.Succs...)
	}
	return true
}

func trueWhenObjectIsNonNil(info *types.Info, expression ast.Expr, object types.Object) bool {
	binary, _ := ast.Unparen(expression).(*ast.BinaryExpr)
	if binary == nil {
		return false
	}
	if binary.Op == token.LOR {
		return trueWhenObjectIsNonNil(info, binary.X, object) ||
			trueWhenObjectIsNonNil(info, binary.Y, object)
	}
	if binary.Op != token.NEQ {
		return false
	}
	nilObject := types.Universe.Lookup("nil")
	return directObject(info, binary.X) == object &&
		directObject(info, binary.Y) == nilObject ||
		directObject(info, binary.Y) == object && directObject(info, binary.X) == nilObject
}

func successfulAcquisitionTransfers(
	info *types.Info,
	guard *ast.IfStmt,
	errorObject types.Object,
	resourceObject types.Object,
) bool {
	if info == nil ||
		guard == nil ||
		errorObject == nil ||
		resourceObject == nil ||
		guard.Init != nil ||
		guard.Else != nil ||
		guard.Body == nil ||
		len(guard.Body.List) != 1 {
		return false
	}
	comparison, _ := ast.Unparen(guard.Cond).(*ast.BinaryExpr)
	if comparison == nil || comparison.Op != token.EQL {
		return false
	}
	nilObject := types.Universe.Lookup("nil")
	if !(directObject(info, comparison.X) == errorObject &&
		directObject(info, comparison.Y) == nilObject ||
		directObject(info, comparison.Y) == errorObject &&
			directObject(info, comparison.X) == nilObject) {
		return false
	}
	statement, _ := guard.Body.List[0].(*ast.ReturnStmt)
	if statement == nil {
		return false
	}
	for _, expression := range statement.Results {
		if directObject(info, expression) == resourceObject {
			return true
		}
	}
	return false
}

func acquisitionErrorObject(info *types.Info, node ast.Node) types.Object {
	acquisition, found := localCallAcquisitionAtNode(node)
	if info == nil || !found {
		return nil
	}
	signature, _ := types.Unalias(info.TypeOf(acquisition.call.Fun)).(*types.Signature)
	if signature == nil || signature.Results().Len() != len(acquisition.identifiers) {
		return nil
	}
	for index, identifier := range acquisition.identifiers {
		if identifier != nil &&
			identifier.Name != "_" &&
			isErrorType(signature.Results().At(index).Type()) {
			return info.ObjectOf(identifier)
		}
	}
	return nil
}

func conventionalCloser(type_ types.Type) bool {
	object, _, _ := types.LookupFieldOrMethod(type_, true, nil, "Close")
	method, _ := object.(*types.Func)
	if method == nil {
		return false
	}
	signature, _ := method.Type().(*types.Signature)
	if signature == nil || signature.Params().Len() != 0 {
		return false
	}
	results := signature.Results()
	return results.Len() == 1 && isErrorType(results.At(0).Type())
}

func isErrorType(type_ types.Type) bool {
	errorInterface, _ := types.Universe.Lookup("error").Type().Underlying().(*types.Interface)
	return errorInterface != nil && types.Implements(type_, errorInterface)
}

func closeCallUsesObject(info *types.Info, call *ast.CallExpr, object types.Object) bool {
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	return selector != nil &&
		selector.Sel.Name == "Close" &&
		directObject(info, selector.X) == object
}

func methodValueUsesObject(info *types.Info, expression ast.Expr, object types.Object) bool {
	selector, _ := ast.Unparen(expression).(*ast.SelectorExpr)
	selection := info.Selections[selector]
	return selector != nil &&
		selection != nil &&
		selection.Kind() == types.MethodVal &&
		OwnedValueObject(info, selector.X) == object
}

func directObject(info *types.Info, expression ast.Expr) types.Object {
	identifier, _ := ast.Unparen(expression).(*ast.Ident)
	if identifier == nil {
		return nil
	}
	return info.ObjectOf(identifier)
}

func expressionUsesObject(info *types.Info, node ast.Node, object types.Object) bool {
	found := false
	ast.Inspect(
		node,
		func(current ast.Node) bool {
			identifier, ok := current.(*ast.Ident)
			if ok && info.ObjectOf(identifier) == object {
				found = true
				return false
			}
			return !found
		},
	)
	return found
}
