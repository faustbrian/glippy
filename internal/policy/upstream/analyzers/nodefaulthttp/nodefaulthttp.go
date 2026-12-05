// Package nodefaulthttp forbids process-global HTTP clients and transports.
//
// Use Analyzer for resolved DefaultClient/DefaultTransport uses. Recognized
// DefaultTransport assertions directly cloned through Clone are allowed as owned
// construction; subsequent timeout and shutdown behavior is not proved.
//
// Glippy diverges from go-analysis v1.4.0 here: an assertion assigned to a new
// local variable that is only ever cloned is also an owned clone, and a
// reference that a constant fmt format prints only with %T names its type and
// is not a use.
//
// Analyzer descriptors and Rule metadata are exported mutable records. Configure
// before execution and do not mutate descriptors or shared metadata concurrently.
// Checks use supplied syntax/types; package loading and policy enforcement belong
// to the caller or driver, not this package.
package nodefaulthttp

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"strings"

	shared "github.com/faustbrian/glippy/internal/policy/upstream/analysis"
	"golang.org/x/tools/go/analysis"
)

const ruleID = "http/no-default-client"

var forbiddenVariables = map[string]struct{}{"DefaultClient": {}, "DefaultTransport": {}}

// Rule is the stable metadata for HTTP lifecycle ownership policy.
var Rule = shared.Rule{
	ID: ruleID,
	Category: shared.CategoryHTTP,
	Severity: shared.SeverityError,
	DefaultStatus: shared.StatusAdvisory,
	Rationale: "Process-global HTTP defaults hide connection, timeout, and shutdown ownership.",
	Remediation: "Construct and inject an explicit http.Client and cloned transport with reviewed timeouts.",
	IntroducedVersion: "0.1.0",
	Configuration: shared.ConfigurationSchema{},
}

// Analyzer reports references to net/http's process-global defaults.
var Analyzer = &analysis.Analyzer{
	Name: "nodefaulthttp",
	Doc: Rule.Rationale,
	Run: func(pass *analysis.Pass) (any, error) {
		for _, file := range pass.Files {
			ownedClones := ownedTransportClones(pass, file)
			ast.Inspect(
				file,
				func(node ast.Node) bool {
					identifier, ok := node.(*ast.Ident)
					if ok {
						reportReference(pass, identifier, ownedClones)
					}
					return true
				},
			)
		}
		return nil, nil
	},
}

// ownedTransportClones returns the DefaultTransport references that are owned
// clones, together with references that are only printed with %T.
func ownedTransportClones(pass *analysis.Pass, file *ast.File) map[*ast.Ident]struct{} {
	clones := make(map[*ast.Ident]struct{})
	cloneReceivers := make(map[*ast.Ident]struct{})
	assigned := make(map[*types.Var]*ast.Ident)
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.CallExpr:
				addTypeOnlyFormatArguments(pass, node, clones)
				method, ok := node.Fun.(*ast.SelectorExpr)
				if !ok || method.Sel.Name != "Clone" || len(node.Args) != 0 {
					return true
				}
				if receiver, ok := method.X.(*ast.Ident); ok {
					cloneReceivers[receiver] = struct{}{}
				}
				if identifier := defaultTransportAssertion(pass, method.X);
					identifier != nil {
					clones[identifier] = struct{}{}
				}
			case *ast.AssignStmt:
				if node.Tok == token.DEFINE &&
					len(node.Rhs) == 1 &&
					len(node.Lhs) > 0 {
					addAssignedAssertion(
						pass,
						node.Lhs[0],
						node.Rhs[0],
						assigned,
					)
				}
			case *ast.ValueSpec:
				if len(node.Values) == 1 && len(node.Names) > 0 {
					addAssignedAssertion(
						pass,
						node.Names[0],
						node.Values[0],
						assigned,
					)
				}
			}
			return true
		},
	)
	if len(assigned) == 0 {
		return clones
	}
	uses := make(map[*types.Var]int)
	cloned := make(map[*types.Var]int)
	for identifier, object := range pass.TypesInfo.Uses {
		variable, ok := object.(*types.Var)
		if _, candidate := assigned[variable]; !ok || !candidate {
			continue
		}
		uses[variable]++
		if _, receiver := cloneReceivers[identifier]; receiver {
			cloned[variable]++
		}
	}
	for variable, identifier := range assigned {
		if uses[variable] > 0 && uses[variable] == cloned[variable] {
			clones[identifier] = struct{}{}
		}
	}
	return clones
}

// defaultTransportAssertion returns the DefaultTransport reference that
// expression asserts to *http.Transport.
func defaultTransportAssertion(pass *analysis.Pass, expression ast.Expr) *ast.Ident {
	assertion, ok := expression.(*ast.TypeAssertExpr)
	if !ok || assertion.Type == nil || !isHTTPTransport(pass.TypesInfo.TypeOf(assertion.Type)) {
		return nil
	}
	identifier := referenceIdentifier(assertion.X)
	if identifier == nil {
		return nil
	}
	variable, ok := pass.TypesInfo.Uses[identifier].(*types.Var)
	if ok &&
		variable.Pkg() != nil &&
		variable.Pkg().Path() == "net/http" &&
		variable.Name() == "DefaultTransport" {
		return identifier
	}
	return nil
}

// addAssignedAssertion records a DefaultTransport assertion that defines a new
// local variable, keyed by that variable.
func addAssignedAssertion(
	pass *analysis.Pass,
	target ast.Expr,
	value ast.Expr,
	assigned map[*types.Var]*ast.Ident,
) {
	name, ok := target.(*ast.Ident)
	if !ok {
		return
	}
	variable, ok := pass.TypesInfo.Defs[name].(*types.Var)
	if !ok || variable.Parent() == nil || variable.Parent() == variable.Pkg().Scope() {
		return
	}
	if identifier := defaultTransportAssertion(pass, value); identifier != nil {
		assigned[variable] = identifier
	}
}

// formatArguments maps fmt's formatting functions to their format argument.
var formatArguments = map[string]int{
	"Appendf": 1,
	"Errorf": 0,
	"Fprintf": 1,
	"Printf": 0,
	"Sprintf": 0,
}

// addTypeOnlyFormatArguments records the arguments of a fmt formatting call
// with a constant format that only %T prints.
func addTypeOnlyFormatArguments(
	pass *analysis.Pass,
	call *ast.CallExpr,
	allowed map[*ast.Ident]struct{},
) {
	if call.Ellipsis.IsValid() {
		return
	}
	callee := referenceIdentifier(call.Fun)
	if callee == nil {
		return
	}
	function, ok := pass.TypesInfo.Uses[callee].(*types.Func)
	if !ok || function.Pkg() == nil || function.Pkg().Path() != "fmt" {
		return
	}
	formatIndex, ok := formatArguments[function.Name()]
	if !ok || len(call.Args) <= formatIndex {
		return
	}
	format := pass.TypesInfo.Types[call.Args[formatIndex]].Value
	if format == nil || format.Kind() != constant.String {
		return
	}
	verbs, ok := formatVerbs(constant.StringVal(format))
	if !ok {
		return
	}
	for index, argument := range call.Args[formatIndex + 1:] {
		if index < len(verbs) && verbs[index] == 'T' {
			if identifier := referenceIdentifier(argument); identifier != nil {
				allowed[identifier] = struct{}{}
			}
		}
	}
}

// formatVerbs returns the verb that consumes each argument of a fmt format,
// with '*' for a star width or precision. It reads each directive in fmt's
// order of flags, width, precision and verb, and reports false for explicit
// argument indexes, which it does not model.
func formatVerbs(format string) ([]rune, bool) {
	var verbs []rune
	runes := []rune(format)
	index := 0
	next := func() (rune, bool) {
		if index >= len(runes) {
			return 0, false
		}
		character := runes[index]
		index++
		return character, true
	}
	isDigit := func(character rune) bool {
		return character >= '0' && character <= '9'
	}
	for index < len(runes) {
		if character, _ := next(); character != '%' {
			continue
		}
		character, ok := next()
		for ok && strings.ContainsRune("+-# 0", character) {
			character, ok = next()
		}
		readNumber := func() {
			if ok && character == '*' {
				verbs = append(verbs, '*')
				character, ok = next()
				return
			}
			for ok && isDigit(character) {
				character, ok = next()
			}
		}
		readNumber()
		if ok && character == '.' {
			character, ok = next()
			readNumber()
		}
		if !ok {
			break
		}
		if character == '[' {
			return nil, false
		}
		if character != '%' {
			verbs = append(verbs, character)
		}
	}
	return verbs, true
}

func referenceIdentifier(expression ast.Expr) *ast.Ident {
	switch expression := expression.(type) {
	case *ast.Ident:
		return expression
	case *ast.SelectorExpr:
		return expression.Sel
	default:
		return nil
	}
}

func isHTTPTransport(value types.Type) bool {
	pointer, ok := value.(*types.Pointer)
	if !ok {
		return false
	}
	named, ok := pointer.Elem().(*types.Named)
	return ok &&
		named.Obj().Pkg() != nil &&
		named.Obj().Pkg().Path() == "net/http" &&
		named.Obj().Name() == "Transport"
}

func reportReference(
	pass *analysis.Pass,
	identifier *ast.Ident,
	ownedClones map[*ast.Ident]struct{},
) {
	if _, allowed := ownedClones[identifier]; allowed {
		return
	}
	variable, ok := pass.TypesInfo.Uses[identifier].(*types.Var)
	if !ok || variable.Pkg() == nil || variable.Pkg().Path() != "net/http" {
		return
	}
	if _, forbidden := forbiddenVariables[variable.Name()]; !forbidden {
		return
	}
	pass.Reportf(
		identifier.Pos(),
		"%s: http.%s has shared implicit lifecycle and timeout policy",
		ruleID,
		variable.Name(),
	)
}
