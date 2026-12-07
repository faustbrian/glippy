package rules

import (
	"fmt"
	"go/ast"
	"go/types"
)

type uncheckedTypeAssertionRule struct{}

// NewUncheckedTypeAssertionRule constructs the rule for single-result type
// assertions on elements of dynamically typed maps and slices.
func NewUncheckedTypeAssertionRule() Rule {
	return uncheckedTypeAssertionRule{}
}

func (uncheckedTypeAssertionRule) Metadata() Metadata {
	strictDefault := BooleanOption(false)
	return Metadata{
		ID: "unchecked-type-assertion",
		Summary: "detects single-result type assertions on elements of map[string]any and []any",
		Documentation: "doc[\"total\"].(float64) panics when the element holds another type or is missing. Elements of a map or slice whose element type is any usually come from decoded JSON, YAML or another outside source, so their types are whatever the input says, and a malformed request crashes the handler instead of being rejected. The comma-ok form, total, ok := doc[\"total\"].(float64), or a type switch, lets the code reject the input. The rule reports a type assertion with one result whose operand is an index into a map, slice, array or pointer to an array with an empty-interface element type. With the strict option, the rule reports every single-result type assertion outside a type switch, except one to any or interface{}, as golangci-lint's forcetypeassert does; by default it is forcetypeassert limited to values whose type comes from data.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness},
		Options: []OptionMetadata{
			{
				Name: "strict",
				Summary: "report every single-result type assertion outside a type switch, not only those on elements of empty-interface containers",
				Kind: OptionBoolean,
				Default: &strictDefault,
			},
		},
		KnownLimitations: []string{
			"Without strict, only a direct index into a map, slice or array of an empty interface is checked; an element first stored in a variable, a field of type any, or a parameter of an interface type is not.",
			"An assertion that schema validation has already made safe is still reported.",
			"A container whose type is a type parameter, such as M with M ~map[string]any, is skipped.",
		},
		Examples: []Example{
			{
				Title: "Check the type of a decoded value",
				Incorrect: "total := document[\"total\"].(float64)",
				Correct: "total, ok := document[\"total\"].(float64)\nif !ok {\n\treturn errInvalidTotal\n}",
			},
		},
	}
}

func (uncheckedTypeAssertionRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	file, ok := node.(*ast.File)
	if !ok {
		return nil, fmt.Errorf("unchecked-type-assertion requires a file")
	}
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("unchecked-type-assertion requires type information")
	}
	strict, found := ctx.BooleanOption("strict")
	if !found {
		return nil, fmt.Errorf("unchecked-type-assertion requires the strict option")
	}
	checked := make(map[*ast.TypeAssertExpr]bool)
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.AssignStmt:
				if len(node.Lhs) == 2 && len(node.Rhs) == 1 {
					markCheckedAssertion(checked, node.Rhs[0])
				}
			case *ast.ValueSpec:
				if len(node.Names) == 2 && len(node.Values) == 1 {
					markCheckedAssertion(checked, node.Values[0])
				}
			}
			return true
		},
	)
	var findings []Finding
	var runErr error
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			assertion, ok := node.(*ast.TypeAssertExpr)
			if !ok || runErr != nil || assertion.Type == nil || checked[assertion] {
				return runErr == nil
			}
			container := dynamicElementContainer(ctx.Info(), assertion.X)
			if container == nil &&
				(!strict || emptyInterfaceAssertion(ctx.Info(), assertion)) {
				return true
			}
			range_, err := ctx.Range(assertion)
			if err != nil {
				runErr = err
				return false
			}
			message := "type assertion panics when the value is nil or holds another type"
			if container != nil {
				message = "type assertion on an element of " +
					types.TypeString(
						container,
						types.RelativeTo(ctx.Package()),
					) +
					" panics when the data holds another type"
			}
			findings = append(
				findings,
				Finding{
					MessageKey: "unchecked-type-assertion",
					Message: message,
					Range: range_,
					Help: "use the comma-ok form or a type switch and reject other types",
				},
			)
			return true
		},
	)
	if runErr != nil {
		return nil, runErr
	}
	return findings, nil
}

// emptyInterfaceAssertion reports an assertion to any or interface{},
// which, as in forcetypeassert, strict mode does not report.
func emptyInterfaceAssertion(info *types.Info, assertion *ast.TypeAssertExpr) bool {
	target, isInterface := info.TypeOf(assertion.Type).Underlying().(*types.Interface)
	return isInterface && target.Empty()
}

func markCheckedAssertion(checked map[*ast.TypeAssertExpr]bool, expression ast.Expr) {
	if assertion, ok := ast.Unparen(expression).(*ast.TypeAssertExpr); ok {
		checked[assertion] = true
	}
}

// dynamicElementContainer returns the type of the map, slice or array that
// expression indexes when its element type is an empty interface, or nil.
func dynamicElementContainer(info *types.Info, expression ast.Expr) types.Type {
	index, ok := ast.Unparen(expression).(*ast.IndexExpr)
	if !ok {
		return nil
	}
	container := info.TypeOf(index.X)
	if container == nil {
		return nil
	}
	var element types.Type
	switch underlying := container.Underlying().(type) {
	case *types.Map:
		element = underlying.Elem()
	case *types.Slice:
		element = underlying.Elem()
	case *types.Array:
		element = underlying.Elem()
	case *types.Pointer:
		array, isArray := underlying.Elem().Underlying().(*types.Array)
		if !isArray {
			return nil
		}
		element = array.Elem()
	default:
		// A type parameter's underlying type is its constraint interface, so
		// a generic container is skipped.
		return nil
	}
	empty, isInterface := element.Underlying().(*types.Interface)
	if !isInterface || !empty.Empty() {
		return nil
	}
	return container
}
