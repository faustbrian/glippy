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
				"Conversions to the html/template types HTML, HTMLAttr, JS, JSStr, CSS, URL, and Srcset are reported when the operand derives from a *http.Request parameter of the function or of a function literal inside it, followed as in path-traversal-flow. A value passed through template.HTMLEscapeString, html.EscapeString, url.QueryEscape, url.PathEscape, url.Values.Encode, a sanitizer method such as bluemonday's Sanitize, or any function outside fmt, strings, path, path/filepath, and net/url ends the chain, and so does a value stored in a struct field or returned from another function.",
				"Only function declarations and the function literals inside them are checked; a handler written as a function literal in a package-level variable is not.",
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
	input := newUntrustedInput(
		info,
		declaration.Type.Params,
		declaration.Body,
		taintPolicy{ends: urlEscaped},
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

// urlEscaped reports whether call escapes its input for a URL:
// url.QueryEscape, url.PathEscape, or url.Values.Encode, whose results
// cannot close an attribute or start markup.
func urlEscaped(_ *untrustedInput, _ *ast.CallExpr, function *types.Func) bool {
	if function.Pkg() == nil || function.Pkg().Path() != "net/url" {
		return false
	}
	switch function.Name() {
	case "QueryEscape", "PathEscape":
		return true
	case "Encode":
		signature, _ := function.Type().(*types.Signature)
		named, _ := types.Unalias(signature.Recv().Type()).(*types.Named)
		return named != nil && named.Obj().Name() == "Values"
	}
	return false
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
			"A call is not reported when the last Content-Type the function sets on the same writer variable before it, through Header().Set or Add, a local assigned once from Header(), or an index assignment on the header, is a constant plain type: text/plain, text/csv, application/json, application/octet-stream, or a shell script type. A Content-Type set after a WriteHeader or Write on that writer has no effect and is ignored. Other types, including image/svg+xml, XML types, and an empty value, are reported, since a browser can run script from them. Statements are read in source order and branches are not followed; a Content-Type set through a helper or a non-constant value is not seen.",
			"Only function declarations and the function literals inside them are checked; a handler written as a function literal in a package-level variable is not.",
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

// plainContentTypes are the media types text/template output may be
// served as without a browser rendering it as markup or script.
var plainContentTypes = map[string]bool{
	"text/plain": true,
	"text/csv": true,
	"application/json": true,
	"application/octet-stream": true,
	"application/x-sh": true,
	"application/x-shellscript": true,
	"text/x-shellscript": true,
}

// plainContentTypeBefore reports whether the last Content-Type that body
// sets on call's writer before call, and before any WriteHeader or Write
// on that writer freezes the header, is a constant plain media type. The
// header is set through w.Header().Set or Add, a local assigned once from
// w.Header(), or an index assignment such as
// w.Header()["Content-Type"] = []string{"text/plain"}. Statements are read
// in source order; branches are not followed.
func plainContentTypeBefore(info *types.Info, body *ast.BlockStmt, call *ast.CallExpr) bool {
	writer, ok := ast.Unparen(call.Args[0]).(*ast.Ident)
	if !ok {
		return false
	}
	object := info.Uses[writer]
	header := func(expression ast.Expr) bool {
		expression = ast.Unparen(expression)
		if identifier, ok := expression.(*ast.Ident); ok {
			value := singleBodyAssignment(info, body, info.Uses[identifier])
			if value == nil {
				return false
			}
			expression = ast.Unparen(value)
		}
		getter, ok := expression.(*ast.CallExpr)
		if !ok || len(getter.Args) != 0 {
			return false
		}
		selector, ok := ast.Unparen(getter.Fun).(*ast.SelectorExpr)
		if !ok || selector.Sel.Name != "Header" {
			return false
		}
		base, ok := ast.Unparen(selector.X).(*ast.Ident)
		return ok && info.Uses[base] == object
	}
	contentType := func(key ast.Expr) bool {
		value := info.Types[key].Value
		return value != nil &&
			value.Kind() == constant.String &&
			strings.EqualFold(constant.StringVal(value), "Content-Type")
	}
	var last ast.Expr
	frozen := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if frozen || node == nil || node.Pos() >= call.Pos() {
				return false
			}
			switch current := node.(type) {
			case *ast.CallExpr:
				method, ok := ast.Unparen(current.Fun).(*ast.SelectorExpr)
				if !ok {
					return true
				}
				switch method.Sel.Name {
				case "WriteHeader", "Write":
					base, ok := ast.Unparen(method.X).(*ast.Ident)
					frozen = ok && info.Uses[base] == object
				case "Set", "Add":
					if len(current.Args) == 2 &&
						header(method.X) &&
						contentType(current.Args[0]) {
						last = current.Args[1]
					}
				}
			case *ast.AssignStmt:
				for index, target := range current.Lhs {
					indexed, ok := ast.Unparen(target).(*ast.IndexExpr)
					if !ok ||
						len(current.Lhs) != len(current.Rhs) ||
						!header(indexed.X) ||
						!contentType(indexed.Index) {
						continue
					}
					last = nil
					if values, ok := ast.Unparen(
						current.Rhs[index],
					).(*ast.CompositeLit);
						ok && len(values.Elts) > 0 {
						last = values.Elts[0]
					}
				}
			}
			return !frozen
		},
	)
	if last == nil {
		return false
	}
	value := info.Types[last].Value
	if value == nil || value.Kind() != constant.String {
		return false
	}
	media, _, _ := strings.Cut(constant.StringVal(value), ";")
	return plainContentTypes[strings.ToLower(strings.TrimSpace(media))]
}

// singleBodyAssignment returns the value of the only assignment to a local
// variable in body, counting its declaration, or nil.
func singleBodyAssignment(info *types.Info, body *ast.BlockStmt, object types.Object) ast.Expr {
	if object == nil {
		return nil
	}
	var value ast.Expr
	count := 0
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch current := node.(type) {
			case *ast.AssignStmt:
				for index, target := range current.Lhs {
					identifier, ok := ast.Unparen(target).(*ast.Ident)
					if ok && info.ObjectOf(identifier) == object {
						count++
						if len(current.Rhs) == len(current.Lhs) {
							value = current.Rhs[index]
						}
					}
				}
			case *ast.ValueSpec:
				for index, name := range current.Names {
					if info.Defs[name] == object {
						count++
						if len(current.Values) == len(current.Names) {
							value = current.Values[index]
						}
					}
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
		"A regular expression compiled from an HTTP request lets the client choose what is compiled and matched. Go's regexp runs in linear time, so there is no catastrophic backtracking, but compiling and matching are not free. Counted repetition expands the program: a 9 KB pattern of repeated \\pL{1000} compiles for about 0.4 seconds and allocates about 240 MB, regexp/syntax accepts programs of up to about 128 MB of instructions, and matching costs time in proportion to the program size times the input. MustCompile panics on a pattern that does not parse; net/http recovers a panic in the handler goroutine, but one in a goroutine the handler started crashes the process. Quote request text with regexp.QuoteMeta to match it literally; a search feature that must accept patterns has to cap the pattern length or parse it with regexp/syntax and bound the program size before compiling.",
		[]NodeKind{NodeFuncDecl},
		[]string{
			"Compile, CompilePOSIX, MustCompile, and MustCompilePOSIX are reported when the pattern derives from a *http.Request parameter of the function or of a function literal inside it, followed as in path-traversal-flow, unless it passes through regexp.QuoteMeta or another function outside fmt, strings, path, path/filepath, and net/url.",
			"MustCompile with a non-constant pattern that does not come from a request, such as one built from configuration, is not reported here; the restriction rule undocumented-must-call reports runtime Must calls that lack a Panic: comment.",
			"Only function declarations and the function literals inside them are checked; a handler written as a function literal in a package-level variable is not.",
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
