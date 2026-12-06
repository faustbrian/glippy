package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/types"
	"net/http"
	"slices"

	"golang.org/x/tools/go/ast/astutil"
)

type httpCanonicalHeaderKeyRule struct{}

// NewHTTPCanonicalHeaderKeyRule constructs the direct http.Header access rule
// for product registry composition.
func NewHTTPCanonicalHeaderKeyRule() Rule {
	return httpCanonicalHeaderKeyRule{}
}

func (httpCanonicalHeaderKeyRule) Metadata() Metadata {
	return Metadata{
		ID: "http-canonical-header-key",
		Summary: "detects noncanonical keys used in direct http.Header access",
		Documentation: "The methods on http.Header canonicalize header names, but direct map access does not. Reading a constant noncanonical key can therefore miss a value stored through Header.Set or Add. Writing one is how net/http documents storing a key without canonicalization, so writes are not reported.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeIndexExpr},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only compile-time string keys used through direct indexing of the standard library http.Header type are checked.",
			"An index on the left side of an assignment is a write, which net/http documents for keys that must keep a noncanonical spelling, and is not reported.",
			"Dynamic keys and values deliberately stored with noncanonical spelling require application-specific ownership knowledge and are not inferred.",
			"No fix is offered because changing a direct map key can change behavior when the map intentionally contains noncanonical entries.",
		},
		Examples: []Example{
			{
				Title: "Use canonical spelling for direct map access",
				Incorrect: `value := header["content-type"]`,
				Correct: `value := header["Content-Type"]`,
			},
		},
	}
}

func (httpCanonicalHeaderKeyRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	index, ok := node.(*ast.IndexExpr)
	if !ok {
		return nil, fmt.Errorf("http-canonical-header-key requires an index expression")
	}
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"http-canonical-header-key requires complete type information",
		)
	}
	if !isHTTPHeader(ctx.Info().TypeOf(index.X)) || headerWrite(ctx.Syntax(), index) {
		return nil, nil
	}
	value := ctx.Info().Types[index.Index].Value
	if value == nil || value.Kind() != constant.String {
		return nil, nil
	}
	key := constant.StringVal(value)
	canonical := http.CanonicalHeaderKey(key)
	if canonical == key {
		return nil, nil
	}
	range_, err := ctx.Range(index.Index)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "noncanonical-header-key",
			Message: fmt.Sprintf(
				"direct http.Header access uses noncanonical key %q; canonical spelling is %q",
				key,
				canonical,
			),
			Range: range_,
			Help: "use the canonical key or an http.Header method that canonicalizes it",
		},
	}, nil
}

func isHTTPHeader(type_ types.Type) bool {
	named, _ := types.Unalias(type_).(*types.Named)
	return named != nil &&
		named.Obj() != nil &&
		named.Obj().Pkg() != nil &&
		named.Obj().Pkg().Path() == "net/http" &&
		named.Obj().Name() == "Header"
}

// headerWrite reports whether index is an assignment destination, such as
// header["etag"] = values.
func headerWrite(file *ast.File, index *ast.IndexExpr) bool {
	path, _ := astutil.PathEnclosingInterval(file, index.Pos(), index.End())
	enclosing := slices.IndexFunc(
		path[1:],
		func(node ast.Node) bool {
			_, paren := node.(*ast.ParenExpr)
			return !paren
		},
	)
	assignment, ok := path[enclosing + 1].(*ast.AssignStmt)
	return ok &&
		slices.ContainsFunc(
			assignment.Lhs,
			func(destination ast.Expr) bool {
				return ast.Unparen(destination) == index
			},
		)
}
