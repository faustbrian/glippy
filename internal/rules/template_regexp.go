package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/types"
	"strings"

	"golang.org/x/tools/go/types/typeutil"
)

var trustedTemplateTypes = map[string]bool{
	"HTML": true,
	"HTMLAttr": true,
	"JS": true,
	"JSStr": true,
	"CSS": true,
	"URL": true,
	"Srcset": true,
}

type unsafeTemplateConversionRule struct {
	// request selects request-template-conversion, which reports only
	// operands derived from request input.
	request bool
}

// NewUnsafeTemplateConversionRule constructs the opt-in rule for
// non-constant values converted to html/template's trusted content types.
func NewUnsafeTemplateConversionRule() Rule {
	return unsafeTemplateConversionRule{}
}

// NewRequestTemplateConversionRule constructs the rule for request input
// converted to html/template's trusted content types.
func NewRequestTemplateConversionRule() Rule {
	return unsafeTemplateConversionRule{request: true}
}

const templateConversionDocumentation = "html/template escapes every value for the context it is written into, except values of its HTML, HTMLAttr, JS, JSStr, CSS, URL, and Srcset types, which it inserts unchanged because the program vouches for them. Converting a string to one of these types switches the escaping off for that value, so any user-controlled part of it can inject script: cross-site scripting. Keep the value a plain string so the template escapes it, or build the trusted fragment only from constants and values escaped with template.HTMLEscapeString or its relatives."

func (rule unsafeTemplateConversionRule) Metadata() Metadata {
	if rule.request {
		return securityMetadata(
			"request-template-conversion",
			"detects request input converted to html/template's trusted content types",
			templateConversionDocumentation,
			[]NodeKind{NodeFuncDecl},
			[]string{
				"Conversions to the html/template types HTML, HTMLAttr, JS, JSStr, CSS, URL, and Srcset are reported when the operand derives from a *http.Request parameter of the function or of a function literal inside it, followed as in path-traversal-flow. A value passed through template.HTMLEscapeString, a sanitizer method such as bluemonday's Sanitize, or any function outside fmt, strings, path, path/filepath, and net/url ends the chain, and so does a value stored in a struct field or returned from another function.",
				"A conversion whose operand already has the target type is not reported.",
				"unsafe-template-conversion also reports these conversions; enabling both reports such a call twice.",
				"Test files are not reported.",
				"Generated files and packages with type errors are excluded.",
			},
			Example{
				Title: "Let the template escape the request value",
				Incorrect: "data := map[string]any{\"Bio\": template.HTML(r.FormValue(\"bio\"))}",
				Correct: "data := map[string]any{\"Bio\": r.FormValue(\"bio\")}",
			},
		)
	}
	metadata := securityMetadata(
		"unsafe-template-conversion",
		"detects non-constant values converted to html/template's trusted content types",
		templateConversionDocumentation,
		[]NodeKind{NodeCallExpr},
		[]string{
			"Conversions to the html/template types HTML, HTMLAttr, JS, JSStr, CSS, URL, and Srcset whose operand is not a constant are reported, whatever the operand's source; a value already escaped, such as the result of template.HTMLEscapeString or a sanitizer, is still reported and needs a suppression. request-template-conversion is the default-reachable form for request input.",
			"A conversion whose operand already has the target type is not reported.",
			"Test files are not reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Let the template escape the value",
			Incorrect: "data := map[string]any{\"Bio\": template.HTML(user.Bio)}",
			Correct: "data := map[string]any{\"Bio\": user.Bio}",
		},
	)
	metadata.Presets = []Preset{PresetRestriction}
	return metadata
}

func (rule unsafeTemplateConversionRule) RunTypes(
	ctx *TypesContext,
	node ast.Node,
) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("%s requires type information", rule.Metadata().ID)
	}
	info := ctx.Info()
	if !rule.request {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return nil, fmt.Errorf(
				"unsafe-template-conversion requires a call expression",
			)
		}
		if isTestSourceFile(ctx) {
			return nil, nil
		}
		name := trustedTemplateConversion(info, call)
		if name == "" || info.Types[call.Args[0]].Value != nil {
			return nil, nil
		}
		return templateConversionFinding(ctx, call, name, "unsafe-template-conversion")
	}
	declaration, ok := node.(*ast.FuncDecl)
	if !ok {
		return nil, fmt.Errorf(
			"request-template-conversion requires a function declaration",
		)
	}
	if declaration.Body == nil ||
		isTestSourceFile(ctx) ||
		!hasUntrustedSources(info, declaration.Type.Params, declaration.Body) {
		return nil, nil
	}
	input := newUntrustedInput(info, declaration.Type.Params, declaration.Body, taintPolicy{})
	findings := make([]Finding, 0)
	var failure error
	ast.Inspect(
		declaration.Body,
		func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok || failure != nil {
				return failure == nil
			}
			name := trustedTemplateConversion(info, call)
			if name == "" ||
				input.kind(call.Args[0]) & (taintRequest | taintRequestPath) == 0 {
				return true
			}
			found, err := templateConversionFinding(
				ctx,
				call,
				name,
				"request-template-conversion",
			)
			if err != nil {
				failure = err
				return false
			}
			findings = append(findings, found...)
			return true
		},
	)
	if failure != nil {
		return nil, failure
	}
	return findings, nil
}

// trustedTemplateConversion returns the html/template type a one-argument
// conversion targets, or "" when call is not such a conversion or its
// operand already has that type.
func trustedTemplateConversion(info *types.Info, call *ast.CallExpr) string {
	conversion := info.Types[call.Fun]
	if !conversion.IsType() || len(call.Args) != 1 {
		return ""
	}
	named, _ := types.Unalias(conversion.Type).(*types.Named)
	if named == nil ||
		named.Obj().Pkg() == nil ||
		named.Obj().Pkg().Path() != "html/template" ||
		!trustedTemplateTypes[named.Obj().Name()] ||
		types.Identical(info.TypeOf(call.Args[0]), named) {
		return ""
	}
	return named.Obj().Name()
}

func templateConversionFinding(
	ctx *TypesContext,
	call *ast.CallExpr,
	name string,
	key string,
) ([]Finding, error) {
	range_, err := ctx.Range(call)
	if err != nil {
		return nil, err
	}
	message := fmt.Sprintf(
		"converting a non-constant value to template.%s switches off html/template's escaping for it",
		name,
	)
	if key == "request-template-conversion" {
		message = fmt.Sprintf(
			"converting request input to template.%s switches off html/template's escaping for it",
			name,
		)
	}
	return []Finding{
		{
			MessageKey: key,
			Message: message,
			Range: range_,
			Help: "pass the plain string so the template escapes it, or build the fragment only from constants and escaped values",
		},
	}, nil
}

type textTemplateResponseRule struct{}

// NewTextTemplateResponseRule constructs the rule for text/template output
// written to an HTTP response.
func NewTextTemplateResponseRule() Rule {
	return textTemplateResponseRule{}
}

func (textTemplateResponseRule) Metadata() Metadata {
	return securityMetadata(
		"text-template-response",
		"detects text/template output written to an HTTP response",
		"text/template never escapes its output. Rendering it into an http.ResponseWriter serves every value exactly as written, and without a Content-Type the server sniffs HTML from the output, so a value containing markup or script becomes part of the page: cross-site scripting. html/template has the same API and escapes each value for its context; use it for anything a browser renders. text/template remains right for plain text, email bodies, and code generation that are not served as HTML.",
		[]NodeKind{NodeFuncDecl},
		[]string{
			"Only Execute and ExecuteTemplate of text/template's *Template whose writer argument has the static type http.ResponseWriter are reported; a response written through a wrapper, a buffer, or an io.Writer variable is not.",
			"A call is not reported when the same writer variable's Header().Set or Header().Add sets Content-Type earlier in the function to a constant without html, such as text/plain or application/json. A Content-Type set through a stored header map, a helper, or a non-constant value is not seen.",
			"Test files are not reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Render HTML with html/template",
			Incorrect: "page := texttemplate.Must(texttemplate.New(\"page\").Parse(source))\npage.Execute(w, data)",
			Correct: "page := template.Must(template.New(\"page\").Parse(source)) // html/template\npage.Execute(w, data)",
		},
	)
}

func (textTemplateResponseRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	declaration, ok := node.(*ast.FuncDecl)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"text-template-response requires a function declaration and type information",
		)
	}
	if declaration.Body == nil || isTestSourceFile(ctx) {
		return nil, nil
	}
	info := ctx.Info()
	findings := make([]Finding, 0)
	var failure error
	ast.Inspect(
		declaration.Body,
		func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok || failure != nil {
				return failure == nil
			}
			if !textTemplateResponse(info, call) ||
				plainContentTypeBefore(info, declaration.Body, call) {
				return true
			}
			range_, err := ctx.Range(call)
			if err != nil {
				failure = err
				return false
			}
			findings = append(
				findings,
				Finding{
					MessageKey: "text-template-response",
					Message: "text/template output is written to an HTTP response without any escaping",
					Range: range_,
					Help: "render HTML with html/template, which escapes each value for its context",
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

// textTemplateResponse reports whether call is text/template's Execute or
// ExecuteTemplate with a writer of static type http.ResponseWriter.
func textTemplateResponse(info *types.Info, call *ast.CallExpr) bool {
	function, _ := typeutil.Callee(info, call).(*types.Func)
	if function == nil ||
		function.Pkg() == nil ||
		function.Pkg().Path() != "text/template" ||
		function.Name() != "Execute" && function.Name() != "ExecuteTemplate" ||
		len(call.Args) < 2 {
		return false
	}
	signature, _ := function.Type().(*types.Signature)
	if signature == nil || signature.Recv() == nil {
		return false
	}
	writer, _ := types.Unalias(info.TypeOf(call.Args[0])).(*types.Named)
	return writer != nil &&
		writer.Obj().Pkg() != nil &&
		writer.Obj().Pkg().Path() == "net/http" &&
		writer.Obj().Name() == "ResponseWriter"
}

// plainContentTypeBefore reports whether body, before call, sets the
// Content-Type of call's writer variable through Header().Set or
// Header().Add to a constant that does not contain html.
func plainContentTypeBefore(info *types.Info, body *ast.BlockStmt, call *ast.CallExpr) bool {
	writer, ok := ast.Unparen(call.Args[0]).(*ast.Ident)
	if !ok {
		return false
	}
	object := info.Uses[writer]
	found := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			set, ok := node.(*ast.CallExpr)
			if found || !ok || set.End() > call.Pos() || len(set.Args) != 2 {
				return !found
			}
			method, ok := ast.Unparen(set.Fun).(*ast.SelectorExpr)
			if !ok || method.Sel.Name != "Set" && method.Sel.Name != "Add" {
				return true
			}
			header, ok := ast.Unparen(method.X).(*ast.CallExpr)
			if !ok || len(header.Args) != 0 {
				return true
			}
			getter, ok := ast.Unparen(header.Fun).(*ast.SelectorExpr)
			if !ok || getter.Sel.Name != "Header" {
				return true
			}
			base, ok := ast.Unparen(getter.X).(*ast.Ident)
			key := info.Types[set.Args[0]].Value
			value := info.Types[set.Args[1]].Value
			found = ok &&
				info.Uses[base] == object &&
				key != nil &&
				value != nil &&
				key.Kind() == constant.String &&
				value.Kind() == constant.String &&
				strings.EqualFold(constant.StringVal(key), "Content-Type") &&
				!strings.Contains(
					strings.ToLower(constant.StringVal(value)),
					"html",
				)
			return !found
		},
	)
	return found
}

type dynamicRegexpRule struct{}

// NewDynamicRegexpRule constructs the rule for regular expressions compiled
// from patterns a client chooses.
func NewDynamicRegexpRule() Rule {
	return dynamicRegexpRule{}
}

func (dynamicRegexpRule) Metadata() Metadata {
	return securityMetadata(
		"dynamic-regexp",
		"detects regular expressions compiled from patterns taken from requests",
		"A regular expression compiled from an HTTP request lets the client choose what is compiled and matched. Go's regexp runs in linear time, so there is no catastrophic backtracking, but compiling is not free: regexp/syntax accepts compiled programs of up to about 128 MB (its maxSize), and a short pattern with nested counted repetition can expand close to that, so one request can make the process allocate that much memory and spend the CPU to build it, and MustCompile panics on a pattern that does not parse. Quote request text with regexp.QuoteMeta to match it literally.",
		[]NodeKind{NodeFuncDecl},
		[]string{
			"Compile, CompilePOSIX, MustCompile, and MustCompilePOSIX are reported when the pattern derives from a *http.Request parameter of the function or of a function literal inside it, followed as in path-traversal-flow, unless it passes through regexp.QuoteMeta or another function outside fmt, strings, path, path/filepath, and net/url.",
			"MustCompile with a non-constant pattern that does not come from a request, such as one built from configuration, is not reported here; the restriction rule undocumented-must-call reports runtime Must calls that lack a Panic: comment.",
			"Test files are not reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Match request text literally",
			Incorrect: "pattern, err := regexp.Compile(r.FormValue(\"q\"))",
			Correct: "pattern, err := regexp.Compile(regexp.QuoteMeta(r.FormValue(\"q\")))",
		},
	)
}

func (dynamicRegexpRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	declaration, ok := node.(*ast.FuncDecl)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"dynamic-regexp requires a function declaration and type information",
		)
	}
	if declaration.Body == nil || isTestSourceFile(ctx) {
		return nil, nil
	}
	info := ctx.Info()
	if !hasUntrustedSources(info, declaration.Type.Params, declaration.Body) {
		return nil, nil
	}
	input := newUntrustedInput(info, declaration.Type.Params, declaration.Body, taintPolicy{})
	findings := make([]Finding, 0)
	var failure error
	ast.Inspect(
		declaration.Body,
		func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok || failure != nil || len(call.Args) != 1 {
				return failure == nil
			}
			function, _ := typeutil.Callee(info, call).(*types.Func)
			if function == nil ||
				function.Pkg() == nil ||
				function.Pkg().Path() != "regexp" {
				return true
			}
			switch function.Name() {
			case "Compile", "CompilePOSIX", "MustCompile", "MustCompilePOSIX":
			default:
				return true
			}
			if input.kind(call.Args[0]) & (taintRequest | taintRequestPath) == 0 {
				return true
			}
			range_, err := ctx.Range(call)
			if err != nil {
				failure = err
				return false
			}
			findings = append(
				findings,
				Finding{
					MessageKey: "request-pattern",
					Message: "the regular expression is taken from the request, so the client chooses what is compiled and matched",
					Range: range_,
					Help: "quote the request text with regexp.QuoteMeta to match it literally",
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
