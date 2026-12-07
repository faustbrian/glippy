package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"net/http"
	"regexp"
	"strings"

	"golang.org/x/tools/go/ast/astutil"
	"golang.org/x/tools/go/types/typeutil"
)

// functionBody returns the body and type of a function declaration or
// literal, or nil for a declaration without a body.
func functionBody(node ast.Node) (*ast.BlockStmt, *ast.FuncType) {
	switch node := node.(type) {
	case *ast.FuncDecl:
		return node.Body, node.Type
	case *ast.FuncLit:
		return node.Body, node.Type
	}
	return nil, nil
}

// headerMethodCall describes a call of Set or Add on an http.Header with a
// constant key.
type headerMethodCall struct {
	call *ast.CallExpr
	header ast.Expr
	key string
}

// headerKeyCall returns the http.Header receiver and canonical constant key
// of a call of http.Header's Set or Add method.
func headerKeyCall(info *types.Info, call *ast.CallExpr) (headerMethodCall, bool) {
	selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok || len(call.Args) != 2 || selector.Sel.Name != "Set" && selector.Sel.Name != "Add" {
		return headerMethodCall{}, false
	}
	function, _ := typeutil.Callee(info, call).(*types.Func)
	if function == nil {
		return headerMethodCall{}, false
	}
	signature := function.Type().(*types.Signature)
	if signature.Recv() == nil ||
		!isNamedReceiver(signature.Recv().Type(), "net/http", "Header") {
		return headerMethodCall{}, false
	}
	key, ok := constantString(info, call.Args[0])
	if !ok {
		return headerMethodCall{}, false
	}
	return headerMethodCall{call, selector.X, http.CanonicalHeaderKey(key)}, true
}

type conflictingFramingHeadersRule struct{}

// NewConflictingFramingHeadersRule constructs the restriction rule for
// responses that set both Transfer-Encoding and Content-Length.
func NewConflictingFramingHeadersRule() Rule {
	return conflictingFramingHeadersRule{}
}

func (conflictingFramingHeadersRule) Metadata() Metadata {
	metadata := securityMetadata(
		"conflicting-framing-headers",
		"detects handlers that set both Transfer-Encoding and Content-Length on one response",
		"A message with both Transfer-Encoding and Content-Length has two lengths, and a proxy and a server that pick different ones split the stream differently, which is how request smuggling works (RFC 9112 section 6.3). net/http removes Content-Length from such a response and logs \"WriteHeader called with both Transfer-Encoding and a Content-Length\", so the header the handler meant to send is dropped. This restriction rule reports the second of the two Header().Set or Header().Add calls with those constant keys on the same ResponseWriter in one function, as gosec does with G113.",
		[]NodeKind{NodeFuncDecl, NodeFuncLit},
		[]string{
			"Only Set and Add calls with constant keys on writer.Header() for the same ResponseWriter variable in one function body are compared; headers set through a stored http.Header or a helper are not.",
			"Test files are not reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Send one framing header",
			Incorrect: "w.Header().Set(\"Transfer-Encoding\", \"chunked\")\nw.Header().Set(\"Content-Length\", size)",
			Correct: "w.Header().Set(\"Content-Length\", size)",
		},
	)
	metadata.Presets = []Preset{PresetRestriction}
	return metadata
}

func (conflictingFramingHeadersRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	body, _ := functionBody(node)
	if ctx == nil || ctx.Info() == nil || node == nil {
		return nil, fmt.Errorf(
			"conflicting-framing-headers requires a function and type information",
		)
	}
	if body == nil || isTestSourceFile(ctx) {
		return nil, nil
	}
	info := ctx.Info()
	seen := make(map[types.Object]map[string]bool)
	var reported []*ast.CallExpr
	inspectOwnBody(
		body,
		func(node ast.Node) {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return
			}
			header, ok := headerKeyCall(info, call)
			if !ok ||
				header.key != "Transfer-Encoding" &&
					header.key != "Content-Length" {
				return
			}
			writer := responseWriterOfHeader(info, header.header)
			if writer == nil {
				return
			}
			keys := seen[writer]
			if keys == nil {
				keys = make(map[string]bool)
				seen[writer] = keys
			}
			other := "Content-Length"
			if header.key == "Content-Length" {
				other = "Transfer-Encoding"
			}
			if keys[other] && !keys[header.key] {
				reported = append(reported, call)
			}
			keys[header.key] = true
		},
	)
	findings := make([]Finding, 0, len(reported))
	for _, call := range reported {
		range_, err := ctx.Range(call)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "conflicting-framing-headers",
				Message: "the response sets both Transfer-Encoding and Content-Length, so net/http drops Content-Length and proxies may disagree on the length",
				Range: range_,
				Help: "set only one framing header; let net/http choose chunked encoding when the length is unknown",
			},
		)
	}
	return findings, nil
}

// responseWriterOfHeader returns the variable writer in writer.Header() when
// expression is that call on an http.ResponseWriter.
func responseWriterOfHeader(info *types.Info, expression ast.Expr) types.Object {
	call, ok := ast.Unparen(expression).(*ast.CallExpr)
	if !ok || len(call.Args) != 0 {
		return nil
	}
	selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok || selector.Sel.Name != "Header" {
		return nil
	}
	identifier, ok := ast.Unparen(selector.X).(*ast.Ident)
	if !ok || !isNamedReceiver(info.TypeOf(identifier), "net/http", "ResponseWriter") {
		return nil
	}
	return info.Uses[identifier]
}

// sensitiveRedirectHeaders are the request headers net/http drops when a
// redirect leaves the original domain.
var sensitiveRedirectHeaders = map[string]bool{
	"Authorization": true,
	"Proxy-Authorization": true,
	"Cookie": true,
	"Www-Authenticate": true,
	"Cookie2": true,
	"Proxy-Authenticate": true,
}

type redirectHeaderPropagationRule struct{}

// NewRedirectHeaderPropagationRule constructs the rule for redirect policies
// that copy credentials onto a redirected request.
func NewRedirectHeaderPropagationRule() Rule {
	return redirectHeaderPropagationRule{}
}

func (redirectHeaderPropagationRule) Metadata() Metadata {
	return securityMetadata(
		"redirect-header-propagation",
		"detects redirect policies that copy credentials onto the redirected request",
		"When a redirect leads to another domain, http.Client drops Authorization, Cookie, and the other credential headers from the new request, because the new host must not receive them. A CheckRedirect function that copies the original request's Header onto the new one, or sets one of those headers again, sends the credentials to whatever host the redirect names, which an attacker who controls a redirect chooses. This rule reports, in a function that takes an *http.Request and a []*http.Request as CheckRedirect does, an assignment to the request's Header field, other than nil, an empty http.Header, or make(http.Header), which strip the headers, and a Header Set or Add of Authorization, Proxy-Authorization, Cookie, Cookie2, WWW-Authenticate, or Proxy-Authenticate with a constant key, as gosec does with G119.",
		[]NodeKind{NodeFuncDecl, NodeFuncLit},
		[]string{
			"Only the first *http.Request parameter of a function that also takes a []*http.Request is checked, and only direct assignments and Set or Add calls on its Header with a constant key.",
			"A policy that checks the new host before copying the headers is still reported; suppress with that reason.",
			"Test files are not reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Leave the credential headers to net/http",
			Incorrect: "client.CheckRedirect = func(req *http.Request, via []*http.Request) error {\n\treq.Header = via[0].Header.Clone()\n\treturn nil\n}",
			Correct: "client.CheckRedirect = func(req *http.Request, via []*http.Request) error {\n\tif len(via) >= 10 {\n\t\treturn errors.New(\"too many redirects\")\n\t}\n\treturn nil\n}",
		},
	)
}

func (redirectHeaderPropagationRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	body, signature := functionBody(node)
	if ctx == nil || ctx.Info() == nil || node == nil {
		return nil, fmt.Errorf(
			"redirect-header-propagation requires a function and type information",
		)
	}
	if body == nil || isTestSourceFile(ctx) {
		return nil, nil
	}
	info := ctx.Info()
	request := redirectRequestParameter(info, signature)
	if request == nil {
		return nil, nil
	}
	var reported []ast.Node
	inspectOwnBody(
		body,
		func(node ast.Node) {
			switch node := node.(type) {
			case *ast.AssignStmt:
				for index, target := range node.Lhs {
					if isRequestHeaderField(info, target, request) &&
						(len(node.Rhs) != len(node.Lhs) ||
							!isEmptyHeader(info, node.Rhs[index])) {
						reported = append(reported, node)
						return
					}
				}
			case *ast.CallExpr:
				header, ok := headerKeyCall(info, node)
				if ok &&
					sensitiveRedirectHeaders[header.key] &&
					isRequestHeaderField(info, header.header, request) {
					reported = append(reported, node)
				}
			}
		},
	)
	findings := make([]Finding, 0, len(reported))
	for _, at := range reported {
		range_, err := ctx.Range(at)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "redirect-header-propagation",
				Message: "the redirect policy puts credential headers back on the redirected request, which may go to another host",
				Range: range_,
				Help: "let http.Client drop the credential headers on cross-domain redirects, or add them only after checking req.URL.Host",
			},
		)
	}
	return findings, nil
}

// isEmptyHeader reports whether expression is nil, an empty http.Header
// literal, or make(http.Header), which clear the headers rather than copy
// them.
func isEmptyHeader(info *types.Info, expression ast.Expr) bool {
	expression = ast.Unparen(expression)
	if info.Types[expression].IsNil() {
		return true
	}
	if literal, ok := expression.(*ast.CompositeLit); ok {
		return len(literal.Elts) == 0
	}
	call, ok := expression.(*ast.CallExpr)
	if !ok {
		return false
	}
	function, _ := ast.Unparen(call.Fun).(*ast.Ident)
	if function == nil {
		return false
	}
	builtin, _ := info.Uses[function].(*types.Builtin)
	return builtin != nil && builtin.Name() == "make"
}

// redirectRequestParameter returns the first *http.Request parameter of a
// function that also takes a []*http.Request, as CheckRedirect does.
func redirectRequestParameter(info *types.Info, signature *ast.FuncType) types.Object {
	var request types.Object
	via := false
	for _, field := range signature.Params.List {
		type_ := info.TypeOf(field.Type)
		if slice, ok := types.Unalias(type_).(*types.Slice);
			ok && isHTTPRequestPointer(slice.Elem()) {
			via = true
			continue
		}
		if request == nil && isHTTPRequestPointer(type_) && len(field.Names) != 0 {
			request = info.Defs[field.Names[0]]
		}
	}
	if !via {
		return nil
	}
	return request
}

func isHTTPRequestPointer(type_ types.Type) bool {
	_, pointer := types.Unalias(type_).(*types.Pointer)
	return pointer && isNamedReceiver(type_, "net/http", "Request")
}

// isRequestHeaderField reports whether expression is request.Header.
func isRequestHeaderField(info *types.Info, expression ast.Expr, request types.Object) bool {
	selector, ok := ast.Unparen(expression).(*ast.SelectorExpr)
	if !ok || selector.Sel.Name != "Header" {
		return false
	}
	identifier, ok := ast.Unparen(selector.X).(*ast.Ident)
	return ok && info.Uses[identifier] == request
}

// globBypassPatterns are the glob strings gosec G121 treats as matching
// every path. ServeMux patterns have no globs, so they match only the
// literal path.
var globBypassPatterns = map[string]bool{"/*": true, "/**": true, "/.*": true}

// catchAllWildcard matches a ServeMux path that is one remainder wildcard.
var catchAllWildcard = regexp.MustCompile(`^/\{[A-Za-z_][A-Za-z0-9_]*\.\.\.\}$`)

// bypassPatternPath returns the path of a ServeMux pattern, after its
// optional method and host.
func bypassPatternPath(pattern string) string {
	if method, rest, found := strings.Cut(pattern, " ");
		found && method != "" && !strings.Contains(method, "/") {
		pattern = strings.TrimLeft(rest, " \t")
	}
	if slash := strings.Index(pattern, "/"); slash > 0 {
		pattern = pattern[slash:]
	}
	return pattern
}

type crossOriginBypassPatternRule struct{}

// NewCrossOriginBypassPatternRule constructs the rule for cross-origin
// protection bypass patterns that cover every path or come from a request.
func NewCrossOriginBypassPatternRule() Rule {
	return crossOriginBypassPatternRule{}
}

func (crossOriginBypassPatternRule) Metadata() Metadata {
	return securityMetadata(
		"cross-origin-bypass-pattern",
		"detects cross-origin protection bypass patterns that cover every path or come from a request",
		"http.CrossOriginProtection rejects cross-origin state-changing requests, and AddInsecureBypassPattern exempts the paths a ServeMux pattern matches. A pattern such as \"/\" matches every path and turns the protection off, and a pattern taken from a request lets the client choose what to exempt. This rule reports AddInsecureBypassPattern called with a constant pattern whose path, after an optional method and host, is \"/\" or a lone remainder wildcard such as \"/{path...}\", or, in a function with an *http.Request parameter, with an argument that uses that parameter, as gosec does with G121. gosec treats \"/*\", \"/**\", and \"/.*\" as matching every path, but ServeMux has no globs, so they exempt only the literal path; this rule reports them as that mistake instead.",
		[]NodeKind{NodeCallExpr},
		[]string{
			"A request-derived argument is recognized only when the argument expression itself uses the function's *http.Request parameter; a value first stored in a variable is not followed.",
			"Test files are not reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Exempt only the paths that need it",
			Incorrect: "protection.AddInsecureBypassPattern(\"/\")",
			Correct: "protection.AddInsecureBypassPattern(\"POST /webhooks/payments\")",
		},
	)
}

func (crossOriginBypassPatternRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"cross-origin-bypass-pattern requires a call expression and type information",
		)
	}
	if isTestSourceFile(ctx) || len(call.Args) != 1 {
		return nil, nil
	}
	info := ctx.Info()
	function, _ := typeutil.Callee(info, call).(*types.Func)
	if function == nil || function.Name() != "AddInsecureBypassPattern" {
		return nil, nil
	}
	signature := function.Type().(*types.Signature)
	if signature.Recv() == nil ||
		!isNamedReceiver(signature.Recv().Type(), "net/http", "CrossOriginProtection") {
		return nil, nil
	}
	message := ""
	if pattern, ok := constantString(info, call.Args[0]); ok {
		path := bypassPatternPath(pattern)
		switch {
		case path == "/" || catchAllWildcard.MatchString(path):
			message = fmt.Sprintf(
				"the bypass pattern %q matches every path, which turns cross-origin protection off",
				pattern,
			)
		case globBypassPatterns[path]:
			message = fmt.Sprintf(
				"ServeMux patterns have no globs, so %q exempts only that literal path",
				pattern,
			)
		}
	} else if usesRequestParameter(ctx, call) {
		message = "the bypass pattern comes from the request, so the client chooses which paths lose cross-origin protection"
	}
	if message == "" {
		return nil, nil
	}
	range_, err := ctx.Range(call.Args[0])
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "cross-origin-bypass-pattern",
			Message: message,
			Range: range_,
			Help: "exempt only the specific paths that need cross-origin requests, with constant patterns",
		},
	}, nil
}

// usesRequestParameter reports whether the argument of call uses an
// *http.Request parameter of the function that contains it.
func usesRequestParameter(ctx *TypesContext, call *ast.CallExpr) bool {
	info := ctx.Info()
	uses := false
	ast.Inspect(
		call.Args[0],
		func(node ast.Node) bool {
			identifier, ok := node.(*ast.Ident)
			if !ok || uses {
				return !uses
			}
			variable, _ := info.Uses[identifier].(*types.Var)
			uses = variable != nil &&
				isHTTPRequestPointer(variable.Type()) &&
				isParameterOfEnclosingFunction(ctx.Syntax(), variable, call)
			return true
		},
	)
	return uses
}

// isParameterOfEnclosingFunction reports whether variable is a parameter of
// a function whose body contains node.
func isParameterOfEnclosingFunction(file *ast.File, variable *types.Var, node ast.Node) bool {
	found := false
	ast.Inspect(
		file,
		func(candidate ast.Node) bool {
			if found ||
				candidate == nil ||
				candidate.Pos() > node.Pos() ||
				candidate.End() < node.End() {
				return false
			}
			_, signature := functionBody(candidate)
			if signature != nil &&
				signature.Params.Pos() <= variable.Pos() &&
				variable.Pos() < signature.Params.End() {
				found = true
			}
			return !found
		},
	)
	return found
}

type insecureCookieRule struct{}

// NewInsecureCookieRule constructs the restriction rule for cookies without
// the Secure, HttpOnly, and SameSite protections.
func NewInsecureCookieRule() Rule {
	return insecureCookieRule{}
}

func (insecureCookieRule) Metadata() Metadata {
	metadata := securityMetadata(
		"insecure-cookie",
		"detects http.Cookie values without Secure, HttpOnly, and a Lax or Strict SameSite",
		"A cookie without Secure is sent over plain HTTP, where anyone on the path reads it; without HttpOnly, any script injected into the page reads it; and without SameSite Lax or Strict, other sites' requests carry it, which enables cross-site request forgery. Session and authentication cookies need all three. This restriction rule reports an http.Cookie composite literal unless, by the end of the block that declares it, Secure and HttpOnly are the constant true and SameSite is http.SameSiteLaxMode or http.SameSiteStrictMode, set in the literal or by assignments to the variable that holds it, as gosec does with G124.",
		[]NodeKind{NodeCompositeLit},
		[]string{
			"Only constant values count; Secure set from a condition, such as whether the request used TLS, is reported, as gosec does.",
			"An empty http.Cookie{} literal that no later assignment fills is the zero value, used as a sentinel or comparison operand, and is not reported; gosec reports it.",
			"Fields set through a pointer passed to a helper, or outside the block that declares the variable, are not seen.",
			"Cookies that must reach scripts or cross-site requests, such as a CSRF token read by JavaScript, are reported; suppress them with the reason.",
			"Test files are not reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Set every protection",
			Incorrect: "http.SetCookie(w, &http.Cookie{Name: \"session\", Value: token})",
			Correct: "http.SetCookie(w, &http.Cookie{Name: \"session\", Value: token, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})",
		},
	)
	metadata.Presets = []Preset{PresetRestriction}
	return metadata
}

// cookieProtections records which of the cookie protections are set to safe
// constant values.
type cookieProtections struct {
	secure, httpOnly, sameSite bool
}

func (protections *cookieProtections) record(info *types.Info, field string, value ast.Expr) {
	switch field {
	case "Secure":
		protections.secure = isConstantTrue(info, value)
	case "HttpOnly":
		protections.httpOnly = isConstantTrue(info, value)
	case "SameSite":
		mode := info.Types[value].Value
		protections.sameSite = mode != nil &&
			mode.Kind() == constant.Int &&
			(constant.Compare(
				mode,
				token.EQL,
				constant.MakeInt64(int64(http.SameSiteLaxMode)),
			) ||
				constant.Compare(
					mode,
					token.EQL,
					constant.MakeInt64(int64(http.SameSiteStrictMode)),
				))
	}
}

func (insecureCookieRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	literal, ok := node.(*ast.CompositeLit)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"insecure-cookie requires a composite literal and type information",
		)
	}
	if isTestSourceFile(ctx) ||
		!isNamedReceiver(ctx.Info().TypeOf(literal), "net/http", "Cookie") {
		return nil, nil
	}
	info := ctx.Info()
	var protections cookieProtections
	for _, element := range literal.Elts {
		pair, keyed := element.(*ast.KeyValueExpr)
		if !keyed {
			// A positional literal sets every field in declaration order;
			// it breaks whenever net/http adds a field, so it is left alone.
			return nil, nil
		}
		protections.record(info, pair.Key.(*ast.Ident).Name, pair.Value)
	}
	assigned := recordLaterCookieAssignments(ctx, literal, &protections)
	if len(literal.Elts) == 0 && !assigned {
		// An http.Cookie{} that no field is set on is the zero value, used
		// as a sentinel or a comparison operand, not a cookie anyone sends.
		return nil, nil
	}
	if protections.secure && protections.httpOnly && protections.sameSite {
		return nil, nil
	}
	range_, err := ctx.Range(literal)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "insecure-cookie",
			Message: "the cookie lacks " + missingCookieProtections(protections),
			Range: range_,
			Help: "set Secure and HttpOnly to true and SameSite to http.SameSiteLaxMode or http.SameSiteStrictMode, or suppress with why the cookie needs less",
		},
	}, nil
}

// recordLaterCookieAssignments records the protections assigned, after the
// literal and in the same block, to the variable the literal initializes,
// and reports whether any field is assigned there.
func recordLaterCookieAssignments(
	ctx *TypesContext,
	literal *ast.CompositeLit,
	protections *cookieProtections,
) bool {
	info := ctx.Info()
	path, _ := astutil.PathEnclosingInterval(ctx.Syntax(), literal.Pos(), literal.End())
	var variable types.Object
	var block *ast.BlockStmt
	var statement ast.Stmt
	for index := 1; index < len(path) && block == nil; index++ {
		switch parent := path[index].(type) {
		case *ast.UnaryExpr, *ast.ParenExpr:
		case *ast.AssignStmt:
			for position, value := range parent.Rhs {
				if position < len(parent.Lhs) && encloses(value, literal) {
					if identifier, ok := parent.Lhs[position].(*ast.Ident); ok {
						variable = info.ObjectOf(identifier)
					}
				}
			}
		case *ast.ValueSpec:
			for position, value := range parent.Values {
				if position < len(parent.Names) && encloses(value, literal) {
					variable = info.ObjectOf(parent.Names[position])
				}
			}
		case *ast.BlockStmt:
			block = parent
			statement, _ = path[index - 1].(ast.Stmt)
		default:
			if variable == nil {
				return false
			}
		}
	}
	if variable == nil || block == nil || statement == nil {
		return false
	}
	assigned := false
	after := false
	for _, current := range block.List {
		if current == statement {
			after = true
			continue
		}
		if !after {
			continue
		}
		ast.Inspect(
			current,
			func(node ast.Node) bool {
				assignment, ok := node.(*ast.AssignStmt)
				if !ok ||
					assignment.Tok != token.ASSIGN ||
					len(assignment.Lhs) != len(assignment.Rhs) {
					return true
				}
				for position, target := range assignment.Lhs {
					selector, ok := ast.Unparen(target).(*ast.SelectorExpr)
					if !ok {
						continue
					}
					if identifier, ok := ast.Unparen(selector.X).(*ast.Ident);
						ok && info.Uses[identifier] == variable {
						assigned = true
						protections.record(
							info,
							selector.Sel.Name,
							assignment.Rhs[position],
						)
					}
				}
				return true
			},
		)
	}
	return assigned
}

// encloses reports whether outer contains inner.
func encloses(outer, inner ast.Node) bool {
	return outer.Pos() <= inner.Pos() && inner.End() <= outer.End()
}

// missingCookieProtections names the protections a cookie lacks.
func missingCookieProtections(protections cookieProtections) string {
	var missing []string
	if !protections.secure {
		missing = append(missing, "Secure")
	}
	if !protections.httpOnly {
		missing = append(missing, "HttpOnly")
	}
	if !protections.sameSite {
		missing = append(missing, "a Lax or Strict SameSite")
	}
	switch len(missing) {
	case 1:
		return missing[0]
	case 2:
		return missing[0] + " and " + missing[1]
	default:
		return missing[0] + ", " + missing[1] + ", and " + missing[2]
	}
}
