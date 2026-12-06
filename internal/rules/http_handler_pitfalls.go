package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"net"
	"slices"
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
			"Only (*http.Client).Do and RoundTrip of http.RoundTripper or *http.Transport called inside a for or range loop are checked, for a local request variable. A request derived with WithContext or Clone, assigned or passed inline, counts as the request it came from; both copies share its Body.",
			"The request must be created by http.NewRequest or http.NewRequestWithContext with a body other than nil or http.NoBody; a request built by a helper or passed as a parameter is not followed.",
			"Each enclosing loop is checked from the innermost outwards, and a send is reported when one of them neither creates the request nor resets its body. A loop resets the body when, anywhere inside it, before or after the send, it rebuilds the sent request, or a request it derives from inside that loop, or assigns its Body, from a body built inside the loop: a GetBody call, or a call such as bytes.NewReader(payload) none of whose arguments is a reader from outside the loop. Rebuilding the request around a reader created outside the loop is reported, since that reader is drained after the first send, unless the loop rewinds that reader with Seek and it has no Close method, so the transport does not close it.",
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
					loops,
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

// sentRequest returns the request variable a call sends, or nil. A
// request derived inline with WithContext or Clone counts as the request it
// copies.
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
	argument := ast.Unparen(call.Args[0])
	if base := derivedRequestBase(info, argument); base != nil {
		argument = base
	}
	identifier, ok := argument.(*ast.Ident)
	if !ok {
		return nil
	}
	variable, _ := info.Uses[identifier].(*types.Var)
	return variable
}

// derivedRequestBase returns X of a call X.WithContext(...) or
// X.Clone(...) on an *http.Request, or nil. Both copies share X's Body.
func derivedRequestBase(info *types.Info, expression ast.Expr) ast.Expr {
	call, ok := ast.Unparen(expression).(*ast.CallExpr)
	if !ok {
		return nil
	}
	selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok ||
		selector.Sel.Name != "WithContext" && selector.Sel.Name != "Clone" ||
		!isHTTPRequestType(info.TypeOf(selector.X)) {
		return nil
	}
	return ast.Unparen(selector.X)
}

// lastAssignmentBefore returns the value of the last assignment to object
// in body that ends before position, and that assignment's position, so a
// use inside an assignment's own right-hand side sees the one before it.
func lastAssignmentBefore(
	info *types.Info,
	body *ast.BlockStmt,
	object types.Object,
	position token.Pos,
) (ast.Expr, token.Pos) {
	var value ast.Expr
	var at token.Pos
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			assignment, ok := node.(*ast.AssignStmt)
			if !ok || assignment.End() > position {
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
	return value, at
}

// requestBody returns the body argument of http.NewRequest or
// NewRequestWithContext, or nil for another call.
func requestBody(info *types.Info, call *ast.CallExpr) ast.Expr {
	function, _ := typeutil.Callee(info, call).(*types.Func)
	if function == nil || function.Pkg() == nil || function.Pkg().Path() != "net/http" {
		return nil
	}
	switch function.Name() {
	case "NewRequest":
		if len(call.Args) == 3 {
			return call.Args[2]
		}
	case "NewRequestWithContext":
		if len(call.Args) == 4 {
			return call.Args[3]
		}
	}
	return nil
}

// withinNode reports whether position lies inside node.
func withinNode(node ast.Node, position token.Pos) bool {
	return node.Pos() <= position && position < node.End()
}

// reusedRequestBody reports whether request, sent by send inside loops, has
// a body that some enclosing loop, checked from the innermost outwards,
// sends again without a reset. The request is followed through WithContext
// and Clone to the http.NewRequest call that created it, with a body other
// than nil or http.NoBody. A loop resets the body when, anywhere inside it,
// the sent request, or a request it is derived from inside that loop, is
// rebuilt or given a new Body from a body built inside the loop.
func reusedRequestBody(
	info *types.Info,
	body *ast.BlockStmt,
	request types.Object,
	loops []ast.Node,
	send *ast.CallExpr,
) bool {
	objects := []types.Object{request}
	derivedAt := []token.Pos{}
	current := request
	var created *ast.CallExpr
	var createdAt token.Pos
	for range 8 {
		value, at := lastAssignmentBefore(info, body, current, send.Pos())
		if base, ok := derivedRequestBase(info, value).(*ast.Ident); ok {
			current = info.Uses[base]
			objects = append(objects, current)
			derivedAt = append(derivedAt, at)
			continue
		}
		created, _ = ast.Unparen(value).(*ast.CallExpr)
		createdAt = at
		break
	}
	if created == nil {
		return false
	}
	bodyArgument := requestBody(info, created)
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
	for index := len(loops) - 1; index >= 0; index-- {
		loop := loops[index]
		reset := false
		if withinNode(loop, createdAt) {
			reset = freshRequestBody(info, body, bodyArgument, loop)
		}
		reset = reset || rewoundInLoop(info, bodyArgument, loop)
		eligible := len(objects)
		for link, at := range derivedAt {
			if !withinNode(loop, at) {
				eligible = link + 1
				break
			}
		}
		ast.Inspect(
			retryLoopBody(loop),
			func(node ast.Node) bool {
				assignment, ok := node.(*ast.AssignStmt)
				if reset || !ok {
					return !reset
				}
				reset = resetsRequestBody(
					info,
					body,
					assignment,
					objects[:eligible],
					loop,
				)
				return !reset
			},
		)
		if !reset {
			return true
		}
	}
	return false
}

// resetsRequestBody reports whether an assignment inside loop rebuilds one
// of objects with http.NewRequest, or assigns its Body, from a body built
// inside the loop.
func resetsRequestBody(
	info *types.Info,
	body *ast.BlockStmt,
	assignment *ast.AssignStmt,
	objects []types.Object,
	loop ast.Node,
) bool {
	for index, target := range assignment.Lhs {
		var value ast.Expr
		switch {
		case len(assignment.Rhs) == len(assignment.Lhs):
			value = assignment.Rhs[index]
		case len(assignment.Rhs) == 1:
			value = assignment.Rhs[0]
		}
		switch target := ast.Unparen(target).(type) {
		case *ast.Ident:
			if !slices.Contains(objects, info.ObjectOf(target)) {
				continue
			}
			call, ok := ast.Unparen(value).(*ast.CallExpr)
			if !ok {
				continue
			}
			if rebuilt := requestBody(info, call);
				rebuilt != nil && freshRequestBody(info, body, rebuilt, loop) {
				return true
			}
		case *ast.SelectorExpr:
			base, ok := ast.Unparen(target.X).(*ast.Ident)
			if ok &&
				target.Sel.Name == "Body" &&
				slices.Contains(objects, info.Uses[base]) &&
				freshRequestBody(info, body, value, loop) {
				return true
			}
		}
	}
	return false
}

// freshRequestBody reports whether a body expression is built anew inside
// loop: a GetBody call, nil or http.NoBody, or a call none of whose
// arguments is a reader that is not itself fresh, or a variable whose last
// assignment before the expression sits inside loop and is fresh. Each
// step reaches an earlier assignment or a subexpression, so it ends.
func freshRequestBody(
	info *types.Info,
	body *ast.BlockStmt,
	expression ast.Expr,
	loop ast.Node,
) bool {
	expression = ast.Unparen(expression)
	if info.Types[expression].IsNil() {
		return true
	}
	switch current := expression.(type) {
	case *ast.CallExpr:
		if selector, ok := ast.Unparen(current.Fun).(*ast.SelectorExpr);
			ok && selector.Sel.Name == "GetBody" {
			return true
		}
		for _, argument := range current.Args {
			if isReader(info.TypeOf(argument)) &&
				!freshRequestBody(info, body, argument, loop) {
				return false
			}
		}
		return true
	case *ast.Ident:
		object := info.Uses[current]
		if object == nil {
			return false
		}
		if rewoundInLoop(info, current, loop) {
			return true
		}
		value, at := lastAssignmentBefore(info, body, object, current.Pos())
		return value != nil &&
			withinNode(loop, at) &&
			freshRequestBody(info, body, value, loop)
	case *ast.SelectorExpr:
		object := info.Uses[current.Sel]
		return object != nil &&
			object.Pkg() != nil &&
			object.Pkg().Path() == "net/http" &&
			object.Name() == "NoBody"
	}
	return false
}

// rewoundInLoop reports whether a body variable that has no Close method,
// so the transport does not close it, is rewound with Seek inside loop,
// which makes it readable again for the next send.
func rewoundInLoop(info *types.Info, expression ast.Expr, loop ast.Node) bool {
	identifier, ok := ast.Unparen(expression).(*ast.Ident)
	if !ok || info.Uses[identifier] == nil {
		return false
	}
	object := info.Uses[identifier]
	if closer, _, _ := types.LookupFieldOrMethod(object.Type(), true, nil, "Close");
		closer != nil {
		return false
	}
	rewound := false
	ast.Inspect(
		loop,
		func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok || rewound {
				return !rewound
			}
			selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
			if !ok || selector.Sel.Name != "Seek" {
				return true
			}
			base, ok := ast.Unparen(selector.X).(*ast.Ident)
			rewound = ok && info.Uses[base] == object
			return !rewound
		},
	)
	return rewound
}

// isReader reports whether a value of type_ has a Read method.
func isReader(type_ types.Type) bool {
	object, _, _ := types.LookupFieldOrMethod(type_, true, nil, "Read")
	_, ok := object.(*types.Func)
	return ok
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
			"http.ListenAndServe, ListenAndServeTLS, Serve, and ServeTLS with a nil handler or http.DefaultServeMux, and an http.Server literal whose Handler is nil or http.DefaultServeMux, or omitted and not set later in the file through the variable or field chain holding the literal, are checked; a server whose only serving calls are Serve or ServeTLS on a loopback listener is not reported, since its Addr is unused,, in a package that imports net/http/pprof or expvar in any file.",
			"An address counts as loopback when its host is localhost or a loopback IP and is a constant: a constant address, a concatenation whose leading constant operands spell such a host and a colon, as in \"localhost:\"+port or debugHost+\":\"+port, fmt.Sprintf with a constant format starting so, net.JoinHostPort with such a constant host or a local assigned it once, or a local assigned exactly once from one of these. An empty host such as :6060 listens on every interface and is reported, and so is a host read at run time. Serve and ServeTLS count as loopback only for a listener assigned exactly once from net.Listen with such an address; any other listener is reported.",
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
	file := ctx.Syntax()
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
				!loopbackAddress(info, file, current.Args[0], 0) {
				at = current
			}
		case "ListenAndServeTLS":
			if len(current.Args) == 4 &&
				servesDefaultMux(info, current.Args[3]) &&
				!loopbackAddress(info, file, current.Args[0], 0) {
				at = current
			}
		case "Serve", "ServeTLS":
			if len(current.Args) >= 2 &&
				servesDefaultMux(info, current.Args[1]) &&
				!loopbackListener(info, file, current.Args[0]) {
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
		holder := serverHolder(info, file, current)
		if (handler == nil && !handlerAssignedLater(info, file, current, holder) ||
			handler != nil && servesDefaultMux(info, handler)) &&
			(address == nil || !loopbackAddress(info, file, address, 0)) &&
			!servedOnlyOnLoopback(info, file, current, holder) {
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

// loopbackAddress reports whether address names a loopback host: a
// constant host:port whose host is localhost or a loopback IP, a
// concatenation whose leading constant is such a host and a colon, a
// fmt.Sprintf whose constant format starts so, net.JoinHostPort with such a
// constant host, or a local assigned exactly once from one of these.
func loopbackAddress(info *types.Info, file *ast.File, address ast.Expr, depth int) bool {
	address = ast.Unparen(address)
	if value := info.Types[address].Value; value != nil {
		host, _, err := net.SplitHostPort(constant.StringVal(value))
		return err == nil && loopbackHost(host)
	}
	switch current := address.(type) {
	case *ast.Ident:
		value := singleLocalAssignment(info, file, info.Uses[current])
		return value != nil && depth < 4 && loopbackAddress(info, file, value, depth + 1)
	case *ast.BinaryExpr:
		var leading strings.Builder
		for _, operand := range concatenationOperands(current) {
			value := info.Types[ast.Unparen(operand)].Value
			if value == nil {
				break
			}
			leading.WriteString(constant.StringVal(value))
		}
		return loopbackHostPrefix(leading.String(), "")
	case *ast.CallExpr:
		function, _ := typeutil.Callee(info, current).(*types.Func)
		if function == nil || function.Pkg() == nil || len(current.Args) == 0 {
			return false
		}
		switch function.Pkg().Path() + "." + function.Name() {
		case "fmt.Sprintf":
			value := info.Types[ast.Unparen(current.Args[0])].Value
			return value != nil && loopbackHostPrefix(constant.StringVal(value), "%")
		case "net.JoinHostPort":
			host := ast.Unparen(current.Args[0])
			if identifier, ok := host.(*ast.Ident);
				ok && info.Types[host].Value == nil {
				host = ast.Unparen(
					singleLocalAssignment(info, file, info.Uses[identifier]),
				)
			}
			value := info.Types[host].Value
			return value != nil && loopbackHost(constant.StringVal(value))
		}
	}
	return false
}

// loopbackHostPrefix reports whether text, up to the first occurrence of
// stop when stop is not empty, is a loopback host followed by a colon, such
// as "localhost:" or "[::1]:".
func loopbackHostPrefix(text string, stop string) bool {
	if stop != "" {
		text, _, _ = strings.Cut(text, stop)
	}
	host, found := strings.CutSuffix(text, ":")
	if !found {
		return false
	}
	return loopbackHost(strings.TrimSuffix(strings.TrimPrefix(host, "["), "]"))
}

func loopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// loopbackListener reports whether listener is a local assigned exactly
// once from net.Listen with a loopback address.
func loopbackListener(info *types.Info, file *ast.File, listener ast.Expr) bool {
	identifier, ok := ast.Unparen(listener).(*ast.Ident)
	if !ok {
		return false
	}
	call, ok := ast.Unparen(
		singleLocalAssignment(info, file, info.Uses[identifier]),
	).(*ast.CallExpr)
	if !ok {
		return false
	}
	function, _ := typeutil.Callee(info, call).(*types.Func)
	return function != nil &&
		function.Pkg() != nil &&
		function.Pkg().Path() == "net" &&
		function.Name() == "Listen" &&
		len(call.Args) == 2 &&
		loopbackAddress(info, file, call.Args[1], 0)
}

// singleLocalAssignment returns the value of a local variable's only assignment
// in file, counting its declaration, or nil when it has none or several.
// The value of a multi-value assignment is its single right-hand call.
func singleLocalAssignment(info *types.Info, file *ast.File, object types.Object) ast.Expr {
	variable, ok := object.(*types.Var)
	if !ok || variable.Parent() == nil || variable.Parent() == variable.Pkg().Scope() {
		return nil
	}
	var value ast.Expr
	count := 0
	record := func(names []ast.Expr, values []ast.Expr) {
		for index, name := range names {
			identifier, ok := ast.Unparen(name).(*ast.Ident)
			if !ok || info.ObjectOf(identifier) != object {
				continue
			}
			count++
			value = nil
			switch {
			case len(values) == len(names):
				value = values[index]
			case len(values) == 1:
				value = values[0]
			}
		}
	}
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			switch current := node.(type) {
			case *ast.AssignStmt:
				record(current.Lhs, current.Rhs)
			case *ast.ValueSpec:
				names := make([]ast.Expr, len(current.Names))
				for index, name := range current.Names {
					names[index] = name
				}
				record(names, current.Values)
			case *ast.UnaryExpr:
				if current.Op == token.AND {
					record([]ast.Expr{current.X}, nil)
				}
			}
			return true
		},
	)
	if count != 1 {
		return nil
	}
	return value
}

// serverHolder returns the key of the local variable or field chain that
// an http.Server literal, or its address, is assigned to, or "".
func serverHolder(info *types.Info, file *ast.File, literal *ast.CompositeLit) string {
	holder := ""
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			switch current := node.(type) {
			case *ast.AssignStmt:
				for index, value := range current.Rhs {
					if index < len(current.Lhs) &&
						holdsLiteral(value, literal) {
						holder = holderKey(info, current.Lhs[index])
					}
				}
			case *ast.ValueSpec:
				for index, value := range current.Values {
					if index < len(current.Names) &&
						holdsLiteral(value, literal) {
						holder = holderKey(info, current.Names[index])
					}
				}
			}
			return holder == ""
		},
	)
	return holder
}

// holderKey names a variable, or a field chain rooted at one, by object
// identity, or returns "" for any other expression.
func holderKey(info *types.Info, expression ast.Expr) string {
	switch current := ast.Unparen(expression).(type) {
	case *ast.Ident:
		if object := info.ObjectOf(current); object != nil {
			return fmt.Sprintf("%p", object)
		}
	case *ast.SelectorExpr:
		selection := info.Selections[current]
		if base := holderKey(info, current.X);
			base != "" && selection != nil && selection.Kind() == types.FieldVal {
			return base + "." + current.Sel.Name
		}
	}
	return ""
}

// handlerAssignedLater reports whether the holder of an http.Server literal
// without a Handler later gets a Handler other than the default mux, as in
// server.Handler = router or s.server.Handler = router.
func handlerAssignedLater(
	info *types.Info,
	file *ast.File,
	literal *ast.CompositeLit,
	holder string,
) bool {
	if holder == "" {
		return false
	}
	assigned := false
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			assignment, ok := node.(*ast.AssignStmt)
			if !ok || assigned || assignment.Pos() < literal.End() {
				return !assigned
			}
			for index, target := range assignment.Lhs {
				selector, ok := ast.Unparen(target).(*ast.SelectorExpr)
				if ok &&
					selector.Sel.Name == "Handler" &&
					len(assignment.Rhs) == len(assignment.Lhs) &&
					holderKey(info, selector.X) == holder &&
					!servesDefaultMux(info, assignment.Rhs[index]) {
					assigned = true
				}
			}
			return !assigned
		},
	)
	return assigned
}

// servedOnlyOnLoopback reports whether every serving method called on an
// http.Server literal, directly or through its holder, is Serve or ServeTLS
// on a loopback listener, so the server's Addr is never used.
func servedOnlyOnLoopback(
	info *types.Info,
	file *ast.File,
	literal *ast.CompositeLit,
	holder string,
) bool {
	served, loopback := 0, 0
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
			if !ok ||
				!holdsLiteral(selector.X, literal) &&
					(holder == "" || holderKey(info, selector.X) != holder) {
				return true
			}
			switch selector.Sel.Name {
			case "ListenAndServe", "ListenAndServeTLS":
				served++
			case "Serve", "ServeTLS":
				served++
				if len(call.Args) > 0 &&
					loopbackListener(info, file, call.Args[0]) {
					loopback++
				}
			}
			return true
		},
	)
	return served > 0 && served == loopback
}

// holdsLiteral reports whether value is literal or &literal.
func holdsLiteral(value ast.Expr, literal *ast.CompositeLit) bool {
	value = ast.Unparen(value)
	if unary, ok := value.(*ast.UnaryExpr); ok && unary.Op == token.AND {
		value = ast.Unparen(unary.X)
	}
	return value == literal
}
