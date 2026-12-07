package rules

import (
	"fmt"
	"go/ast"
	"go/types"
)

const exposedInternalCollectionID = "exposed-internal-collection"

type exposedInternalCollectionRule struct{}

// NewExposedInternalCollectionRule constructs the rule for exported methods
// that return a slice or map field of their receiver.
func NewExposedInternalCollectionRule() Rule {
	return exposedInternalCollectionRule{}
}

func (exposedInternalCollectionRule) Metadata() Metadata {
	return Metadata{
		ID: exposedInternalCollectionID,
		Summary: "detects exported methods that return a slice or map field of their receiver",
		Documentation: "A slice or map shares its backing storage with every copy, so an exported method that returns `r.items` hands callers the receiver's own storage: a caller that sorts, appends in place or writes to the result changes the value behind the method, past any invariant or lock the type keeps. Rust's shared references forbid that mutation, and Go has no such guarantee. Return a copy, such as slices.Clone(r.items) or maps.Clone(r.index), or an iterator. Returning internal storage is sometimes a deliberate, documented zero-copy choice, so this is a restriction rule. It reports a return statement of an exported method, in a file that is not a test, whose result is an unexported field selected directly from the receiver variable and whose type is a slice or map.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl},
		Categories: []Category{CategorySafety, CategoryMaintainability},
		KnownLimitations: []string{
			"Only an unexported field selected directly from the receiver, such as r.items, is reported. An exported field, which callers can already change, a field of a nested struct, a slice expression such as r.items[1:], a local copy of the field and a return inside a function literal are not.",
			"Returning the storage on purpose, for a zero-copy read-only view, needs a reasoned suppression.",
			"Methods in _test.go files, unexported methods, and Unwrap methods without parameters are not reported; the errors package defines Unwrap() []error and errors.Join returns its own slice from it.",
			"No fix is offered because a copy changes the method's cost and what callers observe.",
		},
		Examples: []Example{
			{
				Title: "Return a copy of the slice",
				Incorrect: "func (r *Registry) Names() []string {\n\treturn r.names\n}",
				Correct: "func (r *Registry) Names() []string {\n\treturn slices.Clone(r.names)\n}",
			},
		},
	}
}

func (exposedInternalCollectionRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	declaration, ok := node.(*ast.FuncDecl)
	if !ok || ctx == nil || ctx.Info() == nil || ctx.File() == nil {
		return nil, fmt.Errorf(
			"%s requires a function declaration and type information",
			exposedInternalCollectionID,
		)
	}
	// The errors package defines Unwrap() []error, whose callers must not
	// change the result, and errors.Join returns its own slice the same way.
	if declaration.Recv == nil ||
		len(declaration.Recv.List) != 1 ||
		len(declaration.Recv.List[0].Names) != 1 ||
		declaration.Body == nil ||
		!declaration.Name.IsExported() ||
		declaration.Name.Name == "Unwrap" && declaration.Type.Params.NumFields() == 0 ||
		!ast.IsExported(receiverBaseName(declaration.Recv.List[0].Type)) ||
		isTestFilePath(ctx.File().Path()) {
		return nil, nil
	}
	receiver := ctx.Info().Defs[declaration.Recv.List[0].Names[0]]
	results := make([]ast.Expr, 0)
	ast.Inspect(
		declaration.Body,
		func(node ast.Node) bool {
			if statement, ok := node.(*ast.ReturnStmt); ok {
				results = append(results, statement.Results...)
			}
			_, literal := node.(*ast.FuncLit)
			return !literal
		},
	)
	findings := make([]Finding, 0)
	for _, result := range results {
		finding, found, err := exposedReceiverField(ctx, declaration, receiver, result)
		if err != nil {
			return nil, err
		}
		if found {
			findings = append(findings, finding)
		}
	}
	return findings, nil
}

// exposedReceiverField reports a returned receiver field of slice or map
// type.
func exposedReceiverField(
	ctx *TypesContext,
	declaration *ast.FuncDecl,
	receiver types.Object,
	result ast.Expr,
) (Finding, bool, error) {
	selector, ok := ast.Unparen(result).(*ast.SelectorExpr)
	if !ok {
		return Finding{}, false, nil
	}
	base, ok := selector.X.(*ast.Ident)
	if !ok || ctx.Info().Uses[base] != receiver {
		return Finding{}, false, nil
	}
	field, ok := ctx.Info().Uses[selector.Sel].(*types.Var)
	// An exported field is already open to callers, so returning it
	// exposes nothing new.
	if !ok || !field.IsField() || field.Exported() {
		return Finding{}, false, nil
	}
	kind := ""
	switch field.Type().Underlying().(type) {
	case *types.Slice:
		kind = "slice"
	case *types.Map:
		kind = "map"
	default:
		return Finding{}, false, nil
	}
	range_, err := ctx.Range(result)
	if err != nil {
		return Finding{}, false, err
	}
	return Finding{
		MessageKey: exposedInternalCollectionID,
		Message: fmt.Sprintf(
			"exported method %s returns the receiver's %s field %s, so callers can change it",
			declaration.Name.Name,
			kind,
			selector.Sel.Name,
		),
		Range: range_,
		Help: "return a copy, such as slices.Clone or maps.Clone of the field",
	}, true, nil
}
