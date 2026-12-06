package rules

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"net/http"
	"slices"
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
		Documentation: "POST and PATCH are not idempotent: when an attempt times out after the server applied it, retrying it applies it again, such as a second booking or a second charge. The rule reports a retry loop whose retried call is http.Post, http.PostForm, the Client methods of the same names, or a call that takes a request built by http.NewRequest or http.NewRequestWithContext with the POST or PATCH method, when the function never sets a header whose name contains both idempotency and key, such as Idempotency-Key.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness},
		KnownLimitations: []string{
			retryLoopShapeLimitation,
			"A range over an integer, such as for range 3, is not checked by this rule.",
			"The method is read only from a constant argument of http.NewRequest or http.NewRequestWithContext assigned in the same function to a local passed to the retried call, or from a Post or PostForm call; requests built in helpers, by client libraries or with a variable method are not followed. PUT and DELETE are idempotent by HTTP semantics and are not reported.",
			"Any Set or Add call on an http.Header, assignment to one of its keys, or http.Header literal entry, with a constant name containing both idempotency and key in any case, anywhere in the function, counts as a key. A key set in a helper, or under a name built at run time such as http.CanonicalHeaderKey(name), is not seen.",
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
		Documentation: "An idempotency key lets the server recognize a retry of a request it already applied. A key generated inside the retry loop, from a UUID, a random source or the clock, is new on every attempt, so the server sees each retry as a new request and a timeout followed by a retry still applies it twice. The rule reports a header whose name contains both idempotency and key, such as Idempotency-Key, set inside a retry loop to a value generated in the same iteration.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			retryLoopShapeLimitation,
			"A range over an integer, such as for range 3, is not checked by this rule.",
			"A header is an http.Header Set or Add call, an assignment to one of its keys, or an http.Header literal entry, with a constant name containing both idempotency and key in any case. Only headers set on every iteration count: directly in the loop body or in plain blocks, not under an if, switch, select or inner loop, and not in function literals. Keys passed to client libraries as arguments are not checked.",
			"A value is generated when it is a UUID, ULID or nanoid constructor call such as uuid.New, uuid.NewString, ulid.Make or gonanoid.New, any package-level function of crypto/rand, math/rand or math/rand/v2, time.Now, or a function or method whose name starts with New or Generate and contains uuid, ulid, nanoid or random, passed on through transparent wrappers only: a method on its result such as .String(), a conversion, a concatenation, a composite literal, a formatting or encoding call from fmt, strconv, strings, encoding/hex or encoding/base64, or a local declared in the loop body and assigned unconditionally there. A generated value passed to any other call, such as cmp.Or(existing, uuid.NewString()) or keys.LoadOrStore(id, uuid.NewString()), or created in a function literal, is not counted, because it may not be used.",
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
			// Ranges over integers are checked only for backoff.
			if retry.ranged || method == "" || setsIdempotencyHeader(info, body) {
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
			// Ranges over integers are checked only for backoff.
			if retry.ranged || header == nil {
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
	assignments := retryAssignments(info, body)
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

// freshIdempotencyHeader returns the first idempotency header that every
// iteration of the loop sets to a value generated in that iteration. Only
// statements that run on every iteration count: those directly in the loop
// body or in plain blocks, not under an if, switch, select or inner loop,
// and not in function literals. A local declared in the body counts as
// generated only when an unconditional assignment generates it.
func freshIdempotencyHeader(info *types.Info, body *ast.BlockStmt) ast.Node {
	statements := unconditionalStatements(body.List)
	declared := make(map[types.Object][]ast.Expr)
	for _, statement := range statements {
		for object, values := range
			retryAssignments(info, &ast.BlockStmt{List: []ast.Stmt{statement}}) {
			if object.Pos() >= body.Pos() && object.Pos() < body.End() {
				declared[object] = append(declared[object], values...)
			}
		}
	}
	for _, statement := range statements {
		var found ast.Node
		ast.Inspect(
			statement,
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
		if found != nil {
			return found
		}
	}
	return nil
}

// unconditionalStatements returns the simple statements of a list that run
// whenever the list runs, entering plain and labeled blocks only.
func unconditionalStatements(list []ast.Stmt) []ast.Stmt {
	result := make([]ast.Stmt, 0, len(list))
	for _, statement := range list {
		for {
			labeled, isLabeled := statement.(*ast.LabeledStmt)
			if !isLabeled {
				break
			}
			statement = labeled.Stmt
		}
		switch statement := statement.(type) {
		case *ast.BlockStmt:
			result = append(result, unconditionalStatements(statement.List)...)
		case *ast.IfStmt,
			*ast.SwitchStmt,
			*ast.TypeSwitchStmt,
			*ast.SelectStmt,
			*ast.ForStmt,
			*ast.RangeStmt:
		default:
			result = append(result, statement)
		}
	}
	return result
}

// idempotencyHeader returns a header Set or Add call, a header key
// assignment, or an http.Header literal entry, whose constant name names an
// idempotency key, with its value.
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
	case *ast.CompositeLit:
		if !httpHeader(info.TypeOf(node)) {
			return nil, nil
		}
		for _, element := range node.Elts {
			// An http.Header literal is a map literal, so every element is
			// a key-value pair.
			entry := element.(*ast.KeyValueExpr)
			if idempotencyName(info, entry.Key) {
				return entry, entry.Value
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

// idempotencyName reports a constant header name that contains both
// idempotency and key, such as Idempotency-Key or X-Idempotency-Key.
func idempotencyName(info *types.Info, name ast.Expr) bool {
	value := info.Types[name].Value
	if value == nil || value.Kind() != constant.String {
		return false
	}
	lower := strings.ToLower(constant.StringVal(value))
	return strings.Contains(lower, "idempotency") && strings.Contains(lower, "key")
}

// generatedValue reports whether an expression is a generated value passed
// on unchanged in meaning: a generator call, a method called on a generated
// value such as uuid.New().String(), a conversion, a concatenation, a
// composite literal holding one, a formatting or encoding call from fmt,
// strconv, strings, encoding/hex or encoding/base64 applied to one, or a
// local declared in the loop body from one. A generated value passed to any
// other call, such as cmp.Or(existing, uuid.NewString()) or
// keys.LoadOrStore(id, uuid.NewString()), may not be used, so it does not
// count.
func generatedValue(
	info *types.Info,
	expression ast.Expr,
	declared map[types.Object][]ast.Expr,
	depth int,
) bool {
	if expression == nil || depth == 0 {
		return false
	}
	switch value := ast.Unparen(expression).(type) {
	case *ast.CallExpr:
		if generatorCall(info, value) {
			return true
		}
		if info.Types[value.Fun].IsType() || encodingCall(info, value) {
			for _, argument := range value.Args {
				if generatedValue(info, argument, declared, depth) {
					return true
				}
			}
			return false
		}
		if selector, isSelector := ast.Unparen(value.Fun).(*ast.SelectorExpr); isSelector {
			if selection := info.Selections[selector];
				selection != nil && selection.Kind() == types.MethodVal {
				return generatedValue(info, selector.X, declared, depth)
			}
		}
	case *ast.BinaryExpr:
		return value.Op == token.ADD &&
			(generatedValue(info, value.X, declared, depth) ||
				generatedValue(info, value.Y, declared, depth))
	case *ast.CompositeLit:
		for _, element := range value.Elts {
			if generatedValue(info, element, declared, depth) {
				return true
			}
		}
	case *ast.Ident:
		for _, assigned := range declared[info.Uses[value]] {
			if generatedValue(info, assigned, declared, depth - 1) {
				return true
			}
		}
	}
	return false
}

// encodingCall reports a package-level function of fmt, strconv, strings,
// encoding/hex or encoding/base64, or a method of an encoding/base64
// encoding, that only formats or encodes its arguments.
func encodingCall(info *types.Info, call *ast.CallExpr) bool {
	function := staticCalleeFunc(info, call)
	if function == nil || function.Pkg() == nil {
		return false
	}
	switch function.Pkg().Path() {
	case "fmt", "strconv", "strings", "encoding/hex", "encoding/base64":
		return true
	}
	return false
}

// generatorConstructors names the package-level functions that create a new
// unique value, by a word in the last element of their package path, such
// as github.com/google/uuid or github.com/matoous/go-nanoid/v2.
var generatorConstructors = map[string][]string{
	"uuid": {"New", "NewString", "NewRandom", "NewUUID", "NewV1", "NewV4", "NewV6", "NewV7"},
	"ulid": {"Make", "New", "MustNew"},
	"nanoid": {"New", "Generate", "Must", "MustGenerate"},
}

// generatorCall reports a call that produces a new unique or random value:
// a UUID, ULID or nanoid constructor, a package-level function of
// crypto/rand, math/rand or math/rand/v2, time.Now, or a function or method
// named New or Generate followed by uuid, ulid, nanoid or random. Methods of
// an existing identifier, such as uuid.UUID.String, do not generate.
func generatorCall(info *types.Info, call *ast.CallExpr) bool {
	function := staticCalleeFunc(info, call)
	if function == nil || function.Pkg() == nil {
		return false
	}
	lower := strings.ToLower(function.Name())
	if strings.HasPrefix(lower, "new") || strings.HasPrefix(lower, "generate") {
		for _, word := range []string{"uuid", "ulid", "nanoid", "random"} {
			if strings.Contains(lower, word) {
				return true
			}
		}
	}
	if function.Signature().Recv() != nil {
		return false
	}
	path := function.Pkg().Path()
	switch path {
	case "crypto/rand", "math/rand", "math/rand/v2":
		return true
	case "time":
		return function.Name() == "Now"
	}
	element := path[strings.LastIndex(path, "/") + 1:]
	if majorVersion(element) {
		// A major-version suffix such as gofrs/uuid/v5.
		trimmed := path[:strings.LastIndex(path, "/")]
		element = trimmed[strings.LastIndex(trimmed, "/") + 1:]
	}
	for library, names := range generatorConstructors {
		if strings.Contains(element, library) && slices.Contains(names, function.Name()) {
			return true
		}
	}
	return false
}

// majorVersion reports a module major-version path element such as v2.
func majorVersion(element string) bool {
	if len(element) < 2 || element[0] != 'v' {
		return false
	}
	for _, digit := range element[1:] {
		if digit < '0' || digit > '9' {
			return false
		}
	}
	return true
}
