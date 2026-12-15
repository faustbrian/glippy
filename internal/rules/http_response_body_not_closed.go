package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/cfg"
	"golang.org/x/tools/go/types/typeutil"
)

const netHTTPPackagePath = "net/http"

type httpResponseBodyNotClosedRule struct{}

type httpResponseCandidate struct {
	identifier *ast.Ident
	// acquisition is the assignment or var specification that acquires
	// the response.
	acquisition ast.Node
	object types.Object
	// failure is the acquisition's error result, or nil when the call has
	// none or it is discarded.
	failure types.Object
	start obligationStart
}

// NewHTTPResponseBodyNotClosedRule constructs the local HTTP response-body
// ownership rule for product registry composition.
func NewHTTPResponseBodyNotClosedRule() Rule {
	return httpResponseBodyNotClosedRule{}
}

func (httpResponseBodyNotClosedRule) Metadata() Metadata {
	return Metadata{
		ID: "http-response-body-not-closed",
		Summary: "detects HTTP response bodies not closed on every normal return",
		Documentation: "A successful net/http client request returns a response whose Body must be closed. A locally owned response that reaches a normal return without closing or conservatively transferring its body can leak connections and prevent transport reuse. This rule follows responses from net/http package and Client request functions and the RoundTrip method of *http.Transport, and from functions in the selected local-source modules whose effect facts prove that they return such a response with its body still open, through the shared control-flow graph from the acquisition onwards. A branch on which the request error is non-nil or the response is nil carries no obligation, wherever the check appears, because net/http returns a nil response, or one whose body is already closed, with any error. Versioned selected local-source module effects decide what helpers do with a response or a body passed to them.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireControlFlow,
		RequiresEffectFacts: true,
		Categories: []Category{CategoryCorrectness, CategorySafety, CategorySuspicious},
		TargetMatrix: TargetMatrixMerge{
			UnionSafe: "each target that reports it has a real leak there, though its fix may need to be platform-specific",
		},
		KnownLimitations: []string{
			"A body Close on the right of && or || in an if or for condition, a plain expression, an assignment's right-hand side, a return or a call argument, as in return ok && resp.Body.Close() == nil, directly or through a helper or method whose own Close sits there, runs only on some paths, so it does not close the body unless the left operand is the value's own nil guard, value == nil || or value != nil &&, or any left operand that proves the response or its Body nil whenever it skips the Close, comparing either with nil in either order and combining such comparisons with &&, || and !, as in resp != nil && resp.Body != nil &&, nil != resp && or !(resp.Body == nil) &&. A hand-off there, or a callee that may hand the value off, still ends the obligation.",
			"Taking the value's address, as in cleanup(&value) or p := &value, hands it off, without checking what the holder of the pointer does, except as a formatting argument.",
			"Responses are recognized from net/http Get, Head, Post, and PostForm functions, Client.Do, Get, Head, Post, and PostForm methods, the RoundTrip method of *http.Transport, and statically resolved functions and methods whose owned-response fact holds, bound by an assignment or by any specification of a local var declaration, including declarations with several specifications. Parallel multi-expression assignments such as a, b := f(), g() remain conservative, and a response assigned to a parameter, named result or package variable is handed on.",
			"A function's result has the owned-response fact when every explicit return yields nil, a recognized acquisition, or a local bound once to one beside only nil errors, the local is used otherwise only for field reads, nil comparisons, formatting and calls whose *http.Response parameter provably borrows it, and no use of its Body, no method call on it, no other call receiving it, and no defer, go statement or function literal mentioning it can reach a return that yields it. A result whose name a defer or function literal mentions, bare returns of named results, recursion, interface dispatch, function values and helpers outside the selected modules do not have the fact, so their callers are not checked.",
			"The request error may be checked anywhere after the call, but on every path its first read must be an if condition that only compares it with nil; an error read first by errors.Is, os.IsTimeout, a switch case or any other expression leaves the acquisition untracked, while a discarded error does not. A condition proves failure through err != nil, response == nil or response.Body == nil, combined with &&, || and !, only while err still holds the acquisition's error on every path to it.",
			"Returning, sending, storing, or capturing the response, or copying it with *response, including as a call argument or channel value other than for formatting, transfers ownership. A body argument transfers ownership only when the destination parameter itself has Close() error or the body is the request body of the net/http Post function, the Client Post method, NewRequest or NewRequestWithContext; passing Body as another io.Reader does not discharge the obligation. A body passed into a variadic parameter is judged by its element type alone, because the strict body summary does not follow the slice's elements.",
			"Passing the response to a statically resolved selected-module function completes the obligation when the strict body summary of its *http.Response parameter ends the body on every normally returning path, and leaves it open when the helper only reads Body, through Read or the exact io reads, fields, Cookies, Location or ProtoAtLeast on every path. A close or ending call on the right of && or || in one control-flow step runs only on some paths, unless the left operand proves the parameter or its Body nil whenever it skips the right one, as for a direct body Close, such as value != nil && value.Body != nil &&, nil != value && or !(value == nil) &&. Only in an assignment to blank identifiers whose value reaches the ending call through parentheses, ! and binary operators alone, with no call after the close, as in _ = flag && resp.Body.Close() == nil, and only when the helper has no second such close that may cover the first, does the helper count as borrowing the body, so its caller keeps the obligation, and a caller that can learn the helper's condition anyway, by recomputing it, as in if resp.StatusCode != http.StatusOK { return } after a helper that closes only then, or from a result, pointer or variable the helper sets from it, is reported where it skips the close; in an expression statement, which always passes the value to a call, behind any other call, or in a return, an if or for condition or any other statement, the value may tell the caller whether the body closed, so the helper takes over the response. This is stricter than the summary of a close under a separate if statement, as in if flag { resp.Body.Close() }, which closes on some paths only and so still takes over the response. Any other destination, including a helper that closes on some paths only, a parameter of another type, a function value or a dynamic call, takes over the response.",
			"A statically resolved helper in a selected local-source module that provably borrows Body leaves the obligation open; guaranteed closure or transfer must cover every normally returning helper path. For a *http.Response or io.ReadCloser parameter the rule uses its own strict body summary, in which any use outside its allowlist, such as a method value or the address of the parameter, is unknown, so the call hands the value on.",
			"RoundTrip through an http.RoundTripper interface, function values and other dynamic calls are not tracked, because a test double or a transport that builds a fresh response may stand behind them; a middleware or custom transport is followed only through the owned-response fact, as when its RoundTrip returns the result of a *http.Transport.",
			"Passing the response or its Body to a fmt function, or as an any-typed argument of a log or log/slog function or method, only formats it and leaves the obligation open.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Close a successful HTTP response body",
				Incorrect: "response, err := http.Get(url)\nif err != nil { return err }\nreturn use(response.Body)",
				Correct: "response, err := http.Get(url)\nif err != nil { return err }\ndefer response.Body.Close()\nreturn use(response.Body)",
			},
		},
	}
}

func (httpResponseBodyNotClosedRule) RunControlFlow(ctx *ControlFlowContext) ([]Finding, error) {
	if ctx == nil ||
		ctx.Body() == nil ||
		ctx.Graph() == nil ||
		ctx.Info() == nil ||
		ctx.Package() == nil {
		return nil, fmt.Errorf(
			"http-response-body-not-closed requires a complete control-flow context",
		)
	}
	if !packageImports(ctx.Package(), netHTTPPackagePath) {
		return nil, nil
	}
	info := ctx.Info()
	findings := make([]Finding, 0)
	for _, candidate := range httpResponseCandidates(ctx) {
		stale := staleFailureConditions(info, candidate)
		if !obligationReachesOpenReturnWithEdgeDischarge(
			candidate.start,
			func(node ast.Node) obligationEffect {
				return httpResponseObligationEffect(ctx, node, candidate.object)
			},
			func(from, to *cfg.Block) bool {
				failure := candidate.failure
				if len(from.Nodes) != 0 && stale[from.Nodes[len(from.Nodes) - 1]] {
					failure = nil
				}
				return httpResponseEdgeDischarged(
					info,
					from,
					to,
					candidate.object,
					failure,
				)
			},
		) {
			continue
		}
		range_, err := ctx.Range(candidate.identifier)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "http-response-body-not-closed",
				Message: fmt.Sprintf(
					"HTTP response %q body is not closed or transferred on every normally returning path",
					candidate.identifier.Name,
				),
				Range: range_,
				Help: "defer response.Body.Close after checking the request error or transfer ownership explicitly",
			},
		)
	}
	return findings, nil
}

// httpResponseCandidates returns the responses the function acquires from
// net/http or from a helper whose result facts prove that the caller owns
// the open body, each starting right after its acquisition.
func httpResponseCandidates(ctx *ControlFlowContext) []httpResponseCandidate {
	result := make([]httpResponseCandidate, 0)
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
			for _, statement := range block.List {
				for _, acquisition := range
					localCallAcquisitionsAtStatement(statement) {
					candidate, matched := httpResponseAcquisition(
						ctx,
						acquisition,
					)
					if !matched {
						continue
					}
					start, found := obligationStartAfter(
						ctx.Graph(),
						acquisition.node,
					)
					if !found || !start.block.Live {
						continue
					}
					candidate.start = start
					candidate.acquisition = acquisition.node
					if candidate.failure != nil &&
						!errorFirstReadsAreNilChecks(
							ctx.Info(),
							ctx.Graph(),
							candidate,
						) {
						continue
					}
					result = append(result, candidate)
				}
			}
			return true
		},
	)
	return result
}

// httpResponseAcquisition matches one acquisition of an owned response. A
// named error result must be compared with nil somewhere in the function,
// so that an error path handled in a form the rule does not follow, such as
// a switch, is not mistaken for a leak.
func httpResponseAcquisition(
	ctx *ControlFlowContext,
	acquisition localCallAcquisition,
) (httpResponseCandidate, bool) {
	info := ctx.Info()
	call := acquisition.call
	direct := HTTPResponseAcquisitionCall(info, call)
	var candidate httpResponseCandidate
	for index, identifier := range acquisition.identifiers {
		object := info.ObjectOf(identifier)
		if object == nil || object.Name() == "_" {
			continue
		}
		switch {
		case candidate.object == nil &&
			HTTPResponsePointer(object.Type()) &&
			// A parameter, named result or package variable outlives
			// the function, so assigning to it hands the response on.
			ctx.Body().Pos() <= object.Pos() &&
			object.Pos() < ctx.Body().End() &&
			(direct && index == 0 ||
				!direct && ctx.OwnedHTTPResponseResult(call, index)):
			candidate.identifier = identifier
			candidate.object = object
		case isErrorType(object.Type()) && candidate.failure == nil:
			candidate.failure = object
		}
	}
	return candidate, candidate.object != nil
}

// staleFailureConditions returns the graph nodes reachable from the
// acquisition through a later assignment to its error, where the error no
// longer says whether the request failed. A path that reaches the
// acquisition again starts afresh.
func staleFailureConditions(info *types.Info, candidate httpResponseCandidate) map[ast.Node]bool {
	stale := make(map[ast.Node]bool)
	if candidate.failure == nil {
		return stale
	}
	type work struct {
		block *cfg.Block
		offset int
		stale bool
	}
	queue := []work{{block: candidate.start.block, offset: candidate.start.offset}}
	seen := make(map[work]bool)
	for len(queue) > 0 {
		current := queue[len(queue) - 1]
		queue = queue[:len(queue) - 1]
		if !current.block.Live || seen[current] {
			continue
		}
		seen[current] = true
		isStale := current.stale
		restarted := false
		for _, node := range current.block.Nodes[current.offset:] {
			if node == candidate.acquisition {
				restarted = true
				break
			}
			if isStale {
				stale[node] = true
			}
			if assignsObject(info, node, candidate.failure) {
				isStale = true
			}
		}
		if restarted {
			continue
		}
		for _, successor := range current.block.Succs {
			queue = append(queue, work{block: successor, stale: isStale})
		}
	}
	return stale
}

// errorFirstReadsAreNilChecks reports whether, on every path from the
// acquisition, the first read of its error is an if condition that only
// compares the error with nil. An error inspected first in any other way,
// such as errors.Is, os.IsTimeout or a switch case, may end the function
// on a failure the rule cannot see, so the acquisition is not tracked.
func errorFirstReadsAreNilChecks(
	info *types.Info,
	graph *cfg.CFG,
	candidate httpResponseCandidate,
) bool {
	conditions := make(map[ast.Node]bool)
	for _, block := range graph.Blocks {
		if statement, ok := block.Stmt.(*ast.IfStmt); ok {
			conditions[statement.Cond] = true
		}
	}
	type work struct {
		block *cfg.Block
		offset int
	}
	queue := []work{{block: candidate.start.block, offset: candidate.start.offset}}
	seen := make(map[work]bool)
	for len(queue) > 0 {
		current := queue[len(queue) - 1]
		queue = queue[:len(queue) - 1]
		if seen[current] {
			continue
		}
		seen[current] = true
		ended := false
		for _, node := range current.block.Nodes[current.offset:] {
			if node == candidate.acquisition {
				ended = true
				break
			}
			if readsObjectOutsideTargets(info, node, candidate.failure) {
				if !conditions[node] ||
					!onlyNilComparisons(info, node, candidate.failure) {
					return false
				}
				ended = true
				break
			}
			if assignsObject(info, node, candidate.failure) {
				ended = true
				break
			}
		}
		if ended {
			continue
		}
		for _, successor := range current.block.Succs {
			queue = append(queue, work{block: successor})
		}
	}
	return true
}

// readsObjectOutsideTargets reports whether a graph node reads the object anywhere other
// than as an assignment target.
func readsObjectOutsideTargets(info *types.Info, node ast.Node, object types.Object) bool {
	read := false
	ast.PreorderStack(
		node,
		nil,
		func(current ast.Node, stack []ast.Node) bool {
			identifier, ok := current.(*ast.Ident)
			if read || !ok || info.Uses[identifier] != object {
				return !read
			}
			if len(stack) != 0 {
				if assignment, ok := stack[len(stack) - 1].(*ast.AssignStmt);
					ok &&
						slices.Contains(
							assignment.Lhs,
							ast.Expr(identifier),
						) {
					return true
				}
			}
			read = true
			return false
		},
	)
	return read
}

// onlyNilComparisons reports whether every use of the object in a condition
// compares it with nil.
func onlyNilComparisons(info *types.Info, condition ast.Node, object types.Object) bool {
	valid := true
	ast.PreorderStack(
		condition,
		nil,
		func(current ast.Node, stack []ast.Node) bool {
			identifier, ok := current.(*ast.Ident)
			if !valid || !ok || info.Uses[identifier] != object {
				return valid
			}
			comparison, _ := stack[len(stack) - 1].(*ast.BinaryExpr)
			valid = comparison != nil &&
				(comparison.Op == token.EQL || comparison.Op == token.NEQ) &&
				(info.Types[comparison.X].IsNil() ||
					info.Types[comparison.Y].IsNil())
			return valid
		},
	)
	return valid
}

// httpResponseEdgeDischarged reports whether a branch of an if statement
// proves that the request failed or that the response is nil. net/http
// returns a nil response, or one whose body is already closed, together
// with any error.
func httpResponseEdgeDischarged(
	info *types.Info,
	from *cfg.Block,
	to *cfg.Block,
	response types.Object,
	failure types.Object,
) bool {
	guard, _ := to.Stmt.(*ast.IfStmt)
	if guard == nil || len(from.Nodes) == 0 || from.Nodes[len(from.Nodes) - 1] != guard.Cond {
		return false
	}
	// The condition's block leads to the then block when it holds and to
	// the else or done block when it does not.
	return conditionProvesNoResponse(
		info,
		guard.Cond,
		to.Kind == cfg.KindIfThen,
		response,
		failure,
	)
}

// conditionProvesNoResponse reports whether a condition evaluating to
// outcome proves the error non-nil or the response or its Body nil.
func conditionProvesNoResponse(
	info *types.Info,
	condition ast.Expr,
	outcome bool,
	response types.Object,
	failure types.Object,
) bool {
	switch condition := ast.Unparen(condition).(type) {
	case *ast.UnaryExpr:
		return condition.Op == token.NOT &&
			conditionProvesNoResponse(info, condition.X, !outcome, response, failure)
	case *ast.BinaryExpr:
		left := func(value bool) bool {
			return conditionProvesNoResponse(
				info,
				condition.X,
				value,
				response,
				failure,
			)
		}
		right := func(value bool) bool {
			return conditionProvesNoResponse(
				info,
				condition.Y,
				value,
				response,
				failure,
			)
		}
		switch condition.Op {
		case token.LAND:
			if outcome {
				return left(true) || right(true)
			}
			return left(false) && right(false)
		case token.LOR:
			if outcome {
				return left(true) && right(true)
			}
			return left(false) || right(false)
		case token.EQL, token.NEQ:
			nilObject := types.Universe.Lookup("nil")
			operand := condition.X
			if directObject(info, operand) == nilObject {
				operand = condition.Y
			} else if directObject(info, condition.Y) != nilObject {
				return false
			}
			// A nil Body leaves nothing to close, like a nil response.
			compared := directObject(info, operand)
			if directResponseBody(info, operand, response) {
				compared = response
			}
			nonNil := (condition.Op == token.NEQ) == outcome
			return failure != nil && compared == failure && nonNil ||
				compared == response && !nonNil
		}
	}
	return false
}

// guardedHTTPResponseCandidates returns the direct net/http responses
// followed immediately by a returning err != nil guard, each starting after
// the guard. http-response-body-used-after-close tracks these.
func guardedHTTPResponseCandidates(
	body *ast.BlockStmt,
	graph *cfg.CFG,
	info *types.Info,
) []httpResponseCandidate {
	doneBlocks := make(map[*ast.IfStmt]*cfg.Block)
	for _, block := range graph.Blocks {
		statement, ok := block.Stmt.(*ast.IfStmt)
		if block.Live && ok && block.Kind == cfg.KindIfDone {
			doneBlocks[statement] = block
		}
	}
	result := make([]httpResponseCandidate, 0)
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
			for index := 0; index + 1 < len(block.List); index++ {
				acquisition, found := localCallAcquisitionAtStatement(
					block.List[index],
				)
				if !found {
					continue
				}
				response, object, errorObject, matched := guardedHTTPResponseAcquisition(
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
					httpResponseCandidate{
						identifier: response,
						object: object,
						start: obligationStartAt(start),
					},
				)
			}
			return true
		},
	)
	return result
}

func guardedHTTPResponseAcquisition(
	info *types.Info,
	acquisition localCallAcquisition,
) (*ast.Ident, types.Object, types.Object, bool) {
	if info == nil || acquisition.call == nil || len(acquisition.identifiers) != 2 {
		return nil, nil, nil, false
	}
	response := acquisition.identifiers[0]
	errorIdentifier := acquisition.identifiers[1]
	call := acquisition.call
	if response == nil ||
		response.Name == "_" ||
		errorIdentifier == nil ||
		errorIdentifier.Name == "_" ||
		call == nil ||
		!httpResponseAcquisitionCall(info, call) ||
		!namedReceiver(info.TypeOf(response), netHTTPPackagePath, "Response") {
		return nil, nil, nil, false
	}
	responseObject := info.ObjectOf(response)
	errorObject := info.ObjectOf(errorIdentifier)
	if responseObject == nil || errorObject == nil {
		return nil, nil, nil, false
	}
	return response, responseObject, errorObject, true
}

// HTTPResponseAcquisitionCall reports whether a call is a net/http Get,
// Head, Post or PostForm function, a Client Do, Get, Head, Post or PostForm
// method, or the RoundTrip method of *http.Transport, each of which returns
// a response whose body the caller must close.
func HTTPResponseAcquisitionCall(info *types.Info, call *ast.CallExpr) bool {
	return info != nil &&
		call != nil &&
		(httpResponseAcquisitionCall(info, call) || transportRoundTripCall(info, call))
}

// transportRoundTripCall reports whether a call is the RoundTrip method
// declared on *http.Transport. RoundTrip of an http.RoundTripper interface
// is not one, since any implementation, such as a test double, may stand
// behind it.
func transportRoundTripCall(info *types.Info, call *ast.CallExpr) bool {
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil {
		return false
	}
	selection := info.Selections[selector]
	function, _ := selectionObject(selection).(*types.Func)
	return function != nil &&
		function.Name() == "RoundTrip" &&
		function.Pkg() != nil &&
		function.Pkg().Path() == netHTTPPackagePath &&
		namedReceiver(selection.Recv(), netHTTPPackagePath, "Transport")
}

// HTTPResponseParameter returns the static callee and parameter index that
// argument index of a call binds, and whether that parameter has type
// *http.Response, the only parameters whose effect summaries say what
// happens to a response's body.
func HTTPResponseParameter(
	info *types.Info,
	call *ast.CallExpr,
	index int,
) (*types.Func, int, bool) {
	callee := typeutil.StaticCallee(info, call)
	parameter, valid := StaticCallParameter(info, call, callee, index)
	return callee, parameter, valid &&
		HTTPResponsePointer(callee.Signature().Params().At(parameter).Type())
}

// HTTPRequestBodySink reports whether argument index of a call is the
// request body of the net/http Post function, the Client Post method,
// NewRequest or NewRequestWithContext. net/http closes a request body that
// has Close when it sends the request, so the body passes to the request.
func HTTPRequestBodySink(info *types.Info, call *ast.CallExpr, index int) bool {
	function, _ := typeutil.Callee(info, call).(*types.Func)
	parameter, valid := StaticCallParameter(info, call, function, index)
	if !valid || function.Pkg() == nil || function.Pkg().Path() != netHTTPPackagePath {
		return false
	}
	switch function.Name() {
	case "Post", "NewRequest":
		return parameter == 2
	case "NewRequestWithContext":
		return parameter == 3
	}
	return false
}

// IOReaderArgument returns the index of the reader argument of io.ReadAll,
// ReadAtLeast, ReadFull, Copy, CopyN or CopyBuffer, which read from the
// reader without closing it, or -1 for any other call.
func IOReaderArgument(info *types.Info, call *ast.CallExpr) int {
	function, _ := typeutil.Callee(info, call).(*types.Func)
	if function == nil || function.Pkg() == nil || function.Pkg().Path() != ioPackagePath {
		return -1
	}
	switch function.Name() {
	case "ReadAll", "ReadAtLeast", "ReadFull":
		return 0
	case "Copy", "CopyN", "CopyBuffer":
		return 1
	}
	return -1
}

// HTTPResponsePointer reports whether a type is *net/http.Response.
func HTTPResponsePointer(type_ types.Type) bool {
	return responsePointer(type_) && namedReceiver(type_, netHTTPPackagePath, "Response")
}

func httpResponseAcquisitionCall(info *types.Info, call *ast.CallExpr) bool {
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil {
		return false
	}
	selection := info.Selections[selector]
	function, _ := selectionObject(selection).(*types.Func)
	if selection == nil {
		function, _ = info.ObjectOf(selector.Sel).(*types.Func)
		if function == nil ||
			function.Pkg() == nil ||
			function.Pkg().Path() != netHTTPPackagePath {
			return false
		}
		switch function.Name() {
		case "Get", "Head", "Post", "PostForm":
			return true
		default:
			return false
		}
	}
	if function == nil ||
		function.Pkg() == nil ||
		function.Pkg().Path() != netHTTPPackagePath ||
		!namedReceiver(selection.Recv(), netHTTPPackagePath, "Client") {
		return false
	}
	switch function.Name() {
	case "Do", "Get", "Head", "Post", "PostForm":
		return true
	default:
		return false
	}
}

func httpResponseObligationEffect(
	ctx *ControlFlowContext,
	node ast.Node,
	response types.Object,
) obligationEffect {
	info := ctx.Info()
	if nodeContainsResponseBodyClose(info, node, response) {
		return obligationCompleted
	}
	if nodeTransfersResponseBody(ctx, node, response) {
		return obligationTransferred
	}
	return guardedObjectObligationEffect(
		info,
		node,
		response,
		func(binary *ast.BinaryExpr) bool {
			return HTTPResponseShortCircuitGuard(info, binary, response)
		},
		nil,
		nil,
		func(call *ast.CallExpr, index int) ParameterEffectSummary {
			return httpResponseParameterEffect(ctx, call, index)
		},
		ParameterEffectClose | ParameterEffectTransfer,
		nil,
	)
}

// httpResponseParameterEffect returns the strict body summary of the
// parameter a response argument binds; any other parameter is unknown, so
// the response counts as handed off.
func httpResponseParameterEffect(
	ctx *ControlFlowContext,
	call *ast.CallExpr,
	index int,
) ParameterEffectSummary {
	switch ctx.HTTPBodyEffect(call, index) {
	case HTTPBodyEnded:
		return ParameterEffectSummary{
			Known: true,
			Always: true,
			Kinds: ParameterEffectClose,
			GuaranteedKinds: ParameterEffectClose,
		}
	case HTTPBodyBorrowed:
		return ParameterEffectSummary{Known: true}
	}
	return ParameterEffectSummary{}
}

func nodeContainsResponseBodyClose(info *types.Info, node ast.Node, response types.Object) bool {
	closed := false
	ast.PreorderStack(
		node,
		nil,
		func(current ast.Node, stack []ast.Node) bool {
			if closed {
				return false
			}
			if _, nested := current.(*ast.FuncLit); nested {
				return false
			}
			call, ok := current.(*ast.CallExpr)
			if ok &&
				responseBodyCloseCall(info, call, response) &&
				!responseBodyCloseShortCircuit(info, call, stack, response) {
				closed = true
				return false
			}
			return true
		},
	)
	return closed
}

// responseBodyCloseShortCircuit reports whether a body Close lies on the
// right of && or ||, so it runs only on some paths, unless the left
// operand is an HTTPResponseShortCircuitGuard of the response.
func responseBodyCloseShortCircuit(
	info *types.Info,
	call *ast.CallExpr,
	stack []ast.Node,
	response types.Object,
) bool {
	return shortCircuitOperandUnless(
		call,
		stack,
		func(binary *ast.BinaryExpr) bool {
			return HTTPResponseShortCircuitGuard(info, binary, response)
		},
	)
}

// HTTPResponseShortCircuitGuard reports whether the left operand of
// binary, an && or || operator, proves the response object, a
// *net/http.Response variable, or its Body field nil whenever it skips the
// right operand: when it is false for && or true for ||. Such a guard
// leaves nothing to close on the skipped path, so a Close or a closing
// call in the right operand counts as running. It proves what
// conditionProvesNoResponse proves without an error variable: a nil
// comparison of the response or its Body in either operand order,
// combined with &&, || and !, as in resp != nil && resp.Body != nil,
// nil != resp or !(resp.Body == nil). Any other operator is never a guard.
func HTTPResponseShortCircuitGuard(
	info *types.Info,
	binary *ast.BinaryExpr,
	response types.Object,
) bool {
	if binary.Op != token.LAND && binary.Op != token.LOR {
		return false
	}
	return conditionProvesNoResponse(info, binary.X, binary.Op == token.LOR, response, nil)
}

func responseBodyCloseCall(info *types.Info, call *ast.CallExpr, response types.Object) bool {
	if call == nil || len(call.Args) != 0 {
		return false
	}
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil || selector.Sel.Name != "Close" {
		return false
	}
	function, _ := selectionObject(info.Selections[selector]).(*types.Func)
	return function != nil &&
		function.Name() == "Close" &&
		directResponseBody(info, selector.X, response)
}

func nodeTransfersResponseBody(ctx *ControlFlowContext, node ast.Node, response types.Object) bool {
	info := ctx.Info()
	transferred := false
	ast.PreorderStack(
		node,
		nil,
		func(current ast.Node, _ []ast.Node) bool {
			if transferred {
				return false
			}
			if literal, nested := current.(*ast.FuncLit); nested {
				if expressionUsesObject(info, literal.Body, response) {
					transferred = true
				}
				return false
			}
			switch current := current.(type) {
			case *ast.CallExpr:
				if callTransfersResponseBody(ctx, current, response) {
					transferred = true
					return false
				}
			case *ast.ReturnStmt:
				for _, expression := range current.Results {
					if directResponseBody(info, expression, response) ||
						dereferencedResponse(info, expression, response) {
						transferred = true
						return false
					}
				}
			case *ast.SendStmt:
				if directResponseBody(info, current.Value, response) ||
					dereferencedResponse(info, current.Value, response) {
					transferred = true
					return false
				}
			case *ast.AssignStmt:
				for _, expression := range current.Rhs {
					if directResponseBody(info, expression, response) ||
						dereferencedResponse(info, expression, response) ||
						responseBodyMethodValue(
							info,
							expression,
							response,
						) {
						transferred = true
						return false
					}
				}
			case *ast.ValueSpec:
				for _, expression := range current.Values {
					if dereferencedResponse(info, expression, response) {
						transferred = true
						return false
					}
				}
			case *ast.CompositeLit:
				for _, element := range current.Elts {
					if compositeElementUsesResponseBody(
						info,
						element,
						response,
					) {
						transferred = true
						return false
					}
				}
			}
			return true
		},
	)
	return transferred
}

func callTransfersResponseBody(
	ctx *ControlFlowContext,
	call *ast.CallExpr,
	response types.Object,
) bool {
	info := ctx.Info()
	signature, _ := types.Unalias(info.TypeOf(call.Fun)).(*types.Signature)
	if signature == nil || signature.Params() == nil {
		return false
	}
	for index, argument := range call.Args {
		if dereferencedResponse(info, argument, response) &&
			!FormattingBorrow(info, call, index) {
			return true
		}
		if !directResponseBody(info, argument, response) {
			continue
		}
		if HTTPRequestBodySink(info, call, index) {
			return true
		}
		parameterIndex := index
		variadic := signature.Variadic() && parameterIndex >= signature.Params().Len() - 1
		if variadic {
			parameterIndex = signature.Params().Len() - 1
		}
		// The strict body summary does not follow variadic elements, and a
		// general summary's borrow is weaker than its allowlist, so
		// variadic bodies are judged by their element type.
		summary := ctx.ParameterEffect(call, index)
		if !variadic &&
			types.TypeString(signature.Params().At(parameterIndex).Type(), nil) ==
				"io.ReadCloser" {
			// The strict body summary hands the body on unless it borrows.
			if ctx.HTTPBodyEffect(call, index) != HTTPBodyBorrowed {
				return true
			}
			continue
		}
		if summary.Known && !variadic {
			if summary.GuaranteesAny(ParameterEffectClose | ParameterEffectTransfer) {
				return true
			}
			continue
		}
		if parameterIndex < 0 || parameterIndex >= signature.Params().Len() {
			continue
		}
		parameterType := signature.Params().At(parameterIndex).Type()
		if signature.Variadic() && parameterIndex == signature.Params().Len() - 1 {
			slice, _ := types.Unalias(parameterType).(*types.Slice)
			if slice != nil {
				parameterType = slice.Elem()
			}
		}
		if conventionalCloser(parameterType) {
			return true
		}
	}
	return false
}

func directResponseBody(info *types.Info, expression ast.Expr, response types.Object) bool {
	selector, _ := ast.Unparen(expression).(*ast.SelectorExpr)
	if selector == nil ||
		selector.Sel.Name != "Body" ||
		directObject(info, selector.X) != response {
		return false
	}
	field, _ := selectionObject(info.Selections[selector]).(*types.Var)
	return field != nil &&
		field.IsField() &&
		field.Pkg() != nil &&
		field.Pkg().Path() == netHTTPPackagePath &&
		field.Name() == "Body"
}

func responseBodyMethodValue(info *types.Info, expression ast.Expr, response types.Object) bool {
	selector, _ := ast.Unparen(expression).(*ast.SelectorExpr)
	return selector != nil && directResponseBody(info, selector.X, response)
}

func compositeElementUsesResponseBody(
	info *types.Info,
	element ast.Expr,
	response types.Object,
) bool {
	if keyed, ok := element.(*ast.KeyValueExpr); ok {
		element = keyed.Value
	}
	return directResponseBody(info, element, response) ||
		dereferencedResponse(info, element, response)
}

// dereferencedResponse reports whether an expression copies the response
// value, as in clone := *response, whose copy shares the open body.
func dereferencedResponse(info *types.Info, expression ast.Expr, response types.Object) bool {
	star, _ := ast.Unparen(expression).(*ast.StarExpr)
	return star != nil && directObject(info, star.X) == response
}
