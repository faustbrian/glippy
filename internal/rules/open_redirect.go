package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"strings"

	"golang.org/x/tools/go/types/typeutil"
)

type openRedirectRule struct{}

// NewOpenRedirectRule constructs the rule for redirects to a URL taken from
// the request without a check.
func NewOpenRedirectRule() Rule {
	return openRedirectRule{}
}

func (openRedirectRule) Metadata() Metadata {
	return securityMetadata(
		"open-redirect",
		"detects redirects to a URL taken from the request without a check",
		"http.Redirect to a URL read from the request, such as a next or return_to parameter, lets anyone build a link on this site that sends the visitor to a site of their choosing: an open redirect, which phishing pages use to borrow the site's name, and which can leak tokens in the URL to the other site. A path that starts with / is not enough: //evil.com and /\\evil.com name another host, and http.Redirect cleans a path such as /a/../\\evil.com into /\\evil.com after any string check. Compare the target with an exact allow list, or parse it, check the parsed URL's host, and redirect to the parsed URL's String().",
		[]NodeKind{NodeFuncDecl},
		[]string{
			"The URL argument of net/http Redirect and RedirectHandler is checked. Request input is followed as in path-traversal-flow: from the *http.Request parameters of the function or of function literals inside it, within one function declaration, through reassignments in source order. The request's Host is not request input here: a victim's browser sends the host it was already visiting, so \"https://\"+r.Host followed by nothing, a constant starting with /, ?, or #, or the request's own path, as in \"https://\"+r.Host+r.URL.RequestURI(), is not reported. Other input after the host, such as @evil.com, is, and so is the request URL's Host, which is empty for most server requests and makes https:// plus a path scheme-relative.",
			"The target counts as checked when a variable it is built from is compared with == or != against a non-empty constant or the value of a range over a slice, or with strings.EqualFold against a non-empty constant, in a condition or in a variable a condition reads; or is the key of a map index or the item of slices.Contains read in such a condition. In each of these the checked value must be a plain variable, and a variable that only copies a parsed URL's Host or Hostname counts toward that URL's host check instead, never toward the string it was parsed from. A target also counts as checked when it is the tag of a switch whose case lists are all constants and not all empty; or is tested with strings.HasPrefix against a constant absolute URL whose authority ends in a slash, such as https://example.com/. A comparison with the empty string does not count. Other string prefix checks do not count, since /\\, a tab, or a path that cleans to one passes them. Whether the condition rejects every other target is not verified.",
			"A *url.URL counts as checked when its Host or Hostname is compared with a non-empty constant and never with \"\", or is read in such a condition together with its Scheme, IsAbs, or Opaque, since an opaque URL such as x:../\\evil.com has no host and Host != \"\" && Host != \"example.com\" lets it through; then only its String() and RequestURI() results, which escape a backslash, are safe redirect targets. Fields such as Path, and the raw string the URL was parsed from, stay reported after any check of the parsed URL. IsAbs, Scheme, and Opaque do not count without a Host check, because //evil.com has no scheme.",
			"The request path, r.URL.Path, and a constant prefix plus request input, such as \"/orders/\"+id, are reported: a request for /%5Cevil.com has the path /\\evil.com, and an id of ../\\evil.com cleans to it. The Referer header is reported too, because the page that links here sets it, so an attacker's page gets sent back to itself through this site.",
			"Test files are not reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Redirect only to a parsed URL on this site",
			Incorrect: "http.Redirect(w, r, r.FormValue(\"next\"), http.StatusFound)",
			Correct: "target, err := url.Parse(r.FormValue(\"next\"))\nif err != nil || target.Host != \"\" || target.Scheme != \"\" {\n\ttarget = &url.URL{Path: \"/\"}\n}\nhttp.Redirect(w, r, target.String(), http.StatusFound)",
		},
	)
}

func (openRedirectRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	declaration, ok := node.(*ast.FuncDecl)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"open-redirect requires a function declaration and type information",
		)
	}
	if declaration.Body == nil || isTestSourceFile(ctx) {
		return nil, nil
	}
	info := ctx.Info()
	if !hasUntrustedSources(info, declaration.Type.Params, declaration.Body) {
		return nil, nil
	}
	var checkedURLs map[types.Object]bool
	input := newUntrustedInput(
		info,
		declaration.Type.Params,
		declaration.Body,
		taintPolicy{
			checks: redirectChecks,
			checked: allowListedTargets,
			trusted: requestHost,
			endsValue: sameHostURL,
			ends: func(
				t *untrustedInput,
				call *ast.CallExpr,
				function *types.Func,
			) bool {
				return checkedURLString(t, call, function, checkedURLs)
			},
		},
	)
	checkedURLs = hostCheckedURLs(input)
	findings := make([]Finding, 0)
	var failure error
	ast.Inspect(
		declaration.Body,
		func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok || failure != nil {
				return failure == nil
			}
			argument := redirectTarget(info, call)
			if argument == nil ||
				input.kind(argument) & (taintRequest | taintRequestPath) == 0 {
				return true
			}
			range_, err := ctx.Range(argument)
			if err != nil {
				failure = err
				return false
			}
			findings = append(
				findings,
				Finding{
					MessageKey: "open-redirect",
					Message: "the redirect target comes from the request without a check that it stays on this site",
					Range: range_,
					Help: "compare the target with an exact allow list, or parse it, check its host, and redirect to the parsed URL's String()",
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

func redirectTarget(info *types.Info, call *ast.CallExpr) ast.Expr {
	function, _ := typeutil.Callee(info, call).(*types.Func)
	if function == nil || function.Pkg() == nil || function.Pkg().Path() != "net/http" {
		return nil
	}
	switch {
	case function.Name() == "Redirect" && len(call.Args) == 4:
		return call.Args[2]
	case function.Name() == "RedirectHandler" && len(call.Args) == 2:
		return call.Args[0]
	}
	return nil
}

// nonEmptyConstant reports whether expression is a constant string other
// than "".
func nonEmptyConstant(info *types.Info, expression ast.Expr) bool {
	value := info.Types[ast.Unparen(expression)].Value
	return value != nil && value.Kind() == constant.String && constant.StringVal(value) != ""
}

// redirectChecks returns the arguments a call checks against an exact or
// same-origin allow list: strings.EqualFold of a variable against a
// non-empty constant,
// strings.HasPrefix against a constant absolute URL whose authority is
// followed by a slash, and slices.Contains of a list.
func redirectChecks(t *untrustedInput, call *ast.CallExpr, function *types.Func) []ast.Expr {
	if function.Pkg() == nil || len(call.Args) != 2 {
		return nil
	}
	switch function.Pkg().Path() + "." + function.Name() {
	case "strings.EqualFold":
		leftVariable := targetVariable(t, call.Args[0])
		rightVariable := targetVariable(t, call.Args[1])
		if leftVariable && nonEmptyConstant(t.info, call.Args[1]) {
			return call.Args[:1]
		}
		if rightVariable && nonEmptyConstant(t.info, call.Args[0]) {
			return call.Args[1:]
		}
	case "strings.HasPrefix":
		value := t.info.Types[ast.Unparen(call.Args[1])].Value
		if value != nil &&
			value.Kind() == constant.String &&
			sameOriginPrefix(constant.StringVal(value)) {
			return call.Args[:1]
		}
	case "slices.Contains":
		if targetVariable(t, call.Args[1]) {
			return call.Args[1:]
		}
	}
	return nil
}

// sameOriginPrefix reports whether text is an absolute http or https URL
// whose authority is followed by a slash, so a prefix match fixes the host.
func sameOriginPrefix(text string) bool {
	for _, scheme := range []string{"https://", "http://"} {
		if rest, ok := strings.CutPrefix(text, scheme); ok {
			return strings.Index(rest, "/") > 0
		}
	}
	return false
}

// allowListedTargets returns the variables the function matches against an
// exact allow list: compared with == or != against a non-empty constant, or
// against the value of a range over a slice, in a condition; used as the
// key of a map index read in a condition; used as the tag of a switch whose
// case lists are all constants, one of them non-empty.
func allowListedTargets(t *untrustedInput) []types.Object {
	checked := make([]types.Object, 0)
	variable := func(expression ast.Expr) types.Object {
		if !targetVariable(t, expression) {
			return nil
		}
		return t.info.Uses[ast.Unparen(expression).(*ast.Ident)]
	}
	rangedValues := map[types.Object]bool{}
	ast.Inspect(
		t.body,
		func(node ast.Node) bool {
			if loop, ok := node.(*ast.RangeStmt); ok && loop.Value != nil {
				if _, isSlice := t.info.TypeOf(loop.X).Underlying().(*types.Slice);
					isSlice {
					if identifier, ok := loop.Value.(*ast.Ident); ok {
						rangedValues[t.info.Defs[identifier]] = true
					}
				}
			}
			return true
		},
	)
	allowed := func(expression ast.Expr) bool {
		if nonEmptyConstant(t.info, expression) {
			return true
		}
		identifier, ok := ast.Unparen(expression).(*ast.Ident)
		return ok && rangedValues[t.info.Uses[identifier]]
	}
	ast.Inspect(
		t.body,
		func(node ast.Node) bool {
			switch current := node.(type) {
			case *ast.BinaryExpr:
				if current.Op != token.EQL && current.Op != token.NEQ ||
					!t.inCondition(current) {
					return true
				}
				if object := variable(current.X);
					object != nil && allowed(current.Y) {
					checked = append(checked, object)
				}
				if object := variable(current.Y);
					object != nil && allowed(current.X) {
					checked = append(checked, object)
				}
			case *ast.IndexExpr:
				_, isMap := t.info.TypeOf(current.X).Underlying().(*types.Map)
				if object := variable(current.Index);
					object != nil && isMap && t.inCondition(current) {
					checked = append(checked, object)
				}
			case *ast.SwitchStmt:
				object := variable(current.Tag)
				if object == nil {
					return true
				}
				listed := 0
				for _, clause := range current.Body.List {
					for _, value := range clause.(*ast.CaseClause).List {
						if t.info.Types[value].Value == nil {
							return true
						}
						if nonEmptyConstant(t.info, value) {
							listed++
						}
					}
				}
				if listed > 0 {
					checked = append(checked, object)
				}
			}
			return true
		},
	)
	return checked
}

// targetVariable reports whether expression is a variable whose value an
// allow-list check vouches for: not a copy of a *url.URL's Host or
// Hostname, whose checks exactHostURLs and hostCheckedURLs judge, so that a
// check on a parsed URL never marks the string it was parsed from as
// checked.
func targetVariable(t *untrustedInput, expression ast.Expr) bool {
	identifier, ok := ast.Unparen(expression).(*ast.Ident)
	if !ok {
		return false
	}
	object, ok := t.info.Uses[identifier].(*types.Var)
	return ok && hostAlias(t, object) == nil
}

// hostAlias returns the *url.URL variable whose Host or Hostname every
// assignment of variable copies, or nil.
func hostAlias(t *untrustedInput, variable types.Object) types.Object {
	var url types.Object
	for _, assignment := range t.assignments[variable] {
		source := urlHostSelector(t, assignment.value)
		if source == nil || url != nil && source != url {
			return nil
		}
		url = source
	}
	return url
}

// urlHostOperand returns the *url.URL variable whose Host field or
// Hostname() result expression is, directly or through a variable that
// copies it, or nil.
func urlHostOperand(t *untrustedInput, expression ast.Expr) types.Object {
	if identifier, ok := ast.Unparen(expression).(*ast.Ident); ok {
		return hostAlias(t, t.info.Uses[identifier])
	}
	return urlHostSelector(t, expression)
}

// urlHostSelector returns the *url.URL variable whose Host field or
// Hostname() result expression is, or nil.
func urlHostSelector(t *untrustedInput, expression ast.Expr) types.Object {
	expression = ast.Unparen(expression)
	if expression == nil {
		return nil
	}
	if call, ok := expression.(*ast.CallExpr); ok && len(call.Args) == 0 {
		expression = ast.Unparen(call.Fun)
	}
	selector, ok := expression.(*ast.SelectorExpr)
	if !ok || selector.Sel.Name != "Host" && selector.Sel.Name != "Hostname" {
		return nil
	}
	base, ok := ast.Unparen(selector.X).(*ast.Ident)
	if !ok {
		return nil
	}
	object, ok := t.info.Uses[base].(*types.Var)
	if !ok || !isURLType(object.Type()) {
		return nil
	}
	return object
}

// exactHostURLs returns the *url.URL variables whose Host or Hostname,
// directly or through a variable that copies it, the function compares, in
// a condition, with == or != or strings.EqualFold against a non-empty
// constant, unless it also tests that the host is not empty, with != "" or
// with == "" inside an &&, since a check such as
// Host != "" && Host != "example.com" lets an empty host through. A strict
// reject such as Host == "" || Host != "example.com" still counts.
func exactHostURLs(t *untrustedInput) map[types.Object]bool {
	exact := map[types.Object]bool{}
	empty := map[types.Object]bool{}
	record := func(url types.Object, other ast.Expr, comparison ast.Node, negated bool) {
		if url == nil {
			return
		}
		value := t.info.Types[ast.Unparen(other)].Value
		if value == nil || value.Kind() != constant.String {
			return
		}
		if constant.StringVal(value) != "" {
			exact[url] = true
			return
		}
		parent := t.parent(comparison)
		if !negated {
			if unary, ok := parent.(*ast.UnaryExpr); ok && unary.Op == token.NOT {
				negated = true
				parent = t.parent(unary)
			}
		}
		logical, ok := parent.(*ast.BinaryExpr)
		if negated || ok && logical.Op == token.LAND {
			empty[url] = true
		}
	}
	ast.Inspect(
		t.body,
		func(node ast.Node) bool {
			var left, right ast.Expr
			negated := false
			switch current := node.(type) {
			case *ast.BinaryExpr:
				if current.Op != token.EQL && current.Op != token.NEQ {
					return true
				}
				left, right = current.X, current.Y
				negated = current.Op == token.NEQ
			case *ast.CallExpr:
				function, _ := typeutil.Callee(t.info, current).(*types.Func)
				if function == nil ||
					function.Pkg() == nil ||
					function.Pkg().Path() != "strings" ||
					function.Name() != "EqualFold" ||
					len(current.Args) != 2 {
					return true
				}
				left, right = current.Args[0], current.Args[1]
			default:
				return true
			}
			if !t.inCondition(node.(ast.Expr)) {
				return true
			}
			record(urlHostOperand(t, left), right, node, negated)
			record(urlHostOperand(t, right), left, node, negated)
			return true
		},
	)
	for url := range empty {
		delete(exact, url)
	}
	return exact
}

// requestHost reports whether selector is the request's Host, which the
// victim's own browser supplies. The request URL's Host is not trusted: it
// is empty for most server requests, so https:// plus it plus a path is a
// scheme-relative target.
func requestHost(t *untrustedInput, selector *ast.SelectorExpr) bool {
	if selector.Sel.Name != "Host" {
		return false
	}
	identifier, ok := ast.Unparen(selector.X).(*ast.Ident)
	return ok && t.requests[t.info.Uses[identifier]]
}

// sameHostURL reports whether expression is a concatenation that starts
// with a constant "http://" or "https://" followed by the request's Host,
// and then nothing, a constant starting with /, ?, or #, or the request's
// own path, so it names the host the victim is already on.
func sameHostURL(t *untrustedInput, expression ast.Expr) bool {
	binary, ok := expression.(*ast.BinaryExpr)
	if !ok || binary.Op != token.ADD {
		return false
	}
	operands := concatenationOperands(binary)
	value := t.info.Types[operands[0]].Value
	if value == nil ||
		value.ExactString() != `"https://"` && value.ExactString() != `"http://"` {
		return false
	}
	selector, ok := ast.Unparen(operands[1]).(*ast.SelectorExpr)
	if !ok || !requestHost(t, selector) {
		return false
	}
	if len(operands) == 2 {
		return true
	}
	next := ast.Unparen(operands[2])
	if value := t.info.Types[next].Value; value != nil && value.Kind() == constant.String {
		text := constant.StringVal(value)
		return text != "" && strings.ContainsRune("/?#", rune(text[0]))
	}
	return requestOwnPath(t, next)
}

// requestOwnPath reports whether expression is the request's own path:
// r.URL.Path, r.URL.EscapedPath(), r.URL.RequestURI(), or r.RequestURI.
func requestOwnPath(t *untrustedInput, expression ast.Expr) bool {
	if call, ok := expression.(*ast.CallExpr); ok && len(call.Args) == 0 {
		expression = ast.Unparen(call.Fun)
		selector, ok := expression.(*ast.SelectorExpr)
		return ok &&
			(selector.Sel.Name == "EscapedPath" || selector.Sel.Name == "RequestURI") &&
			requestURL(t, selector.X)
	}
	selector, ok := expression.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	switch selector.Sel.Name {
	case "Path":
		return requestURL(t, selector.X)
	case "RequestURI":
		identifier, ok := ast.Unparen(selector.X).(*ast.Ident)
		return ok && t.requests[t.info.Uses[identifier]]
	}
	return false
}

// requestURL reports whether expression is r.URL for a request r.
func requestURL(t *untrustedInput, expression ast.Expr) bool {
	selector, ok := ast.Unparen(expression).(*ast.SelectorExpr)
	if !ok || selector.Sel.Name != "URL" {
		return false
	}
	identifier, ok := ast.Unparen(selector.X).(*ast.Ident)
	return ok && t.requests[t.info.Uses[identifier]]
}

// hostCheckedURLs returns the *url.URL variables the function checks well
// enough for String() and RequestURI() to stay on this site: its Host or
// Hostname compared with a non-empty constant, or read in a condition
// together with a read of its Scheme, IsAbs, or Opaque in a condition, so
// an opaque URL such as x:../\evil.com, which has no host, is caught too.
func hostCheckedURLs(t *untrustedInput) map[types.Object]bool {
	host := map[types.Object]bool{}
	form := map[types.Object]bool{}
	ast.Inspect(
		t.body,
		func(node ast.Node) bool {
			selector, ok := node.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			base, ok := ast.Unparen(selector.X).(*ast.Ident)
			if !ok {
				return true
			}
			object, ok := t.info.Uses[base].(*types.Var)
			if !ok || !isURLType(object.Type()) || !t.inCondition(selector) {
				return true
			}
			switch selector.Sel.Name {
			case "Host", "Hostname":
				host[object] = true
			case "Scheme", "IsAbs", "Opaque":
				form[object] = true
			}
			return true
		},
	)
	checked := exactHostURLs(t)
	for object := range host {
		if form[object] {
			checked[object] = true
		}
	}
	return checked
}

// checkedURLString reports whether call is String or RequestURI of a
// *url.URL variable whose host the function checks.
func checkedURLString(
	t *untrustedInput,
	call *ast.CallExpr,
	function *types.Func,
	checked map[types.Object]bool,
) bool {
	if function.Name() != "String" && function.Name() != "RequestURI" {
		return false
	}
	selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok {
		return false
	}
	base, ok := ast.Unparen(selector.X).(*ast.Ident)
	return ok && checked[t.info.Uses[base]] && isURLType(t.info.TypeOf(base))
}

func isURLType(type_ types.Type) bool {
	if pointer, ok := types.Unalias(type_).(*types.Pointer); ok {
		type_ = pointer.Elem()
	}
	named, _ := types.Unalias(type_).(*types.Named)
	return named != nil &&
		named.Obj().Pkg() != nil &&
		named.Obj().Pkg().Path() == "net/url" &&
		named.Obj().Name() == "URL"
}
