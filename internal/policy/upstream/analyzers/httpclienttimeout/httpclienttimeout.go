// Package httpclienttimeout requires explicit timeout ownership for HTTP clients.
//
// Use New or Analyzer to inspect typed http.Client literals, new calls and
// uninitialized declarations. Missing or constant non-positive Timeout values
// are reported; non-constant expressions are accepted without proving
// positivity. Later assignments or effective transport/request deadlines are not
// modeled.
//
// Glippy diverges from go-analysis v1.4.0 here: an element literal whose
// http.Client type, or pointer-to-http.Client type, comes from its enclosing
// slice, array or map is checked like any other client literal and reported at
// its opening brace, where upstream panics on its missing type expression.
// Element types that are type parameters are not checked.
//
// Analyzer descriptors and Rule metadata are exported mutable records. Configure
// before execution and do not mutate descriptors or shared metadata concurrently.
// Checks use supplied syntax/types; package loading and policy enforcement belong
// to the caller or driver, not this package.
package httpclienttimeout

import (
	"errors"
	"go/ast"
	"go/constant"
	"go/types"
	"path"
	"strings"

	shared "github.com/faustbrian/glippy/internal/policy/upstream/analysis"
	"golang.org/x/tools/go/analysis"
)

const ruleID = "http/client-timeout"

// Options configures reviewed packages that intentionally use unbounded clients.
type Options struct {
	// AllowedPackages lists exact importing/calling package exemptions; nil grants
	// none.
	AllowedPackages []string
}

// Rule is the stable metadata for explicit HTTP client timeout policy.
var Rule = shared.Rule{
	ID: ruleID,
	Category: shared.CategoryHTTP,
	Severity: shared.SeverityError,
	DefaultStatus: shared.StatusAdvisory,
	Rationale: "HTTP clients without explicit positive timeouts can retain blocked operations and resources indefinitely.",
	Remediation: "Set Client.Timeout to a positive reviewed duration, or isolate an intentional streaming client in an approved package.",
	IntroducedVersion: "0.1.0",
	Configuration: shared.ConfigurationSchema{
		Properties: map[string]shared.ConfigurationProperty{
			"http_timeout_exceptions": {
				Type: shared.ConfigurationArray,
				Description: "Exact packages allowed to construct clients without a positive timeout.",
			},
		},
	},
}

// Analyzer applies timeout policy with no package exceptions.
var Analyzer, _ = New(Options{})

// New validates timeout exceptions and constructs an analyzer.
// Configuration collections are copied into the analyzer; pass syntax/type data
// is borrowed for each run. No caller collection is mutated.
func New(options Options) (*analysis.Analyzer, error) {
	allowed := make(map[string]struct{}, len(options.AllowedPackages))
	for _, packagePath := range options.AllowedPackages {
		if !exactPackage(packagePath) {
			return nil, errors.New(
				"HTTP timeout exceptions require exact package paths",
			)
		}
		allowed[packagePath] = struct{}{}
	}

	return &analysis.Analyzer{
		Name: "httpclienttimeout",
		Doc: Rule.Rationale,
		Run: func(pass *analysis.Pass) (any, error) {
			if _, exempt := allowed[pass.Pkg.Path()]; exempt {
				return nil, nil
			}
			for _, file := range pass.Files {
				ast.Inspect(
					file,
					func(node ast.Node) bool {
						switch node := node.(type) {
						case *ast.CompositeLit:
							reportComposite(pass, node)
						case *ast.CallExpr:
							reportNew(pass, node)
						case *ast.ValueSpec:
							reportZeroValue(pass, node)
						}
						return true
					},
				)
			}
			return nil, nil
		},
	}, nil
}

func reportComposite(pass *analysis.Pass, literal *ast.CompositeLit) {
	literalType := pass.TypesInfo.TypeOf(literal)
	// An element literal that omits its type takes it from the enclosing
	// slice, array or map, where *http.Client elements also elide the &.
	if literalType != nil && literal.Type == nil {
		if pointer, ok := literalType.Underlying().(*types.Pointer); ok {
			literalType = pointer.Elem()
		}
	}
	if !isHTTPClient(literalType) {
		return
	}
	var timeout ast.Expr
	for _, element := range literal.Elts {
		keyed, ok := element.(*ast.KeyValueExpr)
		if !ok {
			return
		}
		identifier, ok := keyed.Key.(*ast.Ident)
		if ok {
			if identifier.Name == "Timeout" {
				timeout = keyed.Value
			}
		}
	}
	if timeout == nil {
		position := literal.Lbrace
		if literal.Type != nil {
			position = literal.Type.Pos()
		}
		pass.Reportf(position, "%s: http.Client must declare a positive Timeout", ruleID)
		return
	}
	value := pass.TypesInfo.Types[timeout].Value
	if value != nil && constant.Sign(value) <= 0 {
		pass.Reportf(timeout.Pos(), "%s: http.Client Timeout must be positive", ruleID)
	}
}

func reportNew(pass *analysis.Pass, call *ast.CallExpr) {
	identifier, ok := call.Fun.(*ast.Ident)
	if !ok {
		return
	}
	if len(call.Args) != 1 {
		return
	}
	builtin, ok := pass.TypesInfo.Uses[identifier].(*types.Builtin)
	if !ok || builtin.Name() != "new" || !isHTTPClient(pass.TypesInfo.TypeOf(call.Args[0])) {
		return
	}
	pass.Reportf(
		call.Args[0].Pos(),
		"%s: new(http.Client) has no explicit timeout policy",
		ruleID,
	)
}

func reportZeroValue(pass *analysis.Pass, specification *ast.ValueSpec) {
	if specification.Type == nil {
		return
	}
	if len(specification.Values) != 0 {
		return
	}
	if !isHTTPClient(pass.TypesInfo.TypeOf(specification.Type)) {
		return
	}
	for _, name := range specification.Names {
		pass.Reportf(
			name.Pos(),
			"%s: zero-value http.Client has no explicit timeout policy",
			ruleID,
		)
	}
}

func isHTTPClient(value types.Type) bool {
	value = types.Unalias(value)
	named, ok := value.(*types.Named)
	if !ok || named.Obj().Pkg() == nil {
		return false
	}
	if named.Obj().Pkg().Path() != "net/http" {
		return false
	}
	return named.Obj().Name() == "Client"
}

func exactPackage(packagePath string) bool {
	return packagePath != "" &&
		path.Clean(packagePath) == packagePath &&
		!strings.Contains(packagePath, "*")
}
