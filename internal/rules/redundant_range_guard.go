package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
)

type redundantRangeGuardRule struct{}

const redundantRangeGuardFix = "remove-nil-check"

// NewRedundantRangeGuardRule constructs the rule for nil checks whose only
// statement ranges over the checked slice or map.
func NewRedundantRangeGuardRule() Rule {
	return redundantRangeGuardRule{}
}

func (redundantRangeGuardRule) Metadata() Metadata {
	return Metadata{
		ID: "redundant-range-guard",
		Summary: "detects nil checks around a range over the same slice or map",
		Documentation: "Ranging over a nil slice or a nil map runs zero iterations, so an if statement whose only statement ranges over the variable it compares with nil does nothing the loop would not already do. This is Staticcheck's S1031.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeIfStmt},
		Categories: []Category{CategoryStyle, CategoryComplexity},
		Fixes: []FixMetadata{
			{
				Name: redundantRangeGuardFix,
				Description: "replace the if statement with the range statement",
				Safety: FixSafe,
			},
		},
		KnownLimitations: []string{
			"Only an if statement without an initializer and with no else branch or an empty one, whose condition is exactly x != nil for a variable x and whose block holds one range statement over x, is reported.",
			"Channels, pointers to arrays, functions, and type parameters whose constraint lists any other kind of type are not reported, because their nil values block, panic, or behave differently in a range.",
			"A type parameter is reported only when every type term its constraint lists is a slice or a map.",
			"A range statement wrapped in an extra block, such as if x != nil { { for range x {} } }, is not reported, unlike Staticcheck.",
			"A diagnostic has no automatic fix when removing the if statement would discard a comment, when the if statement is the else branch of another if statement, or when the range names the variable through a package qualifier while the condition reaches it through a dot import, because the import could become unused.",
		},
		Examples: []Example{
			{
				Title: "Range over the slice directly",
				Incorrect: "if values != nil {\n\tfor _, value := range values {\n\t\tuse(value)\n\t}\n}",
				Correct: "for _, value := range values {\n\tuse(value)\n}",
			},
		},
	}
}

func (redundantRangeGuardRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	statement, ok := node.(*ast.IfStmt)
	if !ok {
		return nil, fmt.Errorf("redundant-range-guard requires an if statement")
	}
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("redundant-range-guard requires type information")
	}
	retained, qualified := redundantRangeGuardStatement(ctx.Info(), statement)
	if retained == nil {
		return nil, nil
	}
	statementRange, err := ctx.Range(statement)
	if err != nil {
		return nil, err
	}
	finding := Finding{
		MessageKey: "redundant-range-guard",
		Message: "unnecessary nil check around range",
		Range: statementRange,
		Help: "range over a nil slice or map runs zero iterations; remove the nil check",
	}
	if qualified {
		return []Finding{finding}, nil
	}
	redundantGuardFix(
		ctx,
		statement,
		retained,
		&finding,
		redundantRangeGuardFix,
		FixSafe,
		"removing the nil check would remove comments",
	)
	return []Finding{finding}, nil
}

// redundantRangeGuardStatement returns the guarded statement when the if
// statement has Staticcheck S1031's shape, and whether the range names the
// checked variable through a package qualifier while the condition uses a
// dot import, where removing the condition can leave that import unused.
func redundantRangeGuardStatement(info *types.Info, statement *ast.IfStmt) (ast.Stmt, bool) {
	if statement.Init != nil || !elseIsEmpty(statement) {
		return nil, false
	}
	condition, ok := ast.Unparen(statement.Cond).(*ast.BinaryExpr)
	if !ok || condition.Op != token.NEQ || !isUniverseBuiltin(info, condition.Y, "nil") {
		return nil, false
	}
	checked, ok := ast.Unparen(condition.X).(*ast.Ident)
	if !ok {
		return nil, false
	}
	object := info.ObjectOf(checked)
	retained := singleStatement(statement.Body)
	if object == nil || retained == nil {
		return nil, false
	}
	loop, ok := unlabeledStatement(retained).(*ast.RangeStmt)
	if !ok || !rangesOverObject(info, loop.X, object) || !nilRangeIsEmpty(object.Type()) {
		return nil, false
	}
	_, qualified := ast.Unparen(loop.X).(*ast.SelectorExpr)
	return retained, qualified
}

func rangesOverObject(info *types.Info, expression ast.Expr, object types.Object) bool {
	switch expression := ast.Unparen(expression).(type) {
	case *ast.Ident:
		return info.ObjectOf(expression) == object
	case *ast.SelectorExpr:
		return info.ObjectOf(expression.Sel) == object
	default:
		return false
	}
}

// nilRangeIsEmpty reports whether ranging over a nil value of the type runs
// zero iterations: every type in its type set is a slice or a map.
func nilRangeIsEmpty(type_ types.Type) bool {
	terms := typeSetTerms(type_)
	for _, term := range terms {
		switch term.Underlying().(type) {
		case *types.Slice, *types.Map:
		default:
			return false
		}
	}
	return len(terms) > 0
}

// typeSetTerms returns the type itself, or for a type parameter every type
// term its constraint lists, including terms of embedded constraints.
func typeSetTerms(type_ types.Type) []types.Type {
	parameter, ok := types.Unalias(type_).(*types.TypeParam)
	if !ok {
		return []types.Type{type_}
	}
	return interfaceTypeTerms(parameter.Constraint().Underlying().(*types.Interface))
}

func interfaceTypeTerms(constraint *types.Interface) []types.Type {
	var terms []types.Type
	for index := range constraint.NumEmbeddeds() {
		embedded := constraint.EmbeddedType(index)
		if union, ok := embedded.(*types.Union); ok {
			for term := range union.Len() {
				terms = append(terms, union.Term(term).Type())
			}
			continue
		}
		if inner, ok := embedded.Underlying().(*types.Interface); ok {
			terms = append(terms, interfaceTypeTerms(inner)...)
			continue
		}
		terms = append(terms, embedded)
	}
	return terms
}
