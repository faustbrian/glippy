package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"net"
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

// handlerRequests collects the *http.Request parameters of handler
// signatures, those that also take an http.ResponseWriter.
func handlerRequests(info *types.Info, fields *ast.FieldList, into map[types.Object]bool) {
	if fields == nil {
		return
	}
	var requests []types.Object
	writer := false
	for _, field := range fields.List {
		for _, name := range field.Names {
			object := info.Defs[name]
			if object == nil {
				continue
			}
			if isHTTPRequestType(object.Type()) {
				requests = append(requests, object)
			}
			if named, ok := types.Unalias(object.Type()).(*types.Named);
				ok &&
					named.Obj().Pkg() != nil &&
					named.Obj().Pkg().Path() == "net/http" &&
					named.Obj().Name() == "ResponseWriter" {
				writer = true
			}
		}
	}
	if writer {
		for _, request := range requests {
			into[request] = true
		}
	}
}

func isContextFunction(info *types.Info, call *ast.CallExpr, name string) bool {
	function, _ := typeutil.Callee(info, call).(*types.Func)
	return function != nil &&
		function.Pkg() != nil &&
		function.Pkg().Path() == "context" &&
		function.Name() == name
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
			"A handler is a function declaration or literal whose signature takes both an http.ResponseWriter and a *http.Request; RoundTrip and client wrappers that take only a request are not handlers. Package-level handler literals are not checked.",
			"A context counts as the request's when it is r.Context() or a local variable whose every assignment derives from it through context.WithCancel, WithCancelCause, WithDeadline, WithDeadlineCause, WithTimeout, WithTimeoutCause, or WithValue; context.WithoutCancel ends the chain.",
			"Among the go call's arguments only context.Context values count, so go work(r) is not reported; inside a function literal, reading a value with ctx.Value is not reported. A helper that starts its own goroutine with the request's context is not followed.",
			"The handler counts as waiting when, after the go statement, the function that contains it calls a Wait method, receives from a channel, ranges over a channel, or runs a select, or when anywhere in that function a defer calls Wait or runs a literal that waits. Waits inside helper functions are not followed, and whether a wait covers this goroutine is not checked.",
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
	handlerRequests(info, declaration.Type.Params, requests)
	ast.Inspect(
		declaration.Body,
		func(node ast.Node) bool {
			if literal, ok := node.(*ast.FuncLit); ok {
				handlerRequests(info, literal.Type.Params, requests)
			}
			return true
		},
	)
	if len(requests) == 0 {
		return nil, nil
	}
	derived := requestDerivedContexts(info, declaration.Body, requests)
	isRequestContext := func(expression ast.Expr) bool {
		switch current := ast.Unparen(expression).(type) {
		case *ast.Ident:
			return derived[info.Uses[current]]
		case *ast.CallExpr:
			selector, ok := ast.Unparen(current.Fun).(*ast.SelectorExpr)
			if !ok || selector.Sel.Name != "Context" || len(current.Args) != 0 {
				return false
			}
			base, ok := ast.Unparen(selector.X).(*ast.Ident)
			return ok && requests[info.Uses[base]]
		}
		return false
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
			if !goUsesRequestContext(info, statement.Call, isRequestContext) {
				return true
			}
			body := enclosingFunctionBody(ctx.Syntax(), statement)
			if waitsAfter(info, body, statement.End()) || defersWait(info, body) {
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

// requestDerivedContexts returns the local variables whose every assignment
// is r.Context() or a cancelable derivation of a request context.
func requestDerivedContexts(
	info *types.Info,
	body *ast.BlockStmt,
	requests map[types.Object]bool,
) map[types.Object]bool {
	derived := map[types.Object]bool{}
	excluded := map[types.Object]bool{}
	isSource := func(value ast.Expr) bool {
		call, ok := ast.Unparen(value).(*ast.CallExpr)
		if !ok {
			if identifier, ok := ast.Unparen(value).(*ast.Ident); ok {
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
		function, _ := typeutil.Callee(info, call).(*types.Func)
		if function == nil ||
			function.Pkg() == nil ||
			function.Pkg().Path() != "context" ||
			!requestContextDerivers[function.Name()] ||
			len(call.Args) == 0 {
			return false
		}
		first := ast.Unparen(call.Args[0])
		if identifier, ok := first.(*ast.Ident); ok {
			return derived[info.Uses[identifier]]
		}
		if inner, ok := first.(*ast.CallExpr); ok {
			if selector, ok := ast.Unparen(inner.Fun).(*ast.SelectorExpr);
				ok && selector.Sel.Name == "Context" {
				if base, ok := ast.Unparen(selector.X).(*ast.Ident);
					ok && requests[info.Uses[base]] {
					return true
				}
			}
		}
		return false
	}
	for changed := true; changed; {
		changed = false
		assigned := map[types.Object]bool{}
		all := map[types.Object]bool{}
		ast.Inspect(
			body,
			func(node ast.Node) bool {
				assignment, ok := node.(*ast.AssignStmt)
				if !ok {
					return true
				}
				for index, target := range assignment.Lhs {
					identifier, ok := ast.Unparen(target).(*ast.Ident)
					if !ok {
						continue
					}
					object := info.ObjectOf(identifier)
					if object == nil || !isContextType(object.Type()) {
						continue
					}
					source := false
					if len(assignment.Rhs) == len(assignment.Lhs) {
						source = isSource(assignment.Rhs[index])
					} else if len(assignment.Rhs) == 1 && index == 0 {
						source = isSource(assignment.Rhs[0])
					}
					if _, seen := assigned[object]; !seen {
						all[object] = true
					}
					assigned[object] = true
					all[object] = all[object] && source
				}
				return true
			},
		)
		for object, every := range all {
			if every && !derived[object] && !excluded[object] {
				derived[object] = true
				changed = true
			}
			if !every && derived[object] {
				delete(derived, object)
				excluded[object] = true
				changed = true
			}
		}
	}
	return derived
}

// goUsesRequestContext reports whether a go statement's call passes a
// request context as a context.Context argument, or its function literal
// uses one for anything other than reading a value.
func goUsesRequestContext(
	info *types.Info,
	call *ast.CallExpr,
	isRequestContext func(ast.Expr) bool,
) bool {
	for _, argument := range call.Args {
		if isContextType(info.TypeOf(argument)) &&
			containsRequestContext(info, argument, isRequestContext) {
			return true
		}
	}
	literal, ok := ast.Unparen(call.Fun).(*ast.FuncLit)
	if !ok {
		return false
	}
	return containsRequestContext(info, literal.Body, isRequestContext)
}

func containsRequestContext(
	info *types.Info,
	root ast.Node,
	isRequestContext func(ast.Expr) bool,
) bool {
	found := false
	ast.Inspect(
		root,
		func(node ast.Node) bool {
			if found {
				return false
			}
			switch current := node.(type) {
			case *ast.CallExpr:
				if isContextFunction(info, current, "WithoutCancel") {
					return false
				}
				if selector, ok := ast.Unparen(current.Fun).(*ast.SelectorExpr);
					ok &&
						selector.Sel.Name == "Value" &&
						isRequestContext(selector.X) {
					for _, argument := range current.Args {
						if containsRequestContext(
							info,
							argument,
							isRequestContext,
						) {
							found = true
						}
					}
					return false
				}
				if isRequestContext(current) {
					found = true
				}
			case *ast.Ident:
				if isRequestContext(current) {
					found = true
				}
			}
			return !found
		},
	)
	return found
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
			found = isWait(info, node)
			return !found
		},
	)
	return found
}

func isWait(info *types.Info, node ast.Node) bool {
	switch current := node.(type) {
	case *ast.SelectStmt:
		return true
	case *ast.UnaryExpr:
		return current.Op == token.ARROW
	case *ast.RangeStmt:
		if type_ := info.TypeOf(current.X); type_ != nil {
			_, channel := type_.Underlying().(*types.Chan)
			return channel
		}
	case *ast.CallExpr:
		selector, ok := ast.Unparen(current.Fun).(*ast.SelectorExpr)
		return ok && selector.Sel.Name == "Wait"
	}
	return false
}

// defersWait reports whether body defers a Wait call, or a function literal
// that waits.
func defersWait(info *types.Info, body *ast.BlockStmt) bool {
	if body == nil {
		return false
	}
	found := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			statement, ok := node.(*ast.DeferStmt)
			if found || !ok {
				return !found
			}
			if isWait(info, statement.Call) {
				found = true
				return false
			}
			if literal, ok := ast.Unparen(statement.Call.Fun).(*ast.FuncLit); ok {
				ast.Inspect(
					literal.Body,
					func(inner ast.Node) bool {
						if inner != nil && isWait(info, inner) {
							found = true
						}
						return !found
					},
				)
			}
			return !found
		},
	)
	return found
}

type retriedRequestBodyReusedRule struct{}

// NewRetriedRequestBodyReusedRule constructs the rule for requests with a
// body sent again in a loop.
func NewRetriedRequestBodyReusedRule() Rule {
	return retriedRequestBodyReusedRule{}
}

func (retriedRequestBodyReusedRule) Metadata() Metadata {
	return httpMetadata(
		"retried-request-body-reused",
		"detects requests with a body sent again in a loop without resetting the body",
		"Sending an *http.Request reads its Body to the end and closes it. When the same request value is sent again, as in a retry loop, the second send reads the already-drained body: the server receives an empty or truncated body, or the send fails. This holds for every body type, bytes and strings readers included: Client.Do calls GetBody only to follow redirects, never for a new Do. Build the request inside the loop, or reset the body before each send with request.Body, err = request.GetBody().",
		[]NodeKind{NodeFuncDecl},
		[]string{
			"Only (*http.Client).Do and RoundTrip of http.RoundTripper or *http.Transport called inside a for or range loop are checked, for a local request variable last assigned before the loop. A request derived with WithContext or Clone counts as the request it came from.",
			"The request's last assignment before the loop must be http.NewRequest or http.NewRequestWithContext with a body other than nil or http.NoBody; a request built by a helper or passed as a parameter is not followed.",
			"A send is not reported when the loop rebuilds the request, or assigns its Body before the send, as in request.Body, err = request.GetBody().",
			"Whether the loop actually repeats the send, for example because it returns after the first success, is not checked.",
			"Test files are not reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Build the request on every attempt",
			Incorrect: "request, _ := http.NewRequest(http.MethodPost, url, bytes.NewReader(payload))\nfor attempt := 0; attempt < 3; attempt++ {\n\tresponse, err = client.Do(request)\n}",
			Correct: "for attempt := 0; attempt < 3; attempt++ {\n\trequest, _ := http.NewRequest(http.MethodPost, url, bytes.NewReader(payload))\n\tresponse, err = client.Do(request)\n}",
		},
	)
}

func (retriedRequestBodyReusedRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	declaration, ok := node.(*ast.FuncDecl)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"retried-request-body-reused requires a function declaration and type information",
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
				!reusedRequestBody(
					info,
					declaration.Body,
					request,
					loops[0],
					current,
				) {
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
					MessageKey: "retried-request-body-reused",
					Message: "the request is sent again in a loop, but its body was drained by the first send",
					Range: range_,
					Help: "build the request inside the loop, or reset the body with request.GetBody before each send",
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

// lastAssignmentBefore returns the value of the last single assignment to
// object in body that starts before position, and whether one sits inside
// [from, to).
func lastAssignmentBefore(
	info *types.Info,
	body *ast.BlockStmt,
	object types.Object,
	position token.Pos,
) ast.Expr {
	var value ast.Expr
	var at token.Pos
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			assignment, ok := node.(*ast.AssignStmt)
			if !ok || assignment.Pos() >= position {
				return true
			}
			for index, target := range assignment.Lhs {
				identifier, ok := ast.Unparen(target).(*ast.Ident)
				if !ok ||
					info.ObjectOf(identifier) != object ||
					assignment.Pos() < at {
					continue
				}
				at = assignment.Pos()
				switch {
				case len(assignment.Rhs) == len(assignment.Lhs):
					value = assignment.Rhs[index]
				case len(assignment.Rhs) == 1:
					value = assignment.Rhs[0]
				default:
					value = nil
				}
			}
			return true
		},
	)
	return value
}

// reusedRequestBody reports whether request, sent by send inside loop, is
// created before the loop with a body and is neither rebuilt nor given a
// new Body inside the loop before the send. WithContext and Clone are
// followed to the request they copy.
func reusedRequestBody(
	info *types.Info,
	body *ast.BlockStmt,
	request types.Object,
	loop ast.Node,
	send *ast.CallExpr,
) bool {
	objects := []types.Object{request}
	current := request
	var created *ast.CallExpr
	for range 8 {
		value := lastAssignmentBefore(info, body, current, loop.Pos())
		call, ok := ast.Unparen(value).(*ast.CallExpr)
		if !ok {
			return false
		}
		selector, isSelector := ast.Unparen(call.Fun).(*ast.SelectorExpr)
		if isSelector &&
			(selector.Sel.Name == "WithContext" || selector.Sel.Name == "Clone") &&
			isHTTPRequestType(info.TypeOf(selector.X)) {
			base, ok := ast.Unparen(selector.X).(*ast.Ident)
			if !ok {
				return false
			}
			current = info.Uses[base]
			objects = append(objects, current)
			continue
		}
		created = call
		break
	}
	if created == nil {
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
	reset := false
	ast.Inspect(
		retryLoopBody(loop),
		func(node ast.Node) bool {
			assignment, ok := node.(*ast.AssignStmt)
			if reset || !ok || assignment.Pos() >= send.Pos() {
				return !reset
			}
			for _, target := range assignment.Lhs {
				switch target := ast.Unparen(target).(type) {
				case *ast.Ident:
					for _, object := range objects {
						if info.ObjectOf(target) == object {
							reset = true
						}
					}
				case *ast.SelectorExpr:
					base, ok := ast.Unparen(target.X).(*ast.Ident)
					if !ok || target.Sel.Name != "Body" {
						continue
					}
					for _, object := range objects {
						if info.Uses[base] == object {
							reset = true
						}
					}
				}
			}
			return !reset
		},
	)
	return !reset
}

// importsDebugEndpoints returns the debug package a package imports, or "".
func importsDebugEndpoints(pkg *types.Package) string {
	if pkg == nil {
		return ""
	}
	for _, imported := range pkg.Imports() {
		switch imported.Path() {
		case "net/http/pprof", "expvar":
			return imported.Path()
		}
	}
	return ""
}

type debugEndpointImportRule struct{}

// NewDebugEndpointImportRule constructs the restriction rule for imports
// that register debug endpoints on the default mux.
func NewDebugEndpointImportRule() Rule {
	return debugEndpointImportRule{}
}

func (debugEndpointImportRule) Metadata() Metadata {
	metadata := securityMetadata(
		"debug-endpoint-import",
		"detects imports of net/http/pprof and expvar, which register debug endpoints on the default mux",
		"Importing net/http/pprof registers /debug/pprof/ handlers on http.DefaultServeMux, and importing expvar registers /debug/vars, in the packages' init functions. Any server that serves the default mux then exposes CPU and heap profiles, goroutine stacks, command lines, and memory statistics. This restriction rule reports every import so that a codebase can keep the debug handlers in one reviewed package; the suspicious rule debug-endpoint-exposed reports the case where the same package serves the default mux on a reachable address. gosec reports the pprof import as G108.",
		[]NodeKind{NodeFile},
		[]string{
			"Every import of net/http/pprof or expvar in a non-test file is reported, blank or named, because the registration happens in init whether or not the program uses the default mux.",
			"Test files are not reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Keep profiling off the default mux",
			Incorrect: "import _ \"net/http/pprof\"",
			Correct: "// Serve runtime/pprof data from a separate, localhost-only listener.",
		},
	)
	metadata.Presets = []Preset{PresetRestriction}
	return metadata
}

func (debugEndpointImportRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	file, ok := node.(*ast.File)
	if !ok || ctx == nil {
		return nil, fmt.Errorf("debug-endpoint-import requires a file")
	}
	if isTestSourceFile(ctx) {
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
		findings = append(
			findings,
			Finding{
				MessageKey: "debug-endpoint-import",
				Message: fmt.Sprintf(
					"importing %s registers %s on http.DefaultServeMux",
					path,
					debugEndpoint(path),
				),
				Range: range_,
				Help: "serve debug handlers on a separate localhost-only listener and never serve http.DefaultServeMux",
			},
		)
	}
	return findings, nil
}

func debugEndpoint(path string) string {
	if path == "expvar" {
		return "/debug/vars"
	}
	return "/debug/pprof/"
}

type debugEndpointExposedRule struct{}

// NewDebugEndpointExposedRule constructs the rule for packages that import
// debug endpoints and serve the default mux on a reachable address.
func NewDebugEndpointExposedRule() Rule {
	return debugEndpointExposedRule{}
}

func (debugEndpointExposedRule) Metadata() Metadata {
	return securityMetadata(
		"debug-endpoint-exposed",
		"detects packages that import net/http/pprof or expvar and serve the default mux on a reachable address",
		"Importing net/http/pprof or expvar registers debug handlers on http.DefaultServeMux. When the same package serves that mux, with a nil handler or http.DefaultServeMux, on an address that is not a loopback address, anyone who can reach the port can read CPU and heap profiles, goroutine stacks, command lines, and memory statistics, and can make the process spend CPU on profiling. Serve the default mux only on localhost, as the net/http/pprof documentation shows, or register the debug handlers on a separate mux behind authentication.",
		[]NodeKind{NodeCallExpr, NodeCompositeLit},
		[]string{
			"http.ListenAndServe, ListenAndServeTLS, Serve, and ServeTLS with a nil handler or http.DefaultServeMux, and an http.Server literal whose Handler is nil, omitted, or http.DefaultServeMux, are checked, in a package that imports net/http/pprof or expvar in any file.",
			"An address counts as loopback only when it is a constant whose host is localhost or a loopback IP; an empty host such as :6060 listens on every interface and is reported, and so is an address read at run time. Serve and ServeTLS take a listener whose address is not followed, so they are always reported.",
			"The default mux served from another package than the one that imports the debug package is not seen.",
			"Test files are not reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Serve the default mux only on localhost",
			Incorrect: "import _ \"net/http/pprof\"\n\ngo http.ListenAndServe(\":6060\", nil)",
			Correct: "import _ \"net/http/pprof\"\n\ngo http.ListenAndServe(\"localhost:6060\", nil)",
		},
	)
}

func (debugEndpointExposedRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil || node == nil {
		return nil, fmt.Errorf(
			"debug-endpoint-exposed requires a call or composite literal and type information",
		)
	}
	if isTestSourceFile(ctx) {
		return nil, nil
	}
	debug := importsDebugEndpoints(ctx.Package())
	if debug == "" {
		return nil, nil
	}
	info := ctx.Info()
	var at ast.Node
	switch current := node.(type) {
	case *ast.CallExpr:
		function, _ := typeutil.Callee(info, current).(*types.Func)
		if function == nil || function.Pkg() == nil || function.Pkg().Path() != "net/http" {
			return nil, nil
		}
		signature, _ := function.Type().(*types.Signature)
		if signature == nil || signature.Recv() != nil {
			return nil, nil
		}
		switch function.Name() {
		case "ListenAndServe":
			if len(current.Args) == 2 &&
				servesDefaultMux(info, current.Args[1]) &&
				!loopbackAddress(info, current.Args[0]) {
				at = current
			}
		case "ListenAndServeTLS":
			if len(current.Args) == 4 &&
				servesDefaultMux(info, current.Args[3]) &&
				!loopbackAddress(info, current.Args[0]) {
				at = current
			}
		case "Serve", "ServeTLS":
			if len(current.Args) >= 2 && servesDefaultMux(info, current.Args[1]) {
				at = current
			}
		}
	case *ast.CompositeLit:
		named, _ := types.Unalias(info.TypeOf(current)).(*types.Named)
		if named == nil ||
			named.Obj().Pkg() == nil ||
			named.Obj().Pkg().Path() != "net/http" ||
			named.Obj().Name() != "Server" {
			return nil, nil
		}
		var handler, address ast.Expr
		for _, element := range current.Elts {
			pair, ok := element.(*ast.KeyValueExpr)
			if !ok {
				return nil, nil
			}
			if key, ok := pair.Key.(*ast.Ident); ok {
				switch key.Name {
				case "Handler":
					handler = pair.Value
				case "Addr":
					address = pair.Value
				}
			}
		}
		if (handler == nil || servesDefaultMux(info, handler)) &&
			(address == nil || !loopbackAddress(info, address)) {
			at = current
		}
	default:
		return nil, fmt.Errorf("debug-endpoint-exposed does not handle %T", node)
	}
	if at == nil {
		return nil, nil
	}
	range_, err := ctx.Range(at)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "debug-endpoint-exposed",
			Message: fmt.Sprintf(
				"the default mux, which serves %s from the imported %s, is served on an address other hosts can reach",
				debugEndpoint(debug),
				debug,
			),
			Range: range_,
			Help: "serve the default mux only on localhost, or put the debug handlers on a separate mux behind authentication",
		},
	}, nil
}

func servesDefaultMux(info *types.Info, handler ast.Expr) bool {
	if info.Types[ast.Unparen(handler)].IsNil() {
		return true
	}
	selector, ok := ast.Unparen(handler).(*ast.SelectorExpr)
	if !ok || selector.Sel.Name != "DefaultServeMux" {
		return false
	}
	object := info.Uses[selector.Sel]
	return object != nil && object.Pkg() != nil && object.Pkg().Path() == "net/http"
}

// loopbackAddress reports whether address is a constant host:port whose
// host is localhost or a loopback IP.
func loopbackAddress(info *types.Info, address ast.Expr) bool {
	value := info.Types[ast.Unparen(address)].Value
	if value == nil || value.Kind() != constant.String {
		return false
	}
	host, _, err := net.SplitHostPort(constant.StringVal(value))
	if err != nil {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
