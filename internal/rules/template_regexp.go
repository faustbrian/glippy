package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"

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

type unsafeTemplateConversionRule struct{}

// NewUnsafeTemplateConversionRule constructs the rule for non-constant
// values converted to html/template's trusted content types.
func NewUnsafeTemplateConversionRule() Rule {
	return unsafeTemplateConversionRule{}
}

func (unsafeTemplateConversionRule) Metadata() Metadata {
	return securityMetadata(
		"unsafe-template-conversion",
		"detects non-constant values converted to html/template's trusted content types",
		"html/template escapes every value for the context it is written into, except values of its HTML, HTMLAttr, JS, JSStr, CSS, URL, and Srcset types, which it inserts unchanged because the program vouches for them. Converting a non-constant string to one of these types switches the escaping off for that value, so any user-controlled part of it can inject script: cross-site scripting. Keep the value a plain string so the template escapes it, or build the trusted fragment only from constants and values escaped with template.HTMLEscapeString or its relatives.",
		[]NodeKind{NodeCallExpr},
		[]string{
			"Conversions to the html/template types HTML, HTMLAttr, JS, JSStr, CSS, URL, and Srcset whose operand is not a constant are reported, whatever the operand's source; a value already escaped, such as the result of template.HTMLEscapeString, is still reported and needs a suppression.",
			"Test files are not reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Let the template escape the value",
			Incorrect: "data := map[string]any{\"Bio\": template.HTML(user.Bio)}",
			Correct: "data := map[string]any{\"Bio\": user.Bio}",
		},
	)
}

func (unsafeTemplateConversionRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"unsafe-template-conversion requires a call expression and type information",
		)
	}
	if isTestSourceFile(ctx) || len(call.Args) != 1 {
		return nil, nil
	}
	info := ctx.Info()
	conversion := info.Types[call.Fun]
	if !conversion.IsType() {
		return nil, nil
	}
	named, _ := types.Unalias(conversion.Type).(*types.Named)
	if named == nil ||
		named.Obj().Pkg() == nil ||
		named.Obj().Pkg().Path() != "html/template" ||
		!trustedTemplateTypes[named.Obj().Name()] ||
		info.Types[call.Args[0]].Value != nil {
		return nil, nil
	}
	range_, err := ctx.Range(call)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "unsafe-template-conversion",
			Message: fmt.Sprintf(
				"converting a non-constant value to template.%s switches off html/template's escaping for it",
				named.Obj().Name(),
			),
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
		"text/template never escapes its output. Rendering it into an http.ResponseWriter serves every value exactly as written, so a value containing markup or script becomes part of the page: cross-site scripting. html/template has the same API and escapes each value for its context; use it for anything a browser renders. text/template remains right for plain text, email bodies, and code generation that are not served as HTML.",
		[]NodeKind{NodeCallExpr},
		[]string{
			"Only Execute and ExecuteTemplate of text/template's *Template whose writer argument has the static type http.ResponseWriter are reported; a response written through a wrapper, a buffer, or an io.Writer variable is not.",
			"A response whose Content-Type is set to text/plain or another non-HTML type is still reported and needs a suppression.",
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
	call, ok := node.(*ast.CallExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"text-template-response requires a call expression and type information",
		)
	}
	if isTestSourceFile(ctx) || len(call.Args) < 2 {
		return nil, nil
	}
	info := ctx.Info()
	function, _ := typeutil.Callee(info, call).(*types.Func)
	if function == nil ||
		function.Pkg() == nil ||
		function.Pkg().Path() != "text/template" ||
		function.Name() != "Execute" && function.Name() != "ExecuteTemplate" {
		return nil, nil
	}
	signature, _ := function.Type().(*types.Signature)
	if signature == nil || signature.Recv() == nil {
		return nil, nil
	}
	writer, _ := types.Unalias(info.TypeOf(call.Args[0])).(*types.Named)
	if writer == nil ||
		writer.Obj().Pkg() == nil ||
		writer.Obj().Pkg().Path() != "net/http" ||
		writer.Obj().Name() != "ResponseWriter" {
		return nil, nil
	}
	range_, err := ctx.Range(call)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "text-template-response",
			Message: "text/template output is written to an HTTP response without any escaping",
			Range: range_,
			Help: "render HTML with html/template, which escapes each value for its context",
		},
	}, nil
}

type dynamicRegexpRule struct{}

// NewDynamicRegexpRule constructs the rule for regular expressions compiled
// from runtime input in ways that panic or let a client choose the pattern.
func NewDynamicRegexpRule() Rule {
	return dynamicRegexpRule{}
}

func (dynamicRegexpRule) Metadata() Metadata {
	return securityMetadata(
		"dynamic-regexp",
		"detects regexp.MustCompile on non-constant patterns and patterns taken from requests",
		"regexp.MustCompile panics when the pattern does not parse, which is right for a constant pattern checked at startup and wrong for one built at run time, where a bad value takes down the goroutine or the process. Use regexp.Compile and handle the error. A pattern taken from an HTTP request is worse: the client chooses what is matched, and although Go's regexp runs in linear time, a large or deeply repeated pattern still costs memory and CPU to compile and run. Quote request text with regexp.QuoteMeta to match it literally.",
		[]NodeKind{NodeFuncDecl},
		[]string{
			"MustCompile and MustCompilePOSIX with a non-constant pattern are reported in function bodies; package-level variables are initialized once at startup and are not reported, nor are patterns concatenated only from constants and regexp.QuoteMeta results, which always parse.",
			"Compile and CompilePOSIX are reported when the pattern derives from a *http.Request parameter of the function or of a function literal inside it, followed as in path-traversal, unless it passes through regexp.QuoteMeta.",
			"The restriction rule undocumented-must-call also reports runtime Must calls that lack a Panic: comment; both can report one call.",
			"Test files are not reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Compile runtime patterns and handle the error",
			Incorrect: "pattern := regexp.MustCompile(settings.Filter)",
			Correct: "pattern, err := regexp.Compile(settings.Filter)\nif err != nil {\n\treturn fmt.Errorf(\"filter: %w\", err)\n}",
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
	var input *untrustedInput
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
			pattern := call.Args[0]
			var finding Finding
			switch function.Name() {
			case "MustCompile", "MustCompilePOSIX":
				if quotedPattern(info, pattern) {
					return true
				}
				finding = Finding{
					MessageKey: "dynamic-must-compile",
					Message: "regexp." +
						function.Name() +
						" panics if the runtime pattern does not parse",
					Help: "use regexp.Compile and handle the error",
				}
			case "Compile", "CompilePOSIX":
				if input == nil {
					input = newUntrustedInput(
						info,
						declaration.Type.Params,
						declaration.Body,
						noValidation,
					)
				}
				if input.kind(pattern) & taintRequest == 0 {
					return true
				}
				finding = Finding{
					MessageKey: "request-pattern",
					Message: "the regular expression is taken from the request, so the client chooses what is compiled and matched",
					Help: "quote the request text with regexp.QuoteMeta to match it literally",
				}
			default:
				return true
			}
			range_, err := ctx.Range(call)
			if err != nil {
				failure = err
				return false
			}
			finding.Range = range_
			findings = append(findings, finding)
			return true
		},
	)
	if failure != nil {
		return nil, failure
	}
	return findings, nil
}

// quotedPattern reports whether pattern is a constant or a concatenation of
// constants and regexp.QuoteMeta results, which always parses.
func quotedPattern(info *types.Info, pattern ast.Expr) bool {
	pattern = ast.Unparen(pattern)
	if info.Types[pattern].Value != nil {
		return true
	}
	switch current := pattern.(type) {
	case *ast.BinaryExpr:
		return current.Op == token.ADD &&
			quotedPattern(info, current.X) &&
			quotedPattern(info, current.Y)
	case *ast.CallExpr:
		function, _ := typeutil.Callee(info, current).(*types.Func)
		return function != nil &&
			function.Pkg() != nil &&
			function.Pkg().Path() == "regexp" &&
			function.Name() == "QuoteMeta"
	}
	return false
}

// noValidation accepts no call as a check; regexp.QuoteMeta already ends the
// chain because untrustedInput does not follow values through package regexp.
func noValidation(*types.Func) bool {
	return false
}
