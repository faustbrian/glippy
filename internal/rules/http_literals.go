package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"slices"
	"strconv"
)

type httpMethodLiteralRule struct{}

const useHTTPMethodConstantFix = "use-http-method-constant"

// NewHTTPMethodLiteralRule constructs the rule for HTTP method names written
// as string literals where net/http takes or compares a method.
func NewHTTPMethodLiteralRule() Rule {
	return httpMethodLiteralRule{}
}

// laterHTTPStatusNames maps the codes net/http names that Staticcheck's
// ST1013 table lacks. usestdlibvars reports them, so the sites it adds use
// them too, while the ST1013 helper arguments keep Staticcheck's table.
var laterHTTPStatusNames = map[int64]string{
	103: "StatusEarlyHints",
	421: "StatusMisdirectedRequest",
	425: "StatusTooEarly",
}

// httpMethodNames maps the methods net/http names to their constants.
var httpMethodNames = map[string]string{
	"GET": "MethodGet",
	"HEAD": "MethodHead",
	"POST": "MethodPost",
	"PUT": "MethodPut",
	"PATCH": "MethodPatch",
	"DELETE": "MethodDelete",
	"CONNECT": "MethodConnect",
	"OPTIONS": "MethodOptions",
	"TRACE": "MethodTrace",
}

func (httpStatusLiteralRule) Metadata() Metadata {
	metadata := styleMetadata(
		"http-status-literal",
		"detects numeric HTTP status codes where net/http takes or compares a status",
		"http.Error, http.Redirect, http.StatusText, http.RedirectHandler and a ResponseWriter's WriteHeader take a status code, and http.Response.StatusCode and httptest.ResponseRecorder.Code hold one. Writing it as a number such as 422 makes readers look it up; the net/http constant such as http.StatusUnprocessableEntity names it. Staticcheck reports the helper arguments as ST1013; usestdlibvars v1.29.0 also reports WriteHeader, the StatusCode and Code fields in composite literals, == and != comparisons, and switch cases, which this rule covers too.",
		RequireTypes,
		[]NodeKind{NodeCallExpr, NodeCompositeLit, NodeBinaryExpr, NodeSwitchStmt},
		[]string{
			"Codes in allowed-codes are not reported; the default, 200, 400, 404, and 500, matches Staticcheck's default http_status_code_whitelist. An empty list reports every code, as usestdlibvars does.",
			"Only an integer literal, optionally parenthesized or behind a unary plus, is reported, and only for codes that have a net/http constant. The helper arguments use Staticcheck's ST1013 table, which lacks 103, 421 and 425; the WriteHeader, field, comparison and switch sites also report those, as usestdlibvars does.",
			"WriteHeader counts when it takes one int and its receiver has a Header method returning http.Header, as every http.ResponseWriter does. The fields count only as net/http's Response.StatusCode and httptest's ResponseRecorder.Code, not as same-named fields of other types.",
			"The fix is withheld when net/http is dot-imported or its package name is shadowed at the literal.",
		},
		Example{
			Title: "Name the status",
			Incorrect: "w.WriteHeader(201)",
			Correct: "w.WriteHeader(http.StatusCreated)",
		},
	)
	allowedCodesDefault := StringsOption(slices.Clone(defaultAllowedHTTPStatusCodes))
	metadata.Options = []OptionMetadata{
		{
			Name: "allowed-codes",
			Summary: "decimal status codes that may be written as numbers, like Staticcheck's http_status_code_whitelist",
			Kind: OptionStrings,
			Default: &allowedCodesDefault,
		},
	}
	metadata.Fixes = []FixMetadata{
		{
			Name: useHTTPStatusConstantFix,
			Description: "replace the number with the net/http constant",
			Safety: FixSafe,
		},
	}
	return metadata
}

func (httpStatusLiteralRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("http-status-literal requires type information")
	}
	var sites []httpLiteralSite
	switch node := node.(type) {
	case *ast.CallExpr:
		sites = httpStatusCallSites(ctx.Info(), node)
	case *ast.CompositeLit:
		sites = keyedFieldValues(ctx.Info(), node, isHTTPStatusField)
	case *ast.BinaryExpr:
		sites = comparedFieldValues(ctx.Info(), node, isHTTPStatusField)
	case *ast.SwitchStmt:
		sites = switchedFieldValues(ctx.Info(), node, isHTTPStatusField)
	default:
		return nil, fmt.Errorf(
			"http-status-literal requires a call, composite literal, comparison or switch",
		)
	}
	var findings []Finding
	var allowed []string
	for _, site := range sites {
		operand := site.value
		if unary, ok := operand.(*ast.UnaryExpr); ok && unary.Op == token.ADD {
			operand = ast.Unparen(unary.X)
		}
		literal, ok := operand.(*ast.BasicLit)
		if !ok || literal.Kind != token.INT {
			continue
		}
		if allowed == nil {
			codes, err := allowedHTTPStatusCodes(ctx)
			if err != nil {
				return nil, err
			}
			allowed = codes
		}
		code, exact := constant.Int64Val(ctx.Info().Types[site.value].Value)
		name, known := httpStatusNames[code]
		if !known && !site.qualified {
			name, known = laterHTTPStatusNames[code]
		}
		if !exact || !known || slices.Contains(allowed, strconv.FormatInt(code, 10)) {
			continue
		}
		finding, err := httpConstantFinding(
			ctx,
			site,
			name,
			"http-status-literal",
			fmt.Sprintf("numeric literal %d", code),
			useHTTPStatusConstantFix,
		)
		if err != nil {
			return nil, err
		}
		findings = append(findings, finding)
	}
	return findings, nil
}

func (httpMethodLiteralRule) Metadata() Metadata {
	metadata := styleMetadata(
		"http-method-literal",
		"detects HTTP method names written as strings where net/http takes or compares a method",
		"http.NewRequest, http.NewRequestWithContext and httptest.NewRequest take a method, and http.Request.Method holds one. Writing it as a string such as \"POST\" risks a typo that compiles; the net/http constant such as http.MethodPost cannot be misspelled and names the intent. The rule follows usestdlibvars v1.29.0's http-method check: the method argument, the Method field in a composite literal, == and != comparisons with the field, and switch cases on it.",
		RequireTypes,
		[]NodeKind{NodeCallExpr, NodeCompositeLit, NodeBinaryExpr, NodeSwitchStmt},
		[]string{
			"Only a string literal, optionally parenthesized, whose value is exactly one of the nine methods net/http names is reported. usestdlibvars also suggests http.MethodGet for \"get\", but methods are case-sensitive, so that rewrite would change the request; the rule leaves other spellings alone.",
			"The field counts only as net/http's Request.Method, not as a same-named field of another type.",
			"The fix is withheld when net/http is dot-imported or its package name is shadowed at the literal.",
		},
		Example{
			Title: "Name the method",
			Incorrect: "request, err := http.NewRequest(\"POST\", url, body)",
			Correct: "request, err := http.NewRequest(http.MethodPost, url, body)",
		},
	)
	metadata.Fixes = []FixMetadata{
		{
			Name: useHTTPMethodConstantFix,
			Description: "replace the string with the net/http constant",
			Safety: FixSafe,
		},
	}
	return metadata
}

func (httpMethodLiteralRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("http-method-literal requires type information")
	}
	var sites []httpLiteralSite
	switch node := node.(type) {
	case *ast.CallExpr:
		sites = httpMethodCallSites(ctx.Info(), node)
	case *ast.CompositeLit:
		sites = keyedFieldValues(ctx.Info(), node, isHTTPMethodField)
	case *ast.BinaryExpr:
		sites = comparedFieldValues(ctx.Info(), node, isHTTPMethodField)
	case *ast.SwitchStmt:
		sites = switchedFieldValues(ctx.Info(), node, isHTTPMethodField)
	default:
		return nil, fmt.Errorf(
			"http-method-literal requires a call, composite literal, comparison or switch",
		)
	}
	var findings []Finding
	for _, site := range sites {
		literal, ok := site.value.(*ast.BasicLit)
		if !ok || literal.Kind != token.STRING {
			continue
		}
		name, known := httpMethodNames[constant.StringVal(ctx.Info().Types[literal].Value)]
		if !known {
			continue
		}
		finding, err := httpConstantFinding(
			ctx,
			site,
			name,
			"http-method-literal",
			"string literal " + literal.Value,
			useHTTPMethodConstantFix,
		)
		if err != nil {
			return nil, err
		}
		findings = append(findings, finding)
	}
	return findings, nil
}

// httpLiteralSite is a value, without its parentheses, written where
// net/http takes or compares a status or method. qualifier, when qualified is
// set, is how the call that takes it names net/http; otherwise the fix looks
// the package name up at the value.
type httpLiteralSite struct {
	value ast.Expr
	qualifier string
	// qualified reports that qualifier comes from the call, and an empty one
	// means net/http is dot-imported there.
	qualified bool
}

func newHTTPLiteralSite(written ast.Expr) httpLiteralSite {
	return httpLiteralSite{value: ast.Unparen(written)}
}

// httpStatusCallSites returns the status argument of a net/http helper or of
// a ResponseWriter's WriteHeader.
func httpStatusCallSites(info *types.Info, call *ast.CallExpr) []httpLiteralSite {
	if function := directStandardFunction(info, call.Fun, "net/http"); function != nil {
		index := map[string]int{
			"Error": 2,
			"Redirect": 3,
			"StatusText": 0,
			"RedirectHandler": 1,
		}
		position, ok := index[function.Name()]
		if !ok || position >= len(call.Args) {
			return nil
		}
		site := newHTTPLiteralSite(call.Args[position])
		site.qualified = true
		if selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr); ok {
			// directStandardFunction resolves a selector only through a package.
			site.qualifier = selector.X.(*ast.Ident).Name + "."
		}
		return []httpLiteralSite{site}
	}
	selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok || len(call.Args) != 1 || selector.Sel.Name != "WriteHeader" {
		return nil
	}
	selection := info.Selections[selector]
	if selection == nil || selection.Kind() != types.MethodVal {
		return nil
	}
	signature := selection.Obj().Type().(*types.Signature)
	if signature.Params().Len() != 1 ||
		!types.Identical(signature.Params().At(0).Type(), types.Typ[types.Int]) ||
		!hasHTTPHeaderMethod(selection.Recv()) {
		return nil
	}
	return []httpLiteralSite{newHTTPLiteralSite(call.Args[0])}
}

// hasHTTPHeaderMethod reports whether type_ has a Header method that takes
// nothing and returns http.Header, as every http.ResponseWriter does.
func hasHTTPHeaderMethod(type_ types.Type) bool {
	object, _, _ := types.LookupFieldOrMethod(type_, true, nil, "Header")
	method, ok := object.(*types.Func)
	if !ok {
		return false
	}
	signature := method.Type().(*types.Signature)
	results := signature.Results()
	if signature.Params().Len() != 0 || results.Len() != 1 {
		return false
	}
	named, ok := types.Unalias(results.At(0).Type()).(*types.Named)
	return ok &&
		named.Obj().Pkg() != nil &&
		named.Obj().Pkg().Path() == "net/http" &&
		named.Obj().Name() == "Header"
}

// httpMethodCallSites returns the method argument of http.NewRequest,
// http.NewRequestWithContext or httptest.NewRequest.
func httpMethodCallSites(info *types.Info, call *ast.CallExpr) []httpLiteralSite {
	position := -1
	switch {
	case isStandardFunction(info, call.Fun, "net/http", "NewRequest"),
		isStandardFunction(info, call.Fun, "net/http/httptest", "NewRequest"):
		position = 0
	case isStandardFunction(info, call.Fun, "net/http", "NewRequestWithContext"):
		position = 1
	}
	if position < 0 || position >= len(call.Args) {
		return nil
	}
	return []httpLiteralSite{newHTTPLiteralSite(call.Args[position])}
}

// isHTTPStatusField reports whether field is net/http's Response.StatusCode
// or httptest's ResponseRecorder.Code.
func isHTTPStatusField(field *types.Var) bool {
	return isStandardField(field, "net/http", "Response", "StatusCode") ||
		isStandardField(field, "net/http/httptest", "ResponseRecorder", "Code")
}

// isHTTPMethodField reports whether field is net/http's Request.Method.
func isHTTPMethodField(field *types.Var) bool {
	return isStandardField(field, "net/http", "Request", "Method")
}

// isStandardField reports whether field is the named field of the named
// struct type in the package at path. The callers name types that every
// supported Go release defines.
func isStandardField(field *types.Var, path, typeName, name string) bool {
	if field == nil ||
		!field.IsField() ||
		field.Name() != name ||
		field.Pkg() == nil ||
		field.Pkg().Path() != path {
		return false
	}
	structure := field.Pkg().Scope().Lookup(typeName).Type()
	object, _, _ := types.LookupFieldOrMethod(structure, false, field.Pkg(), name)
	return object == field
}

// fieldOf returns the struct field an expression selects, or nil.
func fieldOf(info *types.Info, expression ast.Expr) *types.Var {
	selector, ok := ast.Unparen(expression).(*ast.SelectorExpr)
	if !ok {
		return nil
	}
	field, _ := info.ObjectOf(selector.Sel).(*types.Var)
	return field
}

// keyedFieldValues returns the values of a composite literal's keyed
// elements whose field matches.
func keyedFieldValues(
	info *types.Info,
	literal *ast.CompositeLit,
	matches func(*types.Var) bool,
) []httpLiteralSite {
	var sites []httpLiteralSite
	for _, element := range literal.Elts {
		pair, ok := element.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		key, ok := pair.Key.(*ast.Ident)
		if !ok {
			continue
		}
		if field, _ := info.ObjectOf(key).(*types.Var); matches(field) {
			sites = append(sites, newHTTPLiteralSite(pair.Value))
		}
	}
	return sites
}

// comparedFieldValues returns the other operand of an == or != comparison
// with a matching field.
func comparedFieldValues(
	info *types.Info,
	comparison *ast.BinaryExpr,
	matches func(*types.Var) bool,
) []httpLiteralSite {
	if comparison.Op != token.EQL && comparison.Op != token.NEQ {
		return nil
	}
	switch {
	case matches(fieldOf(info, comparison.X)):
		return []httpLiteralSite{newHTTPLiteralSite(comparison.Y)}
	case matches(fieldOf(info, comparison.Y)):
		return []httpLiteralSite{newHTTPLiteralSite(comparison.X)}
	default:
		return nil
	}
}

// switchedFieldValues returns the case values of a switch on a matching
// field.
func switchedFieldValues(
	info *types.Info,
	statement *ast.SwitchStmt,
	matches func(*types.Var) bool,
) []httpLiteralSite {
	if statement.Tag == nil || !matches(fieldOf(info, statement.Tag)) {
		return nil
	}
	var sites []httpLiteralSite
	for _, clause := range statement.Body.List {
		for _, value := range clause.(*ast.CaseClause).List {
			sites = append(sites, newHTTPLiteralSite(value))
		}
	}
	return sites
}

func allowedHTTPStatusCodes(ctx *TypesContext) ([]string, error) {
	allowed, found := ctx.StringsOption("allowed-codes")
	if !found {
		return nil, fmt.Errorf("http-status-literal requires the allowed-codes option")
	}
	for _, entry := range allowed {
		if _, err := strconv.ParseInt(entry, 10, 64); err != nil {
			return nil, fmt.Errorf(
				"http-status-literal allowed-codes entry %q is not a decimal status code",
				entry,
			)
		}
	}
	return append([]string{}, allowed...), nil
}

// httpConstantFinding reports a literal that a net/http constant names and
// offers the constant, qualified as the file names net/http there.
func httpConstantFinding(
	ctx *TypesContext,
	site httpLiteralSite,
	name string,
	key string,
	written string,
	fixName string,
) (Finding, error) {
	range_, err := ctx.Range(site.value)
	if err != nil {
		return Finding{}, err
	}
	qualifier, fixable := site.qualifier, site.qualified && site.qualifier != ""
	var imports []ImportRequirement
	if !site.qualified {
		packageName, bound := importedPackageName(
			ctx,
			ctx.Syntax(),
			site.value.Pos(),
			"net/http",
			"http",
		)
		qualifier, fixable = "http.", bound
		if bound {
			qualifier = packageName + "."
			imports = []ImportRequirement{{Path: "net/http", Name: packageName}}
		}
	}
	finding := Finding{
		MessageKey: key,
		Message: fmt.Sprintf(
			"should use constant %s%s instead of %s",
			qualifier,
			name,
			written,
		),
		Range: range_,
		Help: "use " + qualifier + name,
	}
	if !fixable {
		return finding, nil
	}
	finding.Fixes = []Fix{
		{
			Name: fixName,
			Safety: FixSafe,
			Edits: []Edit{{Range: range_, NewText: qualifier + name}},
			RequiredImports: imports,
		},
	}
	return finding, nil
}
