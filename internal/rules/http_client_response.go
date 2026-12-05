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

type clientResponse struct {
	object types.Object
}

// NewHTTPResponseStatusNotCheckedRule constructs the rule for response
// bodies read before the status code is looked at.
func NewHTTPResponseStatusNotCheckedRule() Rule {
	return httpResponseStatusNotCheckedRule{}
}

func (httpResponseStatusNotCheckedRule) Metadata() Metadata {
	return Metadata{
		ID: "http-response-status-not-checked",
		Summary: "detects HTTP response bodies read in a function that never checks the status code",
		Documentation: "An HTTP client call returns a response for every status the server sends, including 4xx and 5xx errors. Decoding or reading the body without ever looking at StatusCode or Status treats an error page as success: JSON decodes into zero values, or fails with a parse error that hides the server's real answer. The rule follows a response from a net/http call, or from a Do or RoundTrip method of an interface such as an injected doer, checked with a returning err != nil guard, and reports a JSON or XML decoder, io.ReadAll, bytes.Buffer.ReadFrom or io.Copy on its Body when the function never reads StatusCode or Status and never lets the response escape, before or after the read.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireControlFlow,
		Categories: []Category{CategorySuspicious, CategoryCorrectness},
		KnownLimitations: []string{
			"Responses are tracked from net/http functions and methods, such as http.Client.Do and http.Get, and from methods named Do or RoundTrip of an interface, followed directly by a returning err != nil guard. Methods of concrete wrapper types, such as a go-http-client client that turns error statuses into errors itself, are not tracked.",
			"Any read of StatusCode or Status in the function outside defer and go statements counts as a check, whether it comes before or after the body read and whatever is done with it, so code that reads the body first and checks the status afterwards is not reported. Returning the response, passing it to a function or storing it counts too, which keeps pass-through RoundTrippers quiet.",
			"Draining the body is not a read: a copy into io.Discard or ioutil.Discard, and io.ReadAll, io.Copy or io.CopyBuffer whose results are all discarded. Reads in defer and go statements are not reported.",
			"An acquisition is found only as a statement in a block followed by its guard; acquisitions in switch case, select comm clause and other non-block statement lists are not tracked.",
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

func (httpResponseStatusNotCheckedRule) RunControlFlow(ctx *ControlFlowContext) ([]Finding, error) {
	responses, ok := clientResponses(ctx)
	if !ok {
		return nil, fmt.Errorf(
			"http-response-status-not-checked requires a complete control-flow context",
		)
	}
	info := ctx.Info()
	reported := make(map[ast.Node]string)
	drains := discardedReads(ctx.Body())
	for _, response := range responses {
		if responseStatusUsedAnywhere(info, ctx.Body(), response.object) {
			continue
		}
		inspectOutsideDeferAndGo(
			ctx.Body(),
			func(node ast.Node) {
				call, _ := node.(*ast.CallExpr)
				if call == nil {
					return
				}
				if drains[call] {
					return
				}
				if body, sink := responseBodyConsumer(info, call);
					body != nil && responseBodyOf(info, body, response.object) {
					reported[call] = sink
				}
			},
		)
	}
	return clientResponseFindings(
		ctx,
		reported,
		func(sink string) Finding {
			return Finding{
				MessageKey: "http-response-status-not-checked",
				Message: fmt.Sprintf(
					"%s reads a response body whose status code is never checked",
					sink,
				),
				Help: "check StatusCode and handle error statuses before trusting the body",
			}
		},
	)
}

// inspectOutsideDeferAndGo visits every node of the body except those in
// defer and go statements.
func inspectOutsideDeferAndGo(body *ast.BlockStmt, visit func(ast.Node)) {
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch node.(type) {
			case *ast.DeferStmt, *ast.GoStmt:
				return false
			case nil:
				return true
			}
			visit(node)
			return true
		},
	)
}

// responseStatusUsedAnywhere reports whether the body, outside defer and go
// statements, reads the response's StatusCode or Status or uses the
// response other than through a field, such as returning it or passing it
// to a function.
func responseStatusUsedAnywhere(info *types.Info, body *ast.BlockStmt, response types.Object) bool {
	used := false
	var stack []ast.Node
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if used {
				return false
			}
			if node == nil {
				stack = stack[:len(stack) - 1]
				return true
			}
			switch node.(type) {
			case *ast.DeferStmt, *ast.GoStmt:
				return false
			}
			stack = append(stack, node)
			identifier, ok := node.(*ast.Ident)
			if !ok || info.Uses[identifier] != response {
				return true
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

// clientResponses validates the context and returns the responses the
// function acquires. It reports false for an incomplete context.
func clientResponses(ctx *ControlFlowContext) ([]clientResponse, bool) {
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
				if !trackedResponseCall(info, acquisition.call) {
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
				result = append(result, clientResponse{object: object})
			}
			return true
		},
	)
	return result, true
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
					(variable.Pkg().Path() == "io" ||
						variable.Pkg().Path() == "io/ioutil") &&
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

func responsePointer(type_ types.Type) bool {
	_, pointer := types.Unalias(type_).(*types.Pointer)
	return pointer
}

// trackedResponseCall reports whether a call is a net/http function or
// method, or a method named Do or RoundTrip of an interface, such as a doer
// a client is given. Methods of concrete wrapper types are not tracked,
// because a wrapper may check the status itself.
func trackedResponseCall(info *types.Info, call *ast.CallExpr) bool {
	var function *types.Func
	var receiver types.Type
	switch callee := ast.Unparen(call.Fun).(type) {
	case *ast.SelectorExpr:
		function, _ = info.ObjectOf(callee.Sel).(*types.Func)
		if selection := info.Selections[callee]; selection != nil {
			receiver = selection.Recv()
		}
	case *ast.Ident:
		function, _ = info.ObjectOf(callee).(*types.Func)
	}
	if function == nil {
		return false
	}
	if function.Pkg() != nil && function.Pkg().Path() == netHTTPPackagePath {
		return true
	}
	if receiver == nil || (function.Name() != "Do" && function.Name() != "RoundTrip") {
		return false
	}
	_, isInterface := types.Unalias(receiver).Underlying().(*types.Interface)
	return isInterface
}

// discardedReads returns calls whose results are all thrown away: an
// expression statement, or an assignment of every result to blank. For
// io.ReadAll, io.Copy and io.CopyBuffer that is the drain idiom, which
// reads the body only to let the connection be reused.
func discardedReads(body *ast.BlockStmt) map[*ast.CallExpr]bool {
	result := make(map[*ast.CallExpr]bool)
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch statement := node.(type) {
			case *ast.ExprStmt:
				if call, ok := ast.Unparen(statement.X).(*ast.CallExpr);
					ok && drainCall(call) {
					result[call] = true
				}
			case *ast.AssignStmt:
				if len(statement.Rhs) != 1 {
					return true
				}
				call, ok := ast.Unparen(statement.Rhs[0]).(*ast.CallExpr)
				if !ok || !drainCall(call) {
					return true
				}
				for _, target := range statement.Lhs {
					if identifier, ok := target.(*ast.Ident);
						!ok || identifier.Name != "_" {
						return true
					}
				}
				result[call] = true
			}
			return true
		},
	)
	return result
}

func drainCall(call *ast.CallExpr) bool {
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil {
		return false
	}
	switch selector.Sel.Name {
	case "ReadAll", "Copy", "CopyBuffer":
		return true
	}
	return false
}
