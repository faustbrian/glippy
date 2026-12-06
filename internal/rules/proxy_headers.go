package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"net/http"
	"net/netip"
	"strconv"
	"strings"

	"golang.org/x/tools/go/types/typeutil"
)

// forwardedForHeaders hold client addresses that every proxy appends to,
// so their leftmost entries are whatever the client sent.
var forwardedForHeaders = map[string]bool{"X-Forwarded-For": true, "Forwarded": true}

// clientAddressHeaders hold a client address or host only a configured proxy
// can vouch for.
var clientAddressHeaders = map[string]bool{
	"X-Forwarded-For": true,
	"Forwarded": true,
	"X-Real-Ip": true,
	"True-Client-Ip": true,
	"Cf-Connecting-Ip": true,
	"X-Client-Ip": true,
	"X-Forwarded-Host": true,
}

// requestHeaderKey returns the canonical constant key that expression reads
// from a request's Header through Get, Values, or an index, or "".
func requestHeaderKey(info *types.Info, expression ast.Expr) string {
	expression = ast.Unparen(expression)
	var header, key ast.Expr
	switch current := expression.(type) {
	case *ast.CallExpr:
		selector, ok := ast.Unparen(current.Fun).(*ast.SelectorExpr)
		if !ok ||
			selector.Sel.Name != "Get" && selector.Sel.Name != "Values" ||
			len(current.Args) != 1 {
			return ""
		}
		header, key = selector.X, current.Args[0]
	case *ast.IndexExpr:
		header, key = current.X, current.Index
	default:
		return ""
	}
	if !isHTTPHeader(info.TypeOf(header)) {
		return ""
	}
	selector, ok := ast.Unparen(header).(*ast.SelectorExpr)
	if !ok || selector.Sel.Name != "Header" || !isHTTPRequestType(info.TypeOf(selector.X)) {
		return ""
	}
	value := info.Types[ast.Unparen(key)].Value
	if value == nil || value.Kind() != constant.String {
		return ""
	}
	return http.CanonicalHeaderKey(constant.StringVal(value))
}

type forwardedForTrustedRule struct{}

// NewForwardedForTrustedRule constructs the rule for client-supplied
// X-Forwarded-For entries used to decide access or to key a limit.
func NewForwardedForTrustedRule() Rule {
	return forwardedForTrustedRule{}
}

func (forwardedForTrustedRule) Metadata() Metadata {
	metadata := securityMetadata(
		"forwarded-for-trusted",
		"detects client-supplied X-Forwarded-For entries used to decide access or to key a limit",
		"Every proxy appends the address it saw to X-Forwarded-For and Forwarded, so the header's leftmost entries are whatever the client sent. Comparing them with an allow list, checking them against a network, or using them as a rate-limit or lockout key lets any client choose its address: it can pass an IP allow list, spread its requests over invented addresses, or lock out someone else's. Take the address from the entry your own proxy appended, counted from the right, or from RemoteAddr behind a trusted proxy that overwrites the header. The rule cannot tell every right-to-left walk over the header from a read of the leftmost entries, so it is opt-in.",
		[]NodeKind{NodeFuncDecl},
		[]string{
			"The value is read from the Header of a *http.Request parameter with Get, Values, or an index for X-Forwarded-For or Forwarded, and followed as in path-traversal-flow, also through net and net/netip parsing. An element indexed as len(x) minus a constant, as in parts[len(parts)-1], is the proxy's and is not followed.",
			"Other right-to-left walks are followed as if they read the client's entries and are reported: an index n-1 after n := len(x), len(x)-1-offset, slices.Backward, a loop counting an index down from len(x)-1, and slicing at strings.LastIndex or LastIndexByte. This is why the rule is a restriction rule; a reviewed trusted-proxy helper needs a suppression.",
			"A header the code sets itself is still treated as client input: r.Header.Set(\"X-Forwarded-For\", trustedIP) followed by a Get and a comparison in the same function is reported, and a middleware that overwrites the header cannot be linked to the handler that reads it.",
			"A use is reported when the value, other than an error or another interface value such as the error of a parse, is compared with == or != against a non-constant value or a constant that parses as an IP address or CIDR prefix, or used as the tag of a switch with such a case; checked with a Contains method or slices.Contains in a condition; or used as an index into a map that the function does not create itself. Comparisons with nil, \"\", a zero value such as netip.Addr{}, or placeholders such as \"unknown\" and \"-\" only test for a missing value and are not reported, nor are logging and other uses. X-Real-IP and similar headers, which a configured proxy overwrites, are left to client-ip-header.",
			"Test files are not reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Use the address your proxy appended",
			Incorrect: "ip := strings.Split(r.Header.Get(\"X-Forwarded-For\"), \",\")[0]\nif !allowed[ip] {\n\treturn errForbidden\n}",
			Correct: "parts := strings.Split(r.Header.Get(\"X-Forwarded-For\"), \",\")\nip := strings.TrimSpace(parts[len(parts)-1])\nif !allowed[ip] {\n\treturn errForbidden\n}",
		},
	)
	metadata.Presets = []Preset{PresetRestriction}
	return metadata
}

func (forwardedForTrustedRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	declaration, ok := node.(*ast.FuncDecl)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"forwarded-for-trusted requires a function declaration and type information",
		)
	}
	if declaration.Body == nil || isTestSourceFile(ctx) {
		return nil, nil
	}
	info := ctx.Info()
	if !hasUntrustedSources(info, declaration.Type.Params, declaration.Body) {
		return nil, nil
	}
	input := newUntrustedInput(
		info,
		declaration.Type.Params,
		declaration.Body,
		taintPolicy{
			ends: func(
				t *untrustedInput,
				call *ast.CallExpr,
				function *types.Func,
			) bool {
				selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
				if !ok {
					return false
				}
				root := ast.Unparen(selector.X)
				for {
					inner, ok := root.(*ast.SelectorExpr)
					if !ok {
						break
					}
					root = ast.Unparen(inner.X)
				}
				base, ok := root.(*ast.Ident)
				return ok && t.requests[t.info.Uses[base]]
			},
			trusted: func(t *untrustedInput, selector *ast.SelectorExpr) bool {
				return true
			},
			source: func(t *untrustedInput, expression ast.Expr) taintKind {
				if forwardedForHeaders[requestHeaderKey(t.info, expression)] &&
					t.requests[t.info.Uses[headerRequestRoot(expression)]] {
					return taintRequest
				}
				return 0
			},
			endsValue: func(t *untrustedInput, expression ast.Expr) bool {
				index, ok := expression.(*ast.IndexExpr)
				return ok && countedFromRight(t.info, index.Index)
			},
			propagates: func(function *types.Func) bool {
				path := function.Pkg().Path()
				return path == "net" || path == "net/netip"
			},
		},
	)
	tainted := func(expression ast.Expr) bool {
		if _, isInterface := info.TypeOf(expression).Underlying().(*types.Interface);
			isInterface {
			return false
		}
		return input.kind(expression) != 0
	}
	at := make([]ast.Expr, 0)
	ast.Inspect(
		declaration.Body,
		func(node ast.Node) bool {
			switch current := node.(type) {
			case *ast.BinaryExpr:
				if current.Op != token.EQL && current.Op != token.NEQ {
					return true
				}
				if tainted(current.X) && addressOperand(info, current.Y) {
					at = append(at, current.X)
				}
				if tainted(current.Y) && addressOperand(info, current.X) {
					at = append(at, current.Y)
				}
			case *ast.SwitchStmt:
				if current.Tag != nil &&
					tainted(current.Tag) &&
					switchesOnAddress(info, current) {
					at = append(at, current.Tag)
				}
			case *ast.IndexExpr:
				if _, isMap := info.TypeOf(current.X).Underlying().(*types.Map);
					isMap &&
						!localMap(info, declaration.Body, current.X) &&
						tainted(current.Index) {
					at = append(at, current.Index)
				}
			case *ast.CallExpr:
				if argument := containsArgument(info, current);
					argument != nil &&
						tainted(argument) &&
						input.inCondition(current) {
					at = append(at, argument)
				}
			}
			return true
		},
	)
	findings := make([]Finding, 0, len(at))
	for _, expression := range at {
		range_, err := ctx.Range(expression)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "forwarded-for-trusted",
				Message: "this address comes from the client-supplied part of X-Forwarded-For, so the client can choose it",
				Range: range_,
				Help: "use the entry your own proxy appended, counted from the right, or RemoteAddr behind a proxy that overwrites the header",
			},
		)
	}
	return findings, nil
}

// headerRequestRoot returns the identifier at the root of the request whose
// Header a requestHeaderKey expression reads, or nil.
func headerRequestRoot(expression ast.Expr) *ast.Ident {
	var header ast.Expr
	switch current := ast.Unparen(expression).(type) {
	case *ast.CallExpr:
		header = ast.Unparen(current.Fun).(*ast.SelectorExpr).X
	case *ast.IndexExpr:
		header = current.X
	}
	root := ast.Unparen(header).(*ast.SelectorExpr).X
	for {
		selector, ok := ast.Unparen(root).(*ast.SelectorExpr)
		if !ok {
			break
		}
		root = selector.X
	}
	identifier, _ := ast.Unparen(root).(*ast.Ident)
	return identifier
}

// switchesOnAddress reports whether a case of statement compares its tag
// with an address operand.
func switchesOnAddress(info *types.Info, statement *ast.SwitchStmt) bool {
	for _, clause := range statement.Body.List {
		for _, expression := range clause.(*ast.CaseClause).List {
			if addressOperand(info, expression) {
				return true
			}
		}
	}
	return false
}

// localMap reports whether expression is a map variable that body declares
// itself with make, a composite literal, or no value, so it holds only what
// the function puts in it.
func localMap(info *types.Info, body *ast.BlockStmt, expression ast.Expr) bool {
	identifier, ok := ast.Unparen(expression).(*ast.Ident)
	if !ok {
		return false
	}
	object := info.Uses[identifier]
	if object == nil || object.Pos() < body.Pos() || object.Pos() > body.End() {
		return false
	}
	local := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch current := node.(type) {
			case *ast.AssignStmt:
				for index, target := range current.Lhs {
					if name, ok := target.(*ast.Ident);
						ok &&
							info.Defs[name] == object &&
							len(current.Rhs) == len(current.Lhs) {
						local = createsMap(info, current.Rhs[index])
					}
				}
			case *ast.ValueSpec:
				for index, name := range current.Names {
					if info.Defs[name] == object {
						local = len(current.Values) == 0 ||
							createsMap(info, current.Values[index])
					}
				}
			}
			return true
		},
	)
	return local
}

// createsMap reports whether value is a make call or a composite literal.
func createsMap(info *types.Info, value ast.Expr) bool {
	switch current := ast.Unparen(value).(type) {
	case *ast.CompositeLit:
		return true
	case *ast.CallExpr:
		identifier, _ := ast.Unparen(current.Fun).(*ast.Ident)
		builtin, _ := info.Uses[identifier].(*types.Builtin)
		return builtin != nil && builtin.Name() == "make"
	}
	return false
}

// countedFromRight reports whether an index is len(x) minus a constant,
// which selects an entry a proxy appended.
func countedFromRight(info *types.Info, index ast.Expr) bool {
	binary, ok := ast.Unparen(index).(*ast.BinaryExpr)
	if !ok || binary.Op != token.SUB || info.Types[binary.Y].Value == nil {
		return false
	}
	call, ok := ast.Unparen(binary.X).(*ast.CallExpr)
	if !ok {
		return false
	}
	identifier, ok := ast.Unparen(call.Fun).(*ast.Ident)
	builtin, isBuiltin := info.Uses[identifier].(*types.Builtin)
	return ok && isBuiltin && builtin.Name() == "len"
}

// containsArgument returns the value a Contains call checks: the argument
// of a Contains method, such as (*net.IPNet).Contains or
// (netip.Prefix).Contains, or the item of slices.Contains.
func containsArgument(info *types.Info, call *ast.CallExpr) ast.Expr {
	function, _ := typeutil.Callee(info, call).(*types.Func)
	if function == nil || function.Name() != "Contains" || function.Pkg() == nil {
		return nil
	}
	if function.Pkg().Path() == "slices" && len(call.Args) == 2 {
		return call.Args[1]
	}
	if signature, _ := function.Type().(*types.Signature);
		signature != nil && signature.Recv() != nil && len(call.Args) == 1 {
		return call.Args[0]
	}
	return nil
}

type clientIPHeaderRule struct{}

// NewClientIPHeaderRule constructs the opt-in rule for reads of headers
// that carry a client address or host set by a proxy.
func NewClientIPHeaderRule() Rule {
	return clientIPHeaderRule{}
}

func (clientIPHeaderRule) Metadata() Metadata {
	metadata := securityMetadata(
		"client-ip-header",
		"detects reads of request headers that carry a client address or host set by a proxy",
		"X-Forwarded-For, Forwarded, X-Real-IP, True-Client-IP, CF-Connecting-IP, X-Client-IP, and X-Forwarded-Host are only as trustworthy as the proxy in front of the service: without one that overwrites them, the client sets them. This opt-in rule reports every read so that a codebase can keep them in one reviewed helper that knows the proxy setup. forwarded-for-trusted reports X-Forwarded-For entries used to decide access or to key a limit.",
		[]NodeKind{NodeCallExpr, NodeIndexExpr},
		[]string{
			"Reads through Get, Values, or an index on the Header of a *http.Request, with a constant key compared after canonicalization, are reported. A key read through a variable is not.",
			"A helper that reads the header behind a trusted proxy is reported once and needs a suppression naming the proxy.",
			"Test files are not reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Read client addresses in one reviewed helper",
			Incorrect: "ip := r.Header.Get(\"X-Real-IP\")",
			Correct: "ip := clientaddr.FromRequest(r) // trusts only the configured proxy",
		},
	)
	metadata.Presets = []Preset{PresetRestriction}
	return metadata
}

func (clientIPHeaderRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	expression, ok := node.(ast.Expr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"client-ip-header requires an expression and type information",
		)
	}
	if isTestSourceFile(ctx) {
		return nil, nil
	}
	key := requestHeaderKey(ctx.Info(), expression)
	if !clientAddressHeaders[key] {
		return nil, nil
	}
	range_, err := ctx.Range(expression)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "client-ip-header",
			Message: fmt.Sprintf(
				"%s is set by the client unless a trusted proxy overwrites it",
				key,
			),
			Range: range_,
			Help: "read client addresses in one helper that trusts only your proxy, and suppress there with the reason",
		},
	}, nil
}

type hostHeaderURLRule struct{}

// NewHostHeaderURLRule constructs the opt-in rule for absolute URLs built
// from the request's Host header.
func NewHostHeaderURLRule() Rule {
	return hostHeaderURLRule{}
}

func (hostHeaderURLRule) Metadata() Metadata {
	metadata := securityMetadata(
		"host-header-url",
		"detects absolute URLs built from the request's Host or X-Forwarded-Host header",
		"The Host header, and X-Forwarded-Host, are chosen by whoever sends the request. An absolute URL built from them and sent elsewhere, such as a password-reset or e-mail confirmation link, a webhook callback, or a canonical link, points at the attacker's host when the attacker requests it for a victim: host header injection. Build such URLs from a configured base URL. A redirect back to the same request is safe, because the victim's browser sent that Host itself.",
		[]NodeKind{NodeFuncDecl},
		[]string{
			"A concatenation that starts with a constant http:// or https:// followed by r.Host, or a Get of X-Forwarded-Host, of a *http.Request parameter, and fmt.Sprintf with a constant format starting with http://%s, https://%s, or %s://%s and such a host argument, are reported, unless the URL is the target argument of http.Redirect or http.RedirectHandler.",
			"A host stored in a variable first, or an application behind a proxy that validates Host, is not seen; such a code base can suppress with the reason.",
			"Test files are not reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Build links from a configured base URL",
			Incorrect: "link := \"https://\" + r.Host + \"/reset?token=\" + token",
			Correct: "link := config.BaseURL + \"/reset?token=\" + token",
		},
	)
	metadata.Presets = []Preset{PresetRestriction}
	return metadata
}

func (hostHeaderURLRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	declaration, ok := node.(*ast.FuncDecl)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"host-header-url requires a function declaration and type information",
		)
	}
	if declaration.Body == nil || isTestSourceFile(ctx) {
		return nil, nil
	}
	info := ctx.Info()
	requests := map[types.Object]bool{}
	collectRequestParameters(info, declaration.Type.Params, requests)
	redirected := map[ast.Expr]bool{}
	at := make([]ast.Expr, 0)
	ast.Inspect(
		declaration.Body,
		func(node ast.Node) bool {
			switch current := node.(type) {
			case *ast.FuncLit:
				collectRequestParameters(info, current.Type.Params, requests)
			case *ast.CallExpr:
				if target := redirectTarget(info, current); target != nil {
					redirected[ast.Unparen(target)] = true
				}
				if hostURLFormat(info, requests, current) {
					at = append(at, current)
				}
			case *ast.BinaryExpr:
				if current.Op != token.ADD {
					return true
				}
				operands := concatenationOperands(current)
				value := info.Types[ast.Unparen(operands[0])].Value
				if value == nil ||
					value.Kind() != constant.String ||
					!strings.HasPrefix(constant.StringVal(value), "http") ||
					!strings.HasSuffix(constant.StringVal(value), "://") ||
					!requestHostExpression(info, requests, operands[1]) {
					return true
				}
				at = append(at, current)
				return false
			}
			return true
		},
	)
	findings := make([]Finding, 0, len(at))
	for _, expression := range at {
		if redirected[expression] {
			continue
		}
		range_, err := ctx.Range(expression)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "host-header-url",
				Message: "this absolute URL takes its host from the request's Host header, which the sender chooses",
				Range: range_,
				Help: "build the URL from a configured base URL",
			},
		)
	}
	return findings, nil
}

// requestHostExpression reports whether expression is r.Host or a Get of
// X-Forwarded-Host on a request parameter.
func requestHostExpression(
	info *types.Info,
	requests map[types.Object]bool,
	expression ast.Expr,
) bool {
	expression = ast.Unparen(expression)
	if selector, ok := expression.(*ast.SelectorExpr); ok && selector.Sel.Name == "Host" {
		identifier, ok := ast.Unparen(selector.X).(*ast.Ident)
		return ok && requests[info.Uses[identifier]]
	}
	return requestHeaderKey(info, expression) == "X-Forwarded-Host"
}

// hostURLFormat reports whether call is fmt.Sprintf building an absolute
// URL whose host is the request's Host.
func hostURLFormat(info *types.Info, requests map[types.Object]bool, call *ast.CallExpr) bool {
	function, _ := typeutil.Callee(info, call).(*types.Func)
	if function == nil ||
		function.Pkg() == nil ||
		function.Pkg().Path() != "fmt" ||
		function.Name() != "Sprintf" ||
		len(call.Args) < 2 {
		return false
	}
	value := info.Types[ast.Unparen(call.Args[0])].Value
	if value == nil || value.Kind() != constant.String {
		return false
	}
	format := constant.StringVal(value)
	host := 1
	switch {
	case strings.HasPrefix(format, "http://%s"), strings.HasPrefix(format, "https://%s"):
	case strings.HasPrefix(format, "%s://%s"):
		host = 2
	default:
		return false
	}
	return host < len(call.Args) && requestHostExpression(info, requests, call.Args[host])
}

// addressOperand reports whether comparing an address with expression can
// decide access: expression is not a constant, or is a constant that
// parses as an IP address or a CIDR prefix. nil, a zero-value composite
// literal, "" and constants such as "unknown" or "-" only test for a
// missing or placeholder value.
func addressOperand(info *types.Info, expression ast.Expr) bool {
	expression = ast.Unparen(expression)
	if info.Types[expression].IsNil() {
		return false
	}
	if literal, ok := expression.(*ast.CompositeLit); ok {
		return len(literal.Elts) != 0
	}
	value := info.Types[expression].Value
	if value == nil {
		return true
	}
	// A constant that is not a string does not unquote and parses as
	// neither.
	text, _ := strconv.Unquote(value.ExactString())
	_, addressErr := netip.ParseAddr(text)
	_, prefixErr := netip.ParsePrefix(text)
	return addressErr == nil || prefixErr == nil
}
