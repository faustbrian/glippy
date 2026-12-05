package rules

import (
	"fmt"
	"go/ast"
	"go/types"
	"sort"
	"strings"

	"golang.org/x/tools/go/cfg"
)

type httpResponseStatusNotCheckedRule struct{}

type httpResponseBodyNotDrainedRule struct{}

type clientResponse struct {
	identifier *ast.Ident
	object types.Object
	entry *cfg.Block
}

type clientResponseState struct {
	open *bool
	deferredClose *bool
}

// NewHTTPResponseStatusNotCheckedRule constructs the rule for response
// bodies read before the status code is looked at.
func NewHTTPResponseStatusNotCheckedRule() Rule {
	return httpResponseStatusNotCheckedRule{}
}

// NewHTTPResponseBodyNotDrainedRule constructs the rule for response bodies
// closed without being read.
func NewHTTPResponseBodyNotDrainedRule() Rule {
	return httpResponseBodyNotDrainedRule{}
}

func (httpResponseStatusNotCheckedRule) Metadata() Metadata {
	return Metadata{
		ID: "http-response-status-not-checked",
		Summary: "detects HTTP response bodies decoded or read before the status code is checked",
		Documentation: "An HTTP client call returns a response for every status the server sends, including 4xx and 5xx errors. Decoding the body without looking at StatusCode or Status first treats an error page as success: JSON decodes into zero values, or fails with a parse error that hides the server's real answer. The rule follows a response from a call that returns an *http.Response and an error, checked with a returning err != nil guard, and reports a JSON or XML decoder, io.ReadAll, bytes.Buffer.ReadFrom or io.Copy on its Body on a path where neither StatusCode nor Status has been read and the response has not been passed to another function.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireControlFlow,
		Categories: []Category{CategorySuspicious, CategoryCorrectness},
		KnownLimitations: []string{
			"Responses are tracked from any call that returns an *http.Response and an error, such as http.Client.Do or a Do method of a client interface, followed directly by a returning err != nil guard.",
			"Reading StatusCode or Status anywhere on the path counts as a check, whatever is done with it, including in a condition that only some paths evaluate. Draining the body into io.Discard is not a read. Passing the response to another function also counts, because the function may check it; decode helpers that receive only the Body are not treated as reads.",
			"A read in a deferred call, a goroutine or a nested function literal is not reported.",
			"Test files, generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Check the status before decoding",
				Incorrect: "response, err := client.Do(request)\nif err != nil { return err }\ndefer response.Body.Close()\nreturn json.NewDecoder(response.Body).Decode(&result)",
				Correct: "response, err := client.Do(request)\nif err != nil { return err }\ndefer response.Body.Close()\nif response.StatusCode != http.StatusOK { return fmt.Errorf(\"status %d\", response.StatusCode) }\nreturn json.NewDecoder(response.Body).Decode(&result)",
			},
		},
	}
}

func (httpResponseBodyNotDrainedRule) Metadata() Metadata {
	return Metadata{
		ID: "http-response-body-not-drained",
		Summary: "detects HTTP response bodies closed without being read",
		Documentation: "The HTTP transport reuses a connection only when the previous response body was read to the end before it was closed. Closing a body that was never read, typically on an early return after a bad status, makes the transport discard the connection, so under load every such request opens a new TCP and TLS connection. The rule follows a response from a call that returns an *http.Response and an error, checked with a returning err != nil guard, and reports an explicit Body.Close, or a return that runs a deferred Body.Close, on a path where the body has not been read, drained or passed to another function.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireControlFlow,
		Categories: []Category{CategoryPerformance},
		KnownLimitations: []string{
			"Any use of the Body other than Close counts as reading it, including a decoder that stops before the end and a deferred call that drains it, whatever the order of the deferred calls; only a body never touched before it is closed is reported.",
			"Passing the response to another function counts as reading the body, because the function may drain it.",
			"Paths are joined, so a deferred Close registered on one path and an unread body on another can be reported together at a return they share.",
			"It is a restriction rule because closing an unread body is correct, only slower, and an error path that runs rarely does not need the connection.",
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

func (httpResponseStatusNotCheckedRule) RunControlFlow(ctx *ControlFlowContext) ([]Finding, error) {
	responses, ok := clientResponses(ctx, "http-response-status-not-checked")
	if !ok {
		return nil, fmt.Errorf(
			"http-response-status-not-checked requires a complete control-flow context",
		)
	}
	reported := make(map[ast.Node]string)
	for _, response := range responses {
		complete := runClientResponseFlow(
			ctx,
			response,
			func(state clientResponseState, node ast.Node, record bool) {
				if !*state.open {
					return
				}
				if _, deferred := node.(*ast.DeferStmt); deferred {
					return
				}
				if _, asynchronous := node.(*ast.GoStmt); asynchronous {
					return
				}
				for _, call := range orderedCalls(node) {
					if *state.open {
						if body, sink := responseBodyConsumer(
							ctx.Info(),
							call,
						);
							body != nil &&
								responseBodyOf(
									ctx.Info(),
									body,
									response.object,
								) {
							if record {
								reported[call] = sink
							}
						}
					}
				}
				if responseStatusUsed(ctx.Info(), node, response.object) {
					*state.open = false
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
		func(sink string) Finding {
			return Finding{
				MessageKey: "http-response-status-not-checked",
				Message: fmt.Sprintf(
					"%s reads the response body before its status code is checked",
					sink,
				),
				Help: "check StatusCode before decoding, and handle error statuses separately",
			}
		},
	)
}

func (httpResponseBodyNotDrainedRule) RunControlFlow(ctx *ControlFlowContext) ([]Finding, error) {
	responses, ok := clientResponses(ctx, "http-response-body-not-drained")
	if !ok {
		return nil, fmt.Errorf(
			"http-response-body-not-drained requires a complete control-flow context",
		)
	}
	reported := make(map[ast.Node]string)
	for _, response := range responses {
		complete := runClientResponseFlow(
			ctx,
			response,
			func(state clientResponseState, node ast.Node, record bool) {
				if !*state.open {
					return
				}
				if responseBodyRead(ctx.Info(), node, response.object) {
					*state.open = false
					return
				}
				_, deferred := node.(*ast.DeferStmt)
				for _, call := range orderedCalls(node) {
					if !responseBodyCloseCall(
						ctx.Info(),
						call,
						response.object,
					) {
						continue
					}
					if deferred {
						*state.deferredClose = true
					} else if _, asynchronous := node.(*ast.GoStmt);
						!asynchronous {
						if record {
							reported[call] = "explicit"
						}
						*state.open = false
						return
					}
				}
				if deferredStatement, ok := node.(*ast.DeferStmt);
					ok &&
						responseBodyCloseCall(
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

// clientResponses validates the context and returns the responses the
// function acquires. It reports false for an incomplete context.
func clientResponses(ctx *ControlFlowContext, ruleID string) ([]clientResponse, bool) {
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
	result := make([]clientResponse, 0)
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
					clientResponse{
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

// runClientResponseFlow runs a may-flow over the graph from the response's
// entry block, then replays every reached block with record set.
func runClientResponseFlow(
	ctx *ControlFlowContext,
	response clientResponse,
	step func(clientResponseState, ast.Node, bool),
) bool {
	transfer := func(record bool) func(clientResponseState, ast.Node) bool {
		return func(state clientResponseState, node ast.Node) bool {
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
	clone := func(state clientResponseState) clientResponseState {
		open, deferredClose := *state.open, *state.deferredClose
		return clientResponseState{open: &open, deferredClose: &deferredClose}
	}
	changeBound := len(ctx.Graph().Blocks) * 8
	if changeBound <= 0 || changeBound > maxStateTransitionChanges {
		changeBound = maxStateTransitionChanges
	}
	open, deferredClose := true, false
	snapshot, complete := runStateTransitions(
		ctx.Graph(),
		stateTransitionModel[clientResponseState]{
			Initial: clientResponseState{open: &open, deferredClose: &deferredClose},
			Entry: response.entry,
			Clone: clone,
			Merge: func(
				existing *clientResponseState,
				incoming clientResponseState,
			) bool {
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

func clientResponseFindings(
	ctx *ControlFlowContext,
	reported map[ast.Node]string,
	build func(string) Finding,
) ([]Finding, error) {
	nodes := make([]ast.Node, 0, len(reported))
	for node := range reported {
		nodes = append(nodes, node)
	}
	sort.Slice(
		nodes,
		func(left, right int) bool {
			return nodes[left].Pos() < nodes[right].Pos()
		},
	)
	findings := make([]Finding, 0, len(nodes))
	for _, node := range nodes {
		range_, err := ctx.Range(node)
		if err != nil {
			return nil, err
		}
		finding := build(reported[node])
		finding.Range = range_
		findings = append(findings, finding)
	}
	return findings, nil
}

func orderedCalls(node ast.Node) []*ast.CallExpr {
	calls := callsInLockNode(node)
	sort.Slice(
		calls,
		func(left, right int) bool {
			return calls[left].End() < calls[right].End()
		},
	)
	return calls
}

// responseBodyConsumer returns the reader a call reads as a whole and the
// call's name, or nil.
func responseBodyConsumer(info *types.Info, call *ast.CallExpr) (ast.Expr, string) {
	var callee *types.Func
	switch function := ast.Unparen(call.Fun).(type) {
	case *ast.SelectorExpr:
		callee, _ = info.ObjectOf(function.Sel).(*types.Func)
	case *ast.Ident:
		callee, _ = info.ObjectOf(function).(*types.Func)
	}
	if callee == nil || callee.Pkg() == nil {
		return nil, ""
	}
	signature, _ := callee.Type().(*types.Signature)
	if signature == nil {
		return nil, ""
	}
	path, name := callee.Pkg().Path(), callee.Name()
	if signature.Recv() != nil {
		if path == "bytes" && name == "ReadFrom" && len(call.Args) == 1 {
			return call.Args[0], "bytes.Buffer.ReadFrom"
		}
		return nil, ""
	}
	switch {
	case (path == "io" || path == "io/ioutil") && name == "ReadAll" && len(call.Args) == 1:
		return call.Args[0], callee.Pkg().Name() + ".ReadAll"
	case (path == "encoding/json" || path == "encoding/xml") &&
		name == "NewDecoder" &&
		len(call.Args) == 1:
		return call.Args[0], callee.Pkg().Name() + ".NewDecoder"
	case path == "io" && (name == "Copy" || name == "CopyBuffer") && len(call.Args) >= 2:
		if destination, _ := ast.Unparen(call.Args[0]).(*ast.SelectorExpr);
			destination != nil {
			if variable, _ := info.ObjectOf(destination.Sel).(*types.Var);
				variable != nil &&
					variable.Pkg() != nil &&
					variable.Pkg().Path() == "io" &&
					variable.Name() == "Discard" {
				return nil, ""
			}
		}
		return call.Args[1], "io." + name
	}
	return nil, ""
}

// responseBodyOf reports whether an expression is the response's Body
// field.
func responseBodyOf(info *types.Info, expression ast.Expr, response types.Object) bool {
	selector, _ := ast.Unparen(expression).(*ast.SelectorExpr)
	return selector != nil &&
		selector.Sel.Name == "Body" &&
		directObject(info, selector.X) == response
}

// responseStatusUsed reports whether a node reads the response's StatusCode
// or Status, or uses the response other than through a field.
func responseStatusUsed(info *types.Info, node ast.Node, response types.Object) bool {
	used := false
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
			if !ok || info.ObjectOf(identifier) != response || used {
				return !used
			}
			if len(stack) < 2 {
				used = true
				return false
			}
			selector, isSelector := stack[len(stack) - 2].(*ast.SelectorExpr)
			if !isSelector || selector.X != identifier {
				used = true
				return false
			}
			used = selector.Sel.Name == "StatusCode" || selector.Sel.Name == "Status"
			return !used
		},
	)
	return used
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

func responsePointer(type_ types.Type) bool {
	_, pointer := types.Unalias(type_).(*types.Pointer)
	return pointer
}
