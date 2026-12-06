package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"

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
			"The URL argument of net/http Redirect and RedirectHandler is checked. Request input is followed as in path-traversal-flow: from the *http.Request parameters of the function or of function literals inside it, within one function declaration, through reassignments in source order. The request's Host and URL.Host are not request input here: a victim's browser sends the host it was already visiting, so \"https://\"+r.Host+r.URL.RequestURI() is not reported.",
			"The target counts as checked when a variable it is built from is compared with == or != against a constant, or with strings.EqualFold against a constant, in a condition or in a variable a condition reads; is the key of a map index read in such a condition; or is the tag of a switch whose case lists are all constants. String prefix checks do not count, since /\\, a tab, or a path that cleans to one passes them. Whether the condition rejects every other target is not verified.",
			"A *url.URL counts as checked when its Host or Hostname is read in such a condition; then only its String() and RequestURI() results, which escape a backslash, are safe redirect targets. The raw string it was parsed from, and fields such as Path, stay reported. IsAbs, Scheme, and Opaque do not count without a Host check, because //evil.com has no scheme.",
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

// redirectChecks returns the argument of strings.EqualFold that is compared
// with a constant, an exact match like ==.
func redirectChecks(t *untrustedInput, call *ast.CallExpr, function *types.Func) []ast.Expr {
	if function.Pkg() == nil ||
		function.Pkg().Path() != "strings" ||
		function.Name() != "EqualFold" ||
		len(call.Args) != 2 {
		return nil
	}
	if t.info.Types[call.Args[1]].Value != nil {
		return call.Args[:1]
	}
	if t.info.Types[call.Args[0]].Value != nil {
		return call.Args[1:]
	}
	return nil
}

// allowListedTargets returns the variables the function matches against an
// exact allow list: compared with == or != against a constant in a
// condition, used as the key of a map index read in a condition, or used as
// the tag of a switch whose case lists are all constants.
func allowListedTargets(t *untrustedInput) []types.Object {
	checked := make([]types.Object, 0)
	variable := func(expression ast.Expr) types.Object {
		identifier, ok := ast.Unparen(expression).(*ast.Ident)
		if !ok {
			return nil
		}
		object, _ := t.info.Uses[identifier].(*types.Var)
		if object == nil {
			return nil
		}
		return object
	}
	constant := func(expression ast.Expr) bool {
		return t.info.Types[expression].Value != nil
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
					object != nil && constant(current.Y) {
					checked = append(checked, object)
				}
				if object := variable(current.Y);
					object != nil && constant(current.X) {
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
				cases := 0
				for _, clause := range current.Body.List {
					for _, value := range clause.(*ast.CaseClause).List {
						if !constant(value) {
							return true
						}
						cases++
					}
				}
				if cases > 0 {
					checked = append(checked, object)
				}
			}
			return true
		},
	)
	return checked
}

// requestHost reports whether selector is the Host of a request or of its
// URL, which the victim's own browser supplies.
func requestHost(t *untrustedInput, selector *ast.SelectorExpr) bool {
	if selector.Sel.Name != "Host" {
		return false
	}
	base := ast.Unparen(selector.X)
	if inner, ok := base.(*ast.SelectorExpr); ok && inner.Sel.Name == "URL" {
		base = ast.Unparen(inner.X)
	}
	identifier, ok := base.(*ast.Ident)
	return ok && t.requests[t.info.Uses[identifier]]
}

// sameHostURL reports whether expression is a concatenation that starts
// with a constant "http://" or "https://" followed by the request's Host,
// which names the host the victim is already on whatever follows it.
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
	return ok && requestHost(t, selector)
}

// hostCheckedURLs returns the *url.URL variables whose Host or Hostname
// the function reads in a condition.
func hostCheckedURLs(t *untrustedInput) map[types.Object]bool {
	checked := map[types.Object]bool{}
	ast.Inspect(
		t.body,
		func(node ast.Node) bool {
			selector, ok := node.(*ast.SelectorExpr)
			if !ok || selector.Sel.Name != "Host" && selector.Sel.Name != "Hostname" {
				return true
			}
			base, ok := ast.Unparen(selector.X).(*ast.Ident)
			if !ok {
				return true
			}
			object, ok := t.info.Uses[base].(*types.Var)
			if ok && isURLType(object.Type()) && t.inCondition(selector) {
				checked[object] = true
			}
			return true
		},
	)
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
