package rules

import (
	"fmt"
	"go/ast"
	"go/types"

	"golang.org/x/tools/go/types/typeutil"
)

type redundantCanonicalHeaderKeyRule struct{}

const redundantCanonicalHeaderKeyFix = "remove-canonical-header-key"

// NewRedundantCanonicalHeaderKeyRule constructs the rule for
// http.CanonicalHeaderKey calls passed as the key to an http.Header method
// that canonicalizes the key itself.
func NewRedundantCanonicalHeaderKeyRule() Rule {
	return redundantCanonicalHeaderKeyRule{}
}

func (redundantCanonicalHeaderKeyRule) Metadata() Metadata {
	return Metadata{
		ID: "redundant-canonical-header-key",
		Summary: "detects http.CanonicalHeaderKey on the key passed to http.Header Add, Del, Get or Set",
		Documentation: "The Add, Del, Get and Set methods of http.Header already canonicalize the header name, and canonicalizing a canonical name returns it unchanged, so wrapping the key in http.CanonicalHeaderKey changes nothing. This is Staticcheck's S1035. Direct map access does not canonicalize keys; the http-canonical-header-key rule covers that case.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryStyle, CategoryComplexity},
		Fixes: []FixMetadata{
			{
				Name: redundantCanonicalHeaderKeyFix,
				Description: "replace http.CanonicalHeaderKey(key) with key",
				Safety: FixSafe,
			},
		},
		KnownLimitations: []string{
			"Only method calls on a value of type http.Header, including through embedding, are reported; method expressions such as http.Header.Get(h, key) and Header methods called through function values are not.",
			"No fix is offered when the key is not a constant and the receiver or a later argument contains a call or a channel receive, because the key would then no longer be read before that call.",
			"No fix is offered when http.CanonicalHeaderKey is called through a dot import, because removing the call could leave that import unused.",
			"A diagnostic has no automatic fix when removing the call would discard a comment.",
		},
		Examples: []Example{
			{
				Title: "Pass the key directly",
				Incorrect: `request.Header.Set(http.CanonicalHeaderKey("x-request-id"), id)`,
				Correct: `request.Header.Set("x-request-id", id)`,
			},
		},
	}
}

func (redundantCanonicalHeaderKeyRule) RunTypes(
	ctx *TypesContext,
	node ast.Node,
) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"redundant-canonical-header-key requires a call expression and type information",
		)
	}
	info := ctx.Info()
	method, receiver := canonicalizingHeaderMethod(info, call)
	if method == "" {
		return nil, nil
	}
	// Staticcheck's pattern matcher looks through parentheses.
	canonical, _ := ast.Unparen(call.Args[0]).(*ast.CallExpr)
	if canonical == nil || !isCanonicalHeaderKeyCall(info, canonical) {
		return nil, nil
	}
	canonicalRange, err := ctx.Range(canonical)
	if err != nil {
		return nil, err
	}
	finding := Finding{
		MessageKey: "redundant-canonical-header-key",
		Message: "calling http.CanonicalHeaderKey on the key argument of http.Header." +
			method +
			" is redundant",
		Range: canonicalRange,
		Help: "pass the key directly; http.Header." + method + " canonicalizes it",
	}
	if _, qualified := ast.Unparen(canonical.Fun).(*ast.SelectorExpr); !qualified {
		return []Finding{finding}, nil
	}
	if !headerKeyOrderIndependent(info, canonical.Args[0], receiver, call.Args[1:]) {
		return []Finding{finding}, nil
	}
	keyRange, key := nestedSource(ctx, canonicalRange, canonical, canonical.Args[0])
	if commentsOutsideRetainedRange(ctx.File().Comments(), canonicalRange, keyRange) {
		finding.WithheldFixes = commentWithheldFix(
			redundantCanonicalHeaderKeyFix,
			"removing the call would remove comments",
		)
		return []Finding{finding}, nil
	}
	finding.Fixes = []Fix{
		{
			Name: redundantCanonicalHeaderKeyFix,
			Safety: FixSafe,
			Edits: []Edit{{Range: canonicalRange, NewText: key}},
		},
	}
	return []Finding{finding}, nil
}

// canonicalizingHeaderMethod returns the name of the http.Header method the
// call invokes as a method value when that method canonicalizes its key,
// and the receiver expression, or "" otherwise.
func canonicalizingHeaderMethod(info *types.Info, call *ast.CallExpr) (string, ast.Expr) {
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil {
		return "", nil
	}
	selection := info.Selections[selector]
	if selection == nil || selection.Kind() != types.MethodVal {
		return "", nil
	}
	method, _ := selection.Obj().(*types.Func)
	switch method.FullName() {
	case "(net/http.Header).Add",
		"(net/http.Header).Del",
		"(net/http.Header).Get",
		"(net/http.Header).Set":
		return method.Name(), selector.X
	default:
		return "", nil
	}
}

// headerKeyOrderIndependent reports whether removing the
// http.CanonicalHeaderKey call keeps the order in which the key is read.
// The call's operands are read before the call, and calls run in lexical
// order, so the key is read before any call in a later argument. A plain
// operand of the method call has no such order, so a later call or receive
// could otherwise change the key before it is read. A constant key, or a
// receiver and remaining arguments without calls or receives, keep the
// order.
func headerKeyOrderIndependent(
	info *types.Info,
	key ast.Expr,
	receiver ast.Expr,
	rest []ast.Expr,
) bool {
	if info.Types[key].Value != nil {
		return true
	}
	for _, expression := range append([]ast.Expr{receiver}, rest...) {
		if containsCallOrReceive(expression) {
			return false
		}
	}
	return true
}

// isCanonicalHeaderKeyCall reports whether the call is a direct call to
// http.CanonicalHeaderKey.
func isCanonicalHeaderKeyCall(info *types.Info, call *ast.CallExpr) bool {
	function, _ := typeutil.Callee(info, call).(*types.Func)
	return function != nil && function.FullName() == "net/http.CanonicalHeaderKey"
}
