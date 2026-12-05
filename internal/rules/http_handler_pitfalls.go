package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strconv"
	"strings"

	"golang.org/x/tools/go/types/typeutil"
)

// httpMetadata describes a suspicious-preset rule for an HTTP pitfall.
func httpMetadata(
	id string,
	summary string,
	documentation string,
	interests []NodeKind,
	limitations []string,
	example Example,
) Metadata {
	metadata := securityMetadata(id, summary, documentation, interests, limitations, example)
	metadata.Categories = []Category{CategoryCorrectness, CategorySuspicious}
	return metadata
}

func httpRequestParameters(info *types.Info, fields *ast.FieldList, into map[types.Object]bool) {
	if fields == nil {
		return
	}
	for _, field := range fields.List {
		for _, name := range field.Names {
			if object := info.Defs[name];
				object != nil && isHTTPRequestType(object.Type()) {
				into[object] = true
			}
		}
	}
}

type requestContextInGoroutineRule struct{}

// NewRequestContextInGoroutineRule constructs the rule for goroutines that
// keep using a request's context after the handler returns.
func NewRequestContextInGoroutineRule() Rule {
	return requestContextInGoroutineRule{}
}

func (requestContextInGoroutineRule) Metadata() Metadata {
	return httpMetadata(
		"request-context-in-goroutine",
		"detects goroutines that use a request's context after the handler may have returned",
		"The context of an incoming *http.Request is canceled when the handler returns. A goroutine that the handler starts and does not wait for, and that uses r.Context() or a context derived from it, is canceled partway through its work as soon as the response is written, usually without any error being reported. Detach the work with context.WithoutCancel(r.Context()), which keeps the request's values but not its cancellation, and give it its own deadline, or wait for the goroutine before returning.",
		[]NodeKind{NodeFuncDecl},
		[]string{
			"The request must be a *http.Request parameter of the function declaration or of a function literal inside it; a request passed through a struct is not followed.",
			"A context derived through context.WithCancel, WithCancelCause, WithDeadline, WithDeadlineCause, WithTimeout, WithTimeoutCause, or WithValue, assigned to a local variable, is followed; context.WithoutCancel ends the chain.",
			"The handler counts as waiting when, after the go statement, it calls a Wait method, receives from a channel, ranges over a channel, or runs a select statement; whether that wait covers the goroutine is not checked.",
			"Test files are not reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Detach background work from the request",
			Incorrect: "go audit.Record(r.Context(), event)",
			Correct: "ctx := context.WithoutCancel(r.Context())\ngo audit.Record(ctx, event)",
		},
	)
}

var requestContextDerivers = map[string]bool{
	"WithCancel": true,
	"WithCancelCause": true,
	"WithDeadline": true,
	"WithDeadlineCause": true,
	"WithTimeout": true,
	"WithTimeoutCause": true,
	"WithValue": true,
}

func (requestContextInGoroutineRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	declaration, ok := node.(*ast.FuncDecl)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"request-context-in-goroutine requires a function declaration and type information",
		)
	}
	if declaration.Body == nil || isTestSourceFile(ctx) {
		return nil, nil
	}
	info := ctx.Info()
	requests := map[types.Object]bool{}
	httpRequestParameters(info, declaration.Type.Params, requests)
	ast.Inspect(
		declaration.Body,
		func(node ast.Node) bool {
			if literal, ok := node.(*ast.FuncLit); ok {
				httpRequestParameters(info, literal.Type.Params, requests)
			}
			return true
		},
	)
	if len(requests) == 0 {
		return nil, nil
	}
	derived := map[types.Object]bool{}
	isRequestContext := func(expression ast.Expr) bool {
		call, ok := ast.Unparen(expression).(*ast.CallExpr)
		if !ok {
			if identifier, ok := ast.Unparen(expression).(*ast.Ident); ok {
				return derived[info.Uses[identifier]]
			}
			return false
		}
		if selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr);
			ok && selector.Sel.Name == "Context" && len(call.Args) == 0 {
			if base, ok := ast.Unparen(selector.X).(*ast.Ident);
				ok && requests[info.Uses[base]] {
				return true
			}
		}
		return false
	}
	for changed := true; changed; {
		changed = false
		ast.Inspect(
			declaration.Body,
			func(node ast.Node) bool {
				assignment, ok := node.(*ast.AssignStmt)
				if !ok || len(assignment.Rhs) != 1 {
					return true
				}
				value := ast.Unparen(assignment.Rhs[0])
				source := isRequestContext(value)
				if call, ok := value.(*ast.CallExpr);
					ok && !source && len(call.Args) > 0 {
					function, _ := typeutil.Callee(info, call).(*types.Func)
					if function != nil &&
						function.Pkg() != nil &&
						function.Pkg().Path() == "context" &&
						requestContextDerivers[function.Name()] &&
						isRequestContext(call.Args[0]) {
						source = true
					}
				}
				if !source {
					return true
				}
				identifier, ok := ast.Unparen(assignment.Lhs[0]).(*ast.Ident)
				if !ok {
					return true
				}
				if object := info.ObjectOf(identifier);
					object != nil && !derived[object] {
					derived[object] = true
					changed = true
				}
				return true
			},
		)
	}
	findings := make([]Finding, 0)
	var failure error
	ast.Inspect(
		declaration.Body,
		func(node ast.Node) bool {
			statement, ok := node.(*ast.GoStmt)
			if !ok || failure != nil {
				return failure == nil
			}
			uses := false
			ast.Inspect(
				statement.Call,
				func(inner ast.Node) bool {
					if expression, ok := inner.(ast.Expr);
						ok && isRequestContext(expression) {
						uses = true
					}
					return !uses
				},
			)
			if !uses ||
				waitsAfter(
					info,
					enclosingFunctionBody(ctx.Syntax(), statement),
					statement.End(),
				) {
				return true
			}
			range_, err := ctx.PositionRange(
				statement.Go,
				statement.Go + token.Pos(len("go")),
			)
			if err != nil {
				failure = err
				return false
			}
			findings = append(
				findings,
				Finding{
					MessageKey: "request-context-in-goroutine",
					Message: "the goroutine uses the request's context, which is canceled when the handler returns",
					Range: range_,
					Help: "pass context.WithoutCancel(r.Context()) with its own deadline, or wait for the goroutine before returning",
				},
			)
			return true
		},
	)
	if failure != nil {
		return nil, failure
	}
	return findings, nil
}

// waitsAfter reports whether body waits for something after position: a
// Wait method call, a channel receive, a range over a channel, or a select.
func waitsAfter(info *types.Info, body *ast.BlockStmt, position token.Pos) bool {
	if body == nil {
		return false
	}
	found := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if found || node == nil {
				return false
			}
			if _, ok := node.(*ast.FuncLit); ok {
				return false
			}
			if node.Pos() < position {
				return node.End() > position
			}
			switch current := node.(type) {
			case *ast.SelectStmt:
				found = true
			case *ast.UnaryExpr:
				found = current.Op == token.ARROW
			case *ast.RangeStmt:
				if type_ := info.TypeOf(current.X); type_ != nil {
					_, found = type_.Underlying().(*types.Chan)
				}
			case *ast.CallExpr:
				if selector, ok := ast.Unparen(current.Fun).(*ast.SelectorExpr);
					ok && selector.Sel.Name == "Wait" {
					found = true
				}
			}
			return !found
		},
	)
	return found
}

type retriedRequestWithoutGetBodyRule struct{}

// NewRetriedRequestWithoutGetBodyRule constructs the rule for requests with a
// one-shot body sent again in a loop.
func NewRetriedRequestWithoutGetBodyRule() Rule {
	return retriedRequestWithoutGetBodyRule{}
}

func (retriedRequestWithoutGetBodyRule) Metadata() Metadata {
	return httpMetadata(
		"retried-request-without-getbody",
		"detects requests with a one-shot body sent again in a loop",
		"Sending an *http.Request reads its Body to the end. When the same request is sent again, as in a retry loop, the body is empty the second time unless GetBody can produce a new copy. http.NewRequest sets GetBody for *bytes.Buffer, *bytes.Reader, and *strings.Reader bodies, but not for other readers such as a file, a pipe, or an io.Reader parameter. Build the request inside the loop, set GetBody, or pass a body type that http.NewRequest can replay.",
		[]NodeKind{NodeFuncDecl},
		[]string{
			"Only (*http.Client).Do and RoundTrip of http.RoundTripper or *http.Transport called inside a for or range loop with a local request variable assigned before the loop and not inside it are checked.",
			"The request must be created in the same function with http.NewRequest or http.NewRequestWithContext; a nil body, http.NoBody, and *bytes.Buffer, *bytes.Reader, and *strings.Reader bodies are not reported, nor a request whose GetBody or Body is assigned in the function.",
			"Whether the loop actually repeats the call, for example because it returns after the first success, is not checked.",
			"Test files are not reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Build the request on every attempt",
			Incorrect: "request, _ := http.NewRequest(http.MethodPost, url, body)\nfor attempt := 0; attempt < 3; attempt++ {\n\tresponse, err = client.Do(request)\n}",
			Correct: "for attempt := 0; attempt < 3; attempt++ {\n\trequest, _ := http.NewRequest(http.MethodPost, url, bytes.NewReader(payload))\n\tresponse, err = client.Do(request)\n}",
		},
	)
}

func (retriedRequestWithoutGetBodyRule) RunTypes(
	ctx *TypesContext,
	node ast.Node,
) ([]Finding, error) {
	declaration, ok := node.(*ast.FuncDecl)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"retried-request-without-getbody requires a function declaration and type information",
		)
	}
	if declaration.Body == nil || isTestSourceFile(ctx) {
		return nil, nil
	}
	info := ctx.Info()
	findings := make([]Finding, 0)
	var failure error
	var loops []ast.Node
	var visit func(node ast.Node) bool
	visit = func(node ast.Node) bool {
		if failure != nil || node == nil {
			return false
		}
		switch current := node.(type) {
		case *ast.ForStmt, *ast.RangeStmt:
			loops = append(loops, current)
			ast.Inspect(retryLoopBody(current), visit)
			loops = loops[:len(loops) - 1]
			return false
		case *ast.CallExpr:
			if len(loops) == 0 {
				return true
			}
			request := sentRequest(info, current)
			if request == nil ||
				!oneShotRequest(info, declaration.Body, request, loops[0]) {
				return true
			}
			range_, err := ctx.Range(current)
			if err != nil {
				failure = err
				return false
			}
			findings = append(
				findings,
				Finding{
					MessageKey: "retried-request-without-getbody",
					Message: "the request is sent again in a loop, but its body can be read only once",
					Range: range_,
					Help: "build the request inside the loop, set GetBody, or use a bytes or strings reader body",
				},
			)
		}
		return true
	}
	ast.Inspect(declaration.Body, visit)
	if failure != nil {
		return nil, failure
	}
	return findings, nil
}

func retryLoopBody(loop ast.Node) *ast.BlockStmt {
	switch current := loop.(type) {
	case *ast.ForStmt:
		return current.Body
	case *ast.RangeStmt:
		return current.Body
	}
	return nil
}

// sentRequest returns the request variable a call sends, or nil.
func sentRequest(info *types.Info, call *ast.CallExpr) types.Object {
	function, _ := typeutil.Callee(info, call).(*types.Func)
	if function == nil ||
		function.Pkg() == nil ||
		function.Pkg().Path() != "net/http" ||
		len(call.Args) != 1 {
		return nil
	}
	signature, _ := function.Type().(*types.Signature)
	if signature == nil || signature.Recv() == nil {
		return nil
	}
	receiver := types.Unalias(signature.Recv().Type())
	if pointer, ok := receiver.(*types.Pointer); ok {
		receiver = types.Unalias(pointer.Elem())
	}
	named, _ := receiver.(*types.Named)
	if named == nil {
		return nil
	}
	switch named.Obj().Name() + "." + function.Name() {
	case "Client.Do", "RoundTripper.RoundTrip", "Transport.RoundTrip":
	default:
		return nil
	}
	identifier, ok := ast.Unparen(call.Args[0]).(*ast.Ident)
	if !ok {
		return nil
	}
	variable, _ := info.Uses[identifier].(*types.Var)
	return variable
}

// oneShotRequest reports whether request is created before loop with a body
// that http.NewRequest cannot replay, and is neither recreated inside the
// loop nor given a GetBody or Body anywhere in body.
func oneShotRequest(
	info *types.Info,
	body *ast.BlockStmt,
	request types.Object,
	loop ast.Node,
) bool {
	var created *ast.CallExpr
	rebuilt := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			assignment, ok := node.(*ast.AssignStmt)
			if !ok || rebuilt {
				return !rebuilt
			}
			for index, target := range assignment.Lhs {
				switch current := ast.Unparen(target).(type) {
				case *ast.Ident:
					if info.ObjectOf(current) != request {
						continue
					}
					if assignment.Pos() >= loop.Pos() &&
						assignment.End() <= loop.End() {
						rebuilt = true
						continue
					}
					if len(assignment.Rhs) == 1 {
						created, _ = ast.Unparen(
							assignment.Rhs[0],
						).(*ast.CallExpr)
					} else if index < len(assignment.Rhs) {
						created, _ = ast.Unparen(
							assignment.Rhs[index],
						).(*ast.CallExpr)
					}
				case *ast.SelectorExpr:
					if base, ok := ast.Unparen(current.X).(*ast.Ident);
						ok &&
							info.Uses[base] == request &&
							(current.Sel.Name == "GetBody" ||
								current.Sel.Name == "Body") {
						rebuilt = true
					}
				}
			}
			return !rebuilt
		},
	)
	if rebuilt || created == nil {
		return false
	}
	function, _ := typeutil.Callee(info, created).(*types.Func)
	if function == nil || function.Pkg() == nil || function.Pkg().Path() != "net/http" {
		return false
	}
	var bodyArgument ast.Expr
	switch function.Name() {
	case "NewRequest":
		if len(created.Args) == 3 {
			bodyArgument = created.Args[2]
		}
	case "NewRequestWithContext":
		if len(created.Args) == 4 {
			bodyArgument = created.Args[3]
		}
	}
	if bodyArgument == nil || info.Types[ast.Unparen(bodyArgument)].IsNil() {
		return false
	}
	if selector, ok := ast.Unparen(bodyArgument).(*ast.SelectorExpr);
		ok && selector.Sel.Name == "NoBody" {
		if object := info.Uses[selector.Sel];
			object != nil && object.Pkg() != nil && object.Pkg().Path() == "net/http" {
			return false
		}
	}
	return !isReplayableBody(info.TypeOf(bodyArgument))
}

func isReplayableBody(type_ types.Type) bool {
	pointer, ok := types.Unalias(type_).(*types.Pointer)
	if !ok {
		return false
	}
	named, _ := types.Unalias(pointer.Elem()).(*types.Named)
	if named == nil || named.Obj().Pkg() == nil {
		return false
	}
	switch named.Obj().Pkg().Path() + "." + named.Obj().Name() {
	case "bytes.Buffer", "bytes.Reader", "strings.Reader":
		return true
	}
	return false
}

type debugEndpointImportRule struct{}

// NewDebugEndpointImportRule constructs the rule for imports that register
// debug endpoints on the default mux.
func NewDebugEndpointImportRule() Rule {
	return debugEndpointImportRule{}
}

func (debugEndpointImportRule) Metadata() Metadata {
	metadata := securityMetadata(
		"debug-endpoint-import",
		"detects imports of net/http/pprof and expvar, which register debug endpoints on the default mux",
		"Importing net/http/pprof registers /debug/pprof/ handlers on http.DefaultServeMux, and importing expvar registers /debug/vars, in the packages' init functions. Any server that uses the default mux, including one started with http.ListenAndServe(addr, nil), then exposes CPU and heap profiles, goroutine stacks, command lines, and memory statistics to anyone who can reach it. The registration happens even when the program only uses pprof.Index or expvar.Handler on its own mux. Serve the debug handlers on a separate listener bound to localhost or behind authentication, and never serve http.DefaultServeMux. gosec reports the pprof import as G108.",
		[]NodeKind{NodeFile},
		[]string{
			"Every import of net/http/pprof or expvar in a non-test file is reported, because the registration on the default mux happens in init; a package that serves only its own mux needs a suppression with that reason.",
			"Test files are not reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Keep profiling off the default mux",
			Incorrect: "import _ \"net/http/pprof\"",
			Correct: "// Serve runtime/pprof data from a separate, localhost-only listener.",
		},
	)
	return metadata
}

func (debugEndpointImportRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	file, ok := node.(*ast.File)
	if !ok || ctx == nil {
		return nil, fmt.Errorf("debug-endpoint-import requires a file")
	}
	if ctx.File() != nil && strings.HasSuffix(ctx.File().Path(), "_test.go") {
		return nil, nil
	}
	findings := make([]Finding, 0)
	for _, specification := range file.Imports {
		path, err := strconv.Unquote(specification.Path.Value)
		if err != nil || path != "net/http/pprof" && path != "expvar" {
			continue
		}
		range_, err := ctx.Range(specification)
		if err != nil {
			return nil, err
		}
		endpoint := "/debug/pprof/"
		if path == "expvar" {
			endpoint = "/debug/vars"
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "debug-endpoint-import",
				Message: fmt.Sprintf(
					"importing %s registers %s on http.DefaultServeMux",
					path,
					endpoint,
				),
				Range: range_,
				Help: "serve debug handlers on a separate localhost-only listener and never serve http.DefaultServeMux",
			},
		)
	}
	return findings, nil
}
