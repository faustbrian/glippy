package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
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
		"http.Redirect to a URL read from the request, such as a next or return_to parameter, lets anyone build a link on this site that sends the visitor to a site of their choosing: an open redirect, which phishing pages use to borrow the site's name, and which can leak tokens in the URL to the other site. Redirect only to relative paths on this site, or parse the URL and compare its host with an allow list before redirecting.",
		[]NodeKind{NodeFuncDecl},
		[]string{
			"The URL argument of net/http Redirect and RedirectHandler is checked. Request input is followed as in path-traversal: from the *http.Request parameters of the function or of function literals inside it, within one function declaration.",
			"The URL counts as checked when, in a condition or in a variable a condition reads, a variable it is built from is compared with strings.EqualFold against a constant, is tested with strings.HasPrefix against a constant absolute same-origin URL such as https://example.com/, or is tested with strings.HasPrefix against / while the function also rules out // and /\\ prefixes; or when the Host, Hostname, IsAbs, Scheme, or Opaque of a *url.URL parsed from it is read in such a condition. A HasPrefix(target, \"/\") check alone does not count, because //example.com passes it. Whether the condition rejects every external URL is not verified.",
			"Test files are not reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Allow only paths on this site",
			Incorrect: "http.Redirect(w, r, r.FormValue(\"next\"), http.StatusFound)",
			Correct: "next := r.FormValue(\"next\")\ntarget, err := url.Parse(next)\nif err != nil || target.IsAbs() || target.Host != \"\" {\n\tnext = \"/\"\n}\nhttp.Redirect(w, r, next, http.StatusFound)",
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
	input := newUntrustedInput(
		info,
		declaration.Type.Params,
		declaration.Body,
		taintPolicy{checks: redirectChecks, checked: checkedRedirectURLs},
	)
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
					Help: "redirect only to relative paths, or parse the URL and compare its host with an allow list",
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

// redirectChecks returns the arguments of a call that checks a redirect
// target strongly enough: EqualFold against a constant, HasPrefix against a
// constant absolute URL, or HasPrefix against "/" when the function also
// rules out "//" and "/\" for the same variable.
func redirectChecks(t *untrustedInput, call *ast.CallExpr, function *types.Func) []ast.Expr {
	if function.Pkg() == nil || function.Pkg().Path() != "strings" || len(call.Args) != 2 {
		return nil
	}
	switch function.Name() {
	case "EqualFold":
		if t.info.Types[call.Args[1]].Value != nil {
			return call.Args[:1]
		}
		if t.info.Types[call.Args[0]].Value != nil {
			return call.Args[1:]
		}
	case "HasPrefix":
		prefix := t.info.Types[call.Args[1]].Value
		if prefix == nil || prefix.Kind() != constant.String {
			return nil
		}
		text := constant.StringVal(prefix)
		if sameOriginPrefix(text) {
			return call.Args[:1]
		}
		if text == "/" && rulesOutPrefixes(t, call.Args[0], "//", `/\`) {
			return call.Args[:1]
		}
	}
	return nil
}

// sameOriginPrefix reports whether text is an absolute http or https URL
// whose host is followed by a /, so a prefix match fixes the host.
func sameOriginPrefix(text string) bool {
	for _, scheme := range []string{"https://", "http://"} {
		if strings.HasPrefix(text, scheme) {
			return strings.Index(text[len(scheme):], "/") > 0
		}
	}
	return false
}

// rulesOutPrefixes reports whether the function tests the same variable
// with strings.HasPrefix against every one of prefixes.
func rulesOutPrefixes(t *untrustedInput, target ast.Expr, prefixes ...string) bool {
	identifier, ok := ast.Unparen(target).(*ast.Ident)
	if !ok {
		return false
	}
	object := t.info.Uses[identifier]
	seen := map[string]bool{}
	ast.Inspect(
		t.body,
		func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok || len(call.Args) != 2 {
				return true
			}
			function, _ := typeutil.Callee(t.info, call).(*types.Func)
			if function == nil ||
				function.Pkg() == nil ||
				function.Pkg().Path() != "strings" ||
				function.Name() != "HasPrefix" {
				return true
			}
			argument, ok := ast.Unparen(call.Args[0]).(*ast.Ident)
			value := t.info.Types[call.Args[1]].Value
			if ok &&
				t.info.Uses[argument] == object &&
				value != nil &&
				value.Kind() == constant.String {
				seen[constant.StringVal(value)] = true
			}
			return true
		},
	)
	for _, prefix := range prefixes {
		if !seen[prefix] {
			return false
		}
	}
	return true
}

// checkedRedirectURLs returns the *url.URL variables whose host, scheme,
// or absoluteness the function reads in a condition.
func checkedRedirectURLs(t *untrustedInput) []types.Object {
	checked := make([]types.Object, 0)
	ast.Inspect(
		t.body,
		func(node ast.Node) bool {
			selector, ok := node.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			switch selector.Sel.Name {
			case "Host", "Hostname", "IsAbs", "Scheme", "Opaque":
			default:
				return true
			}
			base, ok := ast.Unparen(selector.X).(*ast.Ident)
			if !ok {
				return true
			}
			object, ok := t.info.Uses[base].(*types.Var)
			if ok && isURLType(object.Type()) && t.inCondition(selector) {
				checked = append(checked, object)
			}
			return true
		},
	)
	return checked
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
