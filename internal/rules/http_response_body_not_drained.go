package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/types"
	"sort"
	"strings"

	"golang.org/x/tools/go/cfg"
	"golang.org/x/tools/go/types/typeutil"
)

type httpResponseBodyNotDrainedRule struct{}

// drainResponse is a response the function acquires, with the block that
// follows its error guard.
type drainResponse struct {
	identifier *ast.Ident
	object types.Object
	entry *cfg.Block
}

type drainState struct {
	open *bool
	deferredClose *bool
}

// NewHTTPResponseBodyNotDrainedRule constructs the rule for response bodies
// closed without being read, before Go 1.27 drained them on close.
func NewHTTPResponseBodyNotDrainedRule() Rule {
	return httpResponseBodyNotDrainedRule{}
}

func (httpResponseBodyNotDrainedRule) Metadata() Metadata {
	return Metadata{
		ID: "http-response-body-not-drained",
		Summary: "detects HTTP response bodies closed without being read",
		Documentation: "Before Go 1.27, the HTTP/1 transport reuses a connection only when the previous response body was read to the end before it was closed. Closing a body that was never read, typically on an early return after a bad status, makes the transport discard the connection, so under load every such request opens a new TCP and TLS connection. Go 1.27 drains up to 256 KiB on Close itself, so the rule applies only to modules whose go version is before 1.27. The rule follows a response from a call that returns an *http.Response and an error, checked with a returning err != nil guard, and reports an explicit Body.Close, or a return that runs a deferred Body.Close, on a path where the body has not been read, drained or passed to another function.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		MaximumGoVersion: "1.27",
		Requirement: RequireControlFlow,
		Categories: []Category{CategoryPerformance},
		KnownLimitations: []string{
			"Any use of the Body other than Close counts as reading it, including a decoder that stops before the end and a deferred call or deferred function literal that drains it, whatever the order of the deferred calls; only a body never touched before it is closed is reported.",
			"Passing the response to another function counts as reading the body, because the function may drain it.",
			"Paths are joined, so a deferred Close registered on one path and an unread body on another can be reported together at a return they share.",
			"It is a restriction rule because closing an unread body is correct, only slower, and an error path that runs rarely does not need the connection.",
			"It runs only when the module's go version is known and before 1.27, because from Go 1.27 Close drains small bodies itself. The drain follows the toolchain that builds the program, but a rule sees only the go version the module declares, which is also the oldest toolchain the module promises to build with, so a module that builds with Go 1.27 or later but declares an older go version is still reported.",
			"HTTP/2 responses reset only their stream on Close and keep the connection, but the rule cannot tell which protocol a response used. Responses from http.Head and Client.Head, and from Do with a request the function creates by http.NewRequest or NewRequestWithContext with the constant method HEAD, have no body and are skipped; a HEAD request built any other way, and a 204 or 304 status, which has no body either, are not recognized.",
			"Test files, generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Drain the body before returning",
				Incorrect: "response, err := client.Do(request)\nif err != nil { return err }\ndefer response.Body.Close()\nif response.StatusCode != http.StatusOK { return errStatus }",
				Correct: "response, err := client.Do(request)\nif err != nil { return err }\ndefer response.Body.Close()\nif response.StatusCode != http.StatusOK {\n\t_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))\n\treturn errStatus\n}",
			},
		},
	}
}

func (httpResponseBodyNotDrainedRule) RunControlFlow(ctx *ControlFlowContext) ([]Finding, error) {
	responses, ok := drainResponses(ctx)
	if !ok {
		return nil, fmt.Errorf(
			"http-response-body-not-drained requires a complete control-flow context",
		)
	}
	reported := make(map[ast.Node]string)
	for _, response := range responses {
		complete := runDrainFlow(
			ctx,
			response,
			func(state drainState, node ast.Node, record bool) {
				if !*state.open {
					return
				}
				if responseBodyRead(ctx.Info(), node, response.object) {
					*state.open = false
					return
				}
				// A deferred function literal that uses the body other than
				// to close it, such as one that drains and then closes it,
				// counts as a read whichever deferred call runs first.
				if deferred, ok := node.(*ast.DeferStmt); ok {
					if literal, ok := ast.Unparen(
						deferred.Call.Fun,
					).(*ast.FuncLit);
						ok &&
							responseBodyRead(
								ctx.Info(),
								literal,
								response.object,
							) {
						*state.open = false
						return
					}
				}
				// The arguments of a deferred or spawned call run now, so
				// every call the node evaluates is immediate.
				for _, call := range drainOrderedCalls(node) {
					if responseBodyCloseCall(
						ctx.Info(),
						call,
						response.object,
					) {
						if record {
							reported[call] = "explicit"
						}
						*state.open = false
						return
					}
				}
				if deferredStatement, ok := node.(*ast.DeferStmt);
					ok &&
						deferredBodyClose(
							ctx.Info(),
							deferredStatement.Call,
							response.object,
						) {
					*state.deferredClose = true
				}
				if _, returns := node.(*ast.ReturnStmt);
					returns && *state.deferredClose && record {
					reported[node] = "deferred"
				}
			},
		)
		if !complete {
			return nil, nil
		}
	}
	return clientResponseFindings(
		ctx,
		reported,
		func(kind string) Finding {
			message := "the response body is closed without being read, so its connection is not reused"
			if kind == "deferred" {
				message = "this return runs the deferred Body.Close on a body that was never read, so its connection is not reused"
			}
			return Finding{
				MessageKey: "http-response-body-not-drained",
				Message: message,
				Help: "drain the body with io.Copy(io.Discard, io.LimitReader(body, limit)) before closing it",
			}
		},
	)
}

// drainResponses validates the context and returns the responses the
// function acquires with the block after their error guard. It reports
// false for an incomplete context.
func drainResponses(ctx *ControlFlowContext) ([]drainResponse, bool) {
	if ctx == nil ||
		ctx.Body() == nil ||
		ctx.Graph() == nil ||
		ctx.Info() == nil ||
		ctx.Package() == nil {
		return nil, false
	}
	if file := ctx.File(); file != nil && strings.HasSuffix(file.Path(), "_test.go") {
		return nil, true
	}
	info := ctx.Info()
	doneBlocks := make(map[*ast.IfStmt]*cfg.Block)
	for _, block := range ctx.Graph().Blocks {
		statement, ok := block.Stmt.(*ast.IfStmt)
		if block.Live && ok && block.Kind == cfg.KindIfDone {
			doneBlocks[statement] = block
		}
	}
	result := make([]drainResponse, 0)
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
					acquisition.call == nil {
					continue
				}
				response, failure := acquisition.identifiers[0], acquisition.identifiers[1]
				if response == nil ||
					response.Name == "_" ||
					failure == nil ||
					failure.Name == "_" {
					continue
				}
				// A HEAD response has no body to drain.
				if headRequest(info, ctx.Body(), acquisition.call) {
					continue
				}
				results, _ := info.TypeOf(acquisition.call).(*types.Tuple)
				object := info.ObjectOf(response)
				guard, _ := block.List[index + 1].(*ast.IfStmt)
				entry := doneBlocks[guard]
				if results == nil ||
					results.Len() != 2 ||
					!namedReceiver(
						results.At(0).Type(),
						netHTTPPackagePath,
						"Response",
					) ||
					!responsePointer(results.At(0).Type()) ||
					object == nil ||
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
					drainResponse{
						identifier: response,
						object: object,
						entry: entry,
					},
				)
			}
			return true
		},
	)
	return result, true
}

// runDrainFlow runs a may-flow over the graph from the response's
// entry block, then replays every reached block with record set.
func runDrainFlow(
	ctx *ControlFlowContext,
	response drainResponse,
	step func(drainState, ast.Node, bool),
) bool {
	transfer := func(record bool) func(drainState, ast.Node) bool {
		return func(state drainState, node ast.Node) bool {
			if *state.open &&
				assignmentReplacesObject(
					ctx.Info(),
					node,
					response.object,
					ctx.ReturnAliasesArgument,
				) {
				*state.open = false
				return true
			}
			step(state, node, record)
			return true
		}
	}
	clone := func(state drainState) drainState {
		open, deferredClose := *state.open, *state.deferredClose
		return drainState{open: &open, deferredClose: &deferredClose}
	}
	changeBound := len(ctx.Graph().Blocks) * 8
	if changeBound <= 0 || changeBound > maxStateTransitionChanges {
		changeBound = maxStateTransitionChanges
	}
	open, deferredClose := true, false
	snapshot, complete := runStateTransitions(
		ctx.Graph(),
		stateTransitionModel[drainState]{
			Initial: drainState{open: &open, deferredClose: &deferredClose},
			Entry: response.entry,
			Clone: clone,
			Merge: func(existing *drainState, incoming drainState) bool {
				changed := false
				if *incoming.open && !*existing.open {
					*existing.open = true
					changed = true
				}
				if *incoming.deferredClose && !*existing.deferredClose {
					*existing.deferredClose = true
					changed = true
				}
				return changed
			},
			Transfer: transfer(false),
			MaxChanges: changeBound,
		},
	)
	if !complete {
		return false
	}
	replay := transfer(true)
	for _, block := range ctx.Graph().Blocks {
		if block == nil ||
			!block.Live ||
			block.Index < 0 ||
			int(block.Index) >= len(snapshot.entries) ||
			!snapshot.present[block.Index] {
			continue
		}
		state := clone(snapshot.entries[block.Index])
		for _, node := range block.Nodes {
			replay(state, node)
		}
	}
	return true
}

func drainOrderedCalls(node ast.Node) []*ast.CallExpr {
	calls := callsInLockNode(node)
	sort.Slice(
		calls,
		func(left, right int) bool {
			return calls[left].End() < calls[right].End()
		},
	)
	return calls
}

// responseBodyRead reports whether a node uses the response's Body other
// than to close it, or uses the response other than through a field.
func responseBodyRead(info *types.Info, node ast.Node, response types.Object) bool {
	read := false
	var stack []ast.Node
	ast.Inspect(
		node,
		func(current ast.Node) bool {
			if current == nil {
				stack = stack[:len(stack) - 1]
				return true
			}
			if literal, nested := current.(*ast.FuncLit); nested && literal != node {
				return false
			}
			stack = append(stack, current)
			identifier, ok := current.(*ast.Ident)
			if !ok || info.ObjectOf(identifier) != response || read {
				return !read
			}
			if len(stack) < 2 {
				read = true
				return false
			}
			selector, isSelector := stack[len(stack) - 2].(*ast.SelectorExpr)
			if !isSelector || selector.X != identifier {
				read = true
				return false
			}
			if selector.Sel.Name != "Body" {
				return true
			}
			if len(stack) >= 4 {
				if method, ok := stack[len(stack) - 3].(*ast.SelectorExpr);
					ok && method.X == selector && method.Sel.Name == "Close" {
					if call, ok := stack[len(stack) - 4].(*ast.CallExpr);
						ok && call.Fun == method {
						return true
					}
				}
			}
			if len(stack) >= 3 {
				if comparison, ok := stack[len(stack) - 3].(*ast.BinaryExpr);
					ok &&
						(comparison.X == selector ||
							comparison.Y == selector) {
					return true
				}
			}
			read = true
			return false
		},
	)
	return read
}

// deferredBodyClose reports whether a deferred call closes the response's
// body: Body.Close itself, or a function literal whose body calls it, as in
// defer func() { _ = response.Body.Close() }().
func deferredBodyClose(info *types.Info, call *ast.CallExpr, response types.Object) bool {
	if responseBodyCloseCall(info, call, response) {
		return true
	}
	literal, ok := ast.Unparen(call.Fun).(*ast.FuncLit)
	if !ok {
		return false
	}
	closes := false
	ast.Inspect(
		literal.Body,
		func(node ast.Node) bool {
			if inner, ok := node.(*ast.CallExpr);
				ok && responseBodyCloseCall(info, inner, response) {
				closes = true
			}
			return !closes
		},
	)
	return closes
}

// headRequest reports whether call sends a HEAD request: http.Head,
// Client.Head, or a Do whose request variable is created in body by
// http.NewRequest or NewRequestWithContext with the constant method HEAD.
func headRequest(info *types.Info, body *ast.BlockStmt, call *ast.CallExpr) bool {
	callee, _ := typeutil.Callee(info, call).(*types.Func)
	if callee == nil || callee.Pkg() == nil || callee.Pkg().Path() != netHTTPPackagePath {
		return false
	}
	if callee.Name() == "Head" {
		return true
	}
	if callee.Name() != "Do" || len(call.Args) != 1 {
		return false
	}
	request, ok := ast.Unparen(call.Args[0]).(*ast.Ident)
	if !ok {
		return false
	}
	object := info.Uses[request]
	head := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			assignment, ok := node.(*ast.AssignStmt)
			if head || !ok || len(assignment.Rhs) != 1 {
				return !head
			}
			target, ok := assignment.Lhs[0].(*ast.Ident)
			creation, isCall := ast.Unparen(assignment.Rhs[0]).(*ast.CallExpr)
			if !ok || !isCall || info.ObjectOf(target) != object {
				return true
			}
			constructor, _ := typeutil.Callee(info, creation).(*types.Func)
			method := -1
			if constructor != nil &&
				constructor.Pkg() != nil &&
				constructor.Pkg().Path() == netHTTPPackagePath {
				switch constructor.Name() {
				case "NewRequest":
					method = 0
				case "NewRequestWithContext":
					method = 1
				}
			}
			// A multi-value call as the only argument leaves no method
			// argument to read.
			if method < 0 || method >= len(creation.Args) {
				return true
			}
			value := info.Types[creation.Args[method]].Value
			head = value != nil &&
				value.Kind() == constant.String &&
				constant.StringVal(value) == "HEAD"
			return !head
		},
	)
	return head
}
