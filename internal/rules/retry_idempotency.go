package rules

import (
	"go/ast"
	"go/constant"
	"go/types"
	"net/http"
	"strings"
)

const (
	nonIdempotentRetryID = "non-idempotent-retry"
	idempotencyKeyPerAttemptID = "idempotency-key-per-attempt"
)

type nonIdempotentRetryRule struct{}

type idempotencyKeyPerAttemptRule struct{}

// NewNonIdempotentRetryRule constructs the rule for retried POST and PATCH
// requests without an idempotency key.
func NewNonIdempotentRetryRule() Rule {
	return nonIdempotentRetryRule{}
}

// NewIdempotencyKeyPerAttemptRule constructs the rule for idempotency keys
// generated again on every retry attempt.
func NewIdempotencyKeyPerAttemptRule() Rule {
	return idempotencyKeyPerAttemptRule{}
}

func (nonIdempotentRetryRule) Metadata() Metadata {
	return Metadata{
		ID: nonIdempotentRetryID,
		Summary: "detects retried POST and PATCH requests without an idempotency key",
		Documentation: "POST and PATCH are not idempotent: when an attempt times out after the server applied it, retrying it applies it again, such as a second booking or a second charge. The rule reports a retry loop whose retried call is http.Post, http.PostForm, the Client methods of the same names, or a call that takes a request built by http.NewRequest or http.NewRequestWithContext with the POST or PATCH method, when the function never sets a header whose name contains Idempotency-Key.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness},
		KnownLimitations: []string{
			retryLoopShapeLimitation,
			"The method is read only from a constant argument of http.NewRequest or http.NewRequestWithContext assigned in the same function to a local passed to the retried call, or from a Post or PostForm call; requests built in helpers, by client libraries or with a variable method are not followed. PUT and DELETE are idempotent by HTTP semantics and are not reported.",
			"Any Set or Add call on an http.Header, or assignment to one of its keys, with a constant name containing idempotency in any case, anywhere in the function, counts as a key. A key set in a helper is not seen.",
			"A server that deduplicates by a business identifier in the body, such as an order or shipment reference, makes a keyless retry safe; that is why this is a restriction rule.",
			"Test files, generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Send one idempotency key with every attempt",
				Incorrect: "for attempt := 0; attempt < 3; attempt++ {\n\trequest, _ := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))\n\tif _, err = client.Do(request); err == nil {\n\t\treturn nil\n\t}\n}",
				Correct: "key := uuid.NewString()\nfor attempt := 0; attempt < 3; attempt++ {\n\trequest, _ := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))\n\trequest.Header.Set(\"Idempotency-Key\", key)\n\tif _, err = client.Do(request); err == nil {\n\t\treturn nil\n\t}\n}",
			},
		},
	}
}

func (idempotencyKeyPerAttemptRule) Metadata() Metadata {
	return Metadata{
		ID: idempotencyKeyPerAttemptID,
		Summary: "detects idempotency keys generated again on every retry attempt",
		Documentation: "An idempotency key lets the server recognize a retry of a request it already applied. A key generated inside the retry loop, from a UUID, a random source or the clock, is new on every attempt, so the server sees each retry as a new request and a timeout followed by a retry still applies it twice. The rule reports a header whose name contains Idempotency-Key, set inside a retry loop to a value generated in the same iteration.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			retryLoopShapeLimitation,
			"A header is an http.Header Set or Add call, or an assignment to one of its keys, with a constant name containing idempotency in any case. Keys passed to client libraries as arguments are not checked.",
			"A value is generated when it calls a function or method whose name contains uuid, ulid, nanoid or random, anything in a package whose path contains uuid or ulid, crypto/rand, math/rand or math/rand/v2, or time.Now, directly or through a local declared in the loop body. A local declared before the loop and assigned in it is not followed.",
			"Test files, generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Create the key once, before the loop",
				Incorrect: "for attempt := 0; attempt < 3; attempt++ {\n\trequest.Header.Set(\"Idempotency-Key\", uuid.NewString())\n\tif _, err = client.Do(request); err == nil {\n\t\treturn nil\n\t}\n}",
				Correct: "request.Header.Set(\"Idempotency-Key\", uuid.NewString())\nfor attempt := 0; attempt < 3; attempt++ {\n\tif _, err = client.Do(request); err == nil {\n\t\treturn nil\n\t}\n}",
			},
		},
	}
}

func (nonIdempotentRetryRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	return runRetryLoopRule(
		ctx,
		node,
		nonIdempotentRetryID,
		func(info *types.Info, body *ast.BlockStmt, retry retryLoop) retryReport {
			method := retriedRequestMethod(info, body, retry.call)
			if method == "" || setsIdempotencyHeader(info, body) {
				return retryReport{}
			}
			return retryReport{
				message: types.ExprString(retry.call.Fun) +
					" retries a " +
					method +
					" request without an idempotency key, so a retry after a timeout can apply it twice",
				help: "create an idempotency key once before the loop and send it with every attempt",
			}
		},
	)
}

func (idempotencyKeyPerAttemptRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	return runRetryLoopRule(
		ctx,
		node,
		idempotencyKeyPerAttemptID,
		func(info *types.Info, _ *ast.BlockStmt, retry retryLoop) retryReport {
			header := freshIdempotencyHeader(info, retry.loop.Body)
			if header == nil {
				return retryReport{}
			}
			return retryReport{
				message: "the idempotency key is generated again on every attempt, so the server sees each retry of " +
					types.ExprString(retry.call.Fun) +
					" as a new request",
				help: "create the idempotency key once before the loop",
				node: header,
			}
		},
	)
}

// retriedRequestMethod returns POST or PATCH when the retried call sends a
// request with that method, or an empty string.
func retriedRequestMethod(info *types.Info, body *ast.BlockStmt, call *ast.CallExpr) string {
	if function := staticCalleeFunc(info, call);
		function != nil &&
			function.Pkg() != nil &&
			function.Pkg().Path() == netHTTPPackagePath &&
			(function.Name() == "Post" || function.Name() == "PostForm") {
		return http.MethodPost
	}
	assignments := localAssignments(info, body)
	for _, argument := range call.Args {
		identifier, _ := ast.Unparen(argument).(*ast.Ident)
		if identifier == nil {
			continue
		}
		for _, value := range assignments[info.ObjectOf(identifier)] {
			if method := newRequestMethod(info, value); method != "" {
				return method
			}
		}
	}
	return ""
}

// newRequestMethod returns POST or PATCH for a call to http.NewRequest or
// http.NewRequestWithContext with that constant method.
func newRequestMethod(info *types.Info, value ast.Expr) string {
	call, _ := ast.Unparen(value).(*ast.CallExpr)
	if call == nil {
		return ""
	}
	function := staticCalleeFunc(info, call)
	if function == nil || function.Pkg() == nil || function.Pkg().Path() != netHTTPPackagePath {
		return ""
	}
	index := 0
	switch function.Name() {
	case "NewRequest":
	case "NewRequestWithContext":
		index = 1
	default:
		return ""
	}
	method := info.Types[call.Args[index]].Value
	if method == nil || method.Kind() != constant.String {
		return ""
	}
	switch text := constant.StringVal(method); text {
	case http.MethodPost, http.MethodPatch:
		return text
	}
	return ""
}

// setsIdempotencyHeader reports whether the function sets an idempotency
// header anywhere.
func setsIdempotencyHeader(info *types.Info, body *ast.BlockStmt) bool {
	found := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			_, value := idempotencyHeader(info, node)
			found = found || value != nil
			return !found
		},
	)
	return found
}

// freshIdempotencyHeader returns the first idempotency header set in the
// loop body, outside function literals, to a value generated in the same
// iteration.
func freshIdempotencyHeader(info *types.Info, body *ast.BlockStmt) ast.Node {
	declared := make(map[types.Object][]ast.Expr)
	for object, values := range localAssignments(info, body) {
		if object.Pos() >= body.Pos() && object.Pos() < body.End() {
			declared[object] = values
		}
	}
	var found ast.Node
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if _, isLiteral := node.(*ast.FuncLit); isLiteral || found != nil {
				return false
			}
			header, value := idempotencyHeader(info, node)
			if value != nil && generatedValue(info, value, declared, 3) {
				found = header
			}
			return found == nil
		},
	)
	return found
}

// idempotencyHeader returns a header Set or Add call, or a header key
// assignment, whose constant name contains idempotency, with its value.
func idempotencyHeader(info *types.Info, node ast.Node) (ast.Node, ast.Expr) {
	switch node := node.(type) {
	case *ast.CallExpr:
		selector, _ := ast.Unparen(node.Fun).(*ast.SelectorExpr)
		if selector == nil ||
			selector.Sel.Name != "Set" && selector.Sel.Name != "Add" ||
			len(node.Args) != 2 ||
			!httpHeader(info.TypeOf(selector.X)) ||
			!idempotencyName(info, node.Args[0]) {
			return nil, nil
		}
		return node, node.Args[1]
	case *ast.AssignStmt:
		for index, target := range node.Lhs {
			key, _ := ast.Unparen(target).(*ast.IndexExpr)
			if key != nil &&
				len(node.Lhs) == len(node.Rhs) &&
				httpHeader(info.TypeOf(key.X)) &&
				idempotencyName(info, key.Index) {
				return node, node.Rhs[index]
			}
		}
	}
	return nil, nil
}

func httpHeader(type_ types.Type) bool {
	named, _ := types.Unalias(type_).(*types.Named)
	return named != nil &&
		named.Obj().Pkg() != nil &&
		named.Obj().Pkg().Path() == netHTTPPackagePath &&
		named.Obj().Name() == "Header"
}

func idempotencyName(info *types.Info, name ast.Expr) bool {
	value := info.Types[name].Value
	return value != nil &&
		value.Kind() == constant.String &&
		strings.Contains(strings.ToLower(constant.StringVal(value)), "idempotency")
}

// generatedValue reports whether an expression calls a generator, directly
// or through a local declared in the loop body.
func generatedValue(
	info *types.Info,
	expression ast.Expr,
	declared map[types.Object][]ast.Expr,
	depth int,
) bool {
	if expression == nil || depth == 0 {
		return false
	}
	found := false
	ast.Inspect(
		expression,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.CallExpr:
				found = found || generatorCall(info, node)
			case *ast.Ident:
				for _, value := range declared[info.Uses[node]] {
					found = found ||
						generatedValue(info, value, declared, depth - 1)
				}
			}
			return !found
		},
	)
	return found
}

// generatorCall reports a call that produces a new unique or random value.
func generatorCall(info *types.Info, call *ast.CallExpr) bool {
	var name string
	switch callee := ast.Unparen(call.Fun).(type) {
	case *ast.Ident:
		name = callee.Name
	case *ast.SelectorExpr:
		name = callee.Sel.Name
	}
	lower := strings.ToLower(name)
	for _, word := range []string{"uuid", "ulid", "nanoid", "random"} {
		if strings.Contains(lower, word) {
			return true
		}
	}
	function := staticCalleeFunc(info, call)
	if function == nil || function.Pkg() == nil {
		return false
	}
	path := function.Pkg().Path()
	switch path {
	case "crypto/rand", "math/rand", "math/rand/v2":
		return true
	case "time":
		return function.Name() == "Now"
	}
	return strings.Contains(path, "uuid") || strings.Contains(path, "ulid")
}
