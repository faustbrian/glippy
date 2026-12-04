package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
)

type redundantMapAccessGuardRule struct{}

const (
	redundantMapAccessGuardFix = "remove-map-access-guard"
	redundantMapAppendGuardFix = "append-without-guard"
)

// NewRedundantMapAccessGuardRule constructs the rule for membership checks
// whose branches update a map entry in a way the zero value already handles.
func NewRedundantMapAccessGuardRule() Rule {
	return redundantMapAccessGuardRule{}
}

func (redundantMapAccessGuardRule) Metadata() Metadata {
	return Metadata{
		ID: "redundant-map-access-guard",
		Summary: "detects membership checks whose else branch repeats the update on a zero value",
		Documentation: "Reading a key that a map does not hold gives the zero value. When the present branch appends to, adds to, or increments the entry and the absent branch stores the result that the same update gives on the zero value, the update alone does both. This is Staticcheck's S1036.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeIfStmt},
		Categories: []Category{CategoryStyle, CategoryComplexity},
		Fixes: []FixMetadata{
			{
				Name: redundantMapAccessGuardFix,
				Description: "replace the if statement with the addition or increment",
				Safety: FixSafe,
			},
			{
				Name: redundantMapAppendGuardFix,
				Description: "replace the if statement with the append, whose result can have more capacity than the slice literal",
				Safety: FixSuggestion,
			},
		},
		KnownLimitations: []string{
			"Only three shapes under if _, ok := m[key]; ok with a one-statement else branch are reported: m[key] = append(m[key], values...) against m[key] = T{values...}, m[key] += value against m[key] = value, and m[key]++ against m[key] = 1.",
			"Guards whose map or key expression may have side effects are not reported, as in Staticcheck, whose test counts every call, including conversions and len and cap, every receive, and taking an address.",
			"Statements wrapped in an extra block inside either branch are not reported, unlike Staticcheck.",
			"An append without values, or one that spreads a slice with ..., is not reported, unlike Staticcheck, because the update then gives a nil slice or different elements on a missing key.",
			"A guard whose values use the ok variable is not reported, because ok differs between the branches.",
			"A diagnostic has no automatic fix when the appended or added values may have side effects, which could change the entry before it is read, or when += adds a non-constant floating-point or complex value, or a value of type parameter type, because adding negative zero to zero gives positive zero.",
			"The append fix is a suggestion rather than safe: on a missing key, appending to the nil entry can allocate more capacity than the slice literal did, which changes what later appends to copies of the entry share.",
			"A diagnostic has no automatic fix when removing the if statement would discard a comment, when the else statement names a declaration from another package that the update does not, such as the composite literal's type through a qualified or dot import, or when the if statement is the else branch of another if statement.",
		},
		Examples: []Example{
			{
				Title: "Append to the entry directly",
				Incorrect: "if _, ok := groups[key]; ok {\n\tgroups[key] = append(groups[key], item)\n} else {\n\tgroups[key] = []string{item}\n}",
				Correct: "groups[key] = append(groups[key], item)",
			},
			{
				Title: "Count with the zero value",
				Incorrect: "if _, ok := counts[key]; ok {\n\tcounts[key]++\n} else {\n\tcounts[key] = 1\n}",
				Correct: "counts[key]++",
			},
		},
	}
}

func (redundantMapAccessGuardRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	statement, ok := node.(*ast.IfStmt)
	if !ok {
		return nil, fmt.Errorf("redundant-map-access-guard requires an if statement")
	}
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("redundant-map-access-guard requires type information")
	}
	match, found := matchRedundantMapAccessGuard(ctx.Info(), statement)
	if !found {
		return nil, nil
	}
	statementRange, err := ctx.Range(statement)
	if err != nil {
		return nil, err
	}
	finding := Finding{
		MessageKey: "redundant-map-access-guard",
		Message: "unnecessary guard around map access",
		Range: statementRange,
		Help: "a missing key reads as the zero value; keep only the update",
	}
	if !match.fixable(ctx.Info(), ctx.Package()) {
		return []Finding{finding}, nil
	}
	name, safety := redundantMapAccessGuardFix, FixSafe
	if match.appended {
		name, safety = redundantMapAppendGuardFix, FixSuggestion
	}
	redundantGuardFix(
		ctx,
		statement,
		match.retained,
		&finding,
		name,
		safety,
		"removing the guard would remove comments",
	)
	return []Finding{finding}, nil
}

type redundantMapAccessGuardMatch struct {
	retained ast.Stmt
	otherwise ast.Stmt
	values []ast.Expr
	addition ast.Expr
	appended bool
}

func (match redundantMapAccessGuardMatch) fixable(info *types.Info, package_ *types.Package) bool {
	if dropsForeignReference(info, package_, match.otherwise, match.retained) {
		return false
	}
	for _, value := range match.values {
		if guardMayHaveSideEffects(value) {
			return false
		}
	}
	return match.addition == nil || additionFromZeroIsExact(info, match.addition)
}

// dropsForeignReference reports whether removed names an imported package,
// or a declaration of another package, that kept does not. Removing it could
// leave a qualified or dot import unused.
func dropsForeignReference(
	info *types.Info,
	package_ *types.Package,
	removed ast.Node,
	kept ast.Node,
) bool {
	dropped := false
	ast.Inspect(
		removed,
		func(node ast.Node) bool {
			identifier, ok := node.(*ast.Ident)
			if ok && !dropped {
				object := info.ObjectOf(identifier)
				_, isPackage := object.(*types.PkgName)
				foreign := isPackage ||
					object != nil &&
						object.Pkg() != nil &&
						object.Pkg() != package_
				dropped = foreign && !referencesObject(info, kept, object)
			}
			return !dropped
		},
	)
	return dropped
}

// additionFromZeroIsExact reports whether 0 + value equals value for every
// value the expression can have. Floating-point and complex addition turns a
// negative zero into a positive zero, so only integers, strings, and
// constants qualify.
func additionFromZeroIsExact(info *types.Info, value ast.Expr) bool {
	typeAndValue := info.Types[value]
	if typeAndValue.Value != nil {
		return true
	}
	basic, ok := types.Unalias(typeAndValue.Type).Underlying().(*types.Basic)
	return ok && basic.Info() & (types.IsInteger | types.IsString) != 0
}

// matchRedundantMapAccessGuard matches Staticcheck S1036's three shapes.
func matchRedundantMapAccessGuard(
	info *types.Info,
	statement *ast.IfStmt,
) (redundantMapAccessGuardMatch, bool) {
	index, found := commaOkMapGuard(info, statement)
	retained := singleStatement(statement.Body)
	alternative, _ := statement.Else.(*ast.BlockStmt)
	otherwise := singleStatement(alternative)
	if index == nil || retained == nil || otherwise == nil || guardMayHaveSideEffects(index) {
		return redundantMapAccessGuardMatch{}, false
	}
	store, ok := unlabeledStatement(otherwise).(*ast.AssignStmt)
	if !ok || !singleAssignment(info, store, token.ASSIGN, index) {
		return redundantMapAccessGuardMatch{}, false
	}
	match := redundantMapAccessGuardMatch{retained: retained, otherwise: otherwise}
	switch update := unlabeledStatement(retained).(type) {
	case *ast.AssignStmt:
		if singleAssignment(info, update, token.ASSIGN, index) {
			match.values, ok = appendedValues(info, update.Rhs[0], store.Rhs[0], index)
			match.appended = true
		} else if singleAssignment(info, update, token.ADD_ASSIGN, index) {
			match.addition = ast.Unparen(update.Rhs[0])
			match.values = []ast.Expr{update.Rhs[0]}
			ok = sameGuardSyntax(info, update.Rhs[0], store.Rhs[0])
		} else {
			ok = false
		}
	case *ast.IncDecStmt:
		ok = update.Tok == token.INC &&
			sameGuardSyntax(info, update.X, index) &&
			isIntegerLiteralOne(info, store.Rhs[0])
	default:
		ok = false
	}
	if !ok {
		return redundantMapAccessGuardMatch{}, false
	}
	for _, value := range match.values {
		if referencesObject(info, value, found) {
			return redundantMapAccessGuardMatch{}, false
		}
	}
	return match, true
}

func singleAssignment(
	info *types.Info,
	statement *ast.AssignStmt,
	operator token.Token,
	target *ast.IndexExpr,
) bool {
	return statement.Tok == operator &&
		len(statement.Lhs) == 1 &&
		len(statement.Rhs) == 1 &&
		sameGuardSyntax(info, statement.Lhs[0], target)
}

// appendedValues matches append(m[key], values...) against T{values...} and
// returns the values.
func appendedValues(
	info *types.Info,
	update ast.Expr,
	store ast.Expr,
	index *ast.IndexExpr,
) ([]ast.Expr, bool) {
	call, ok := ast.Unparen(update).(*ast.CallExpr)
	literal, literalOK := ast.Unparen(store).(*ast.CompositeLit)
	if !ok ||
		!literalOK ||
		!isUniverseBuiltin(info, call.Fun, "append") ||
		call.Ellipsis.IsValid() ||
		len(call.Args) < 2 ||
		!sameGuardSyntax(info, call.Args[0], index) ||
		len(literal.Elts) != len(call.Args) - 1 {
		return nil, false
	}
	values := call.Args[1:]
	for position, value := range values {
		if !sameGuardSyntax(info, value, literal.Elts[position]) {
			return nil, false
		}
	}
	return values, true
}

// isIntegerLiteralOne matches Staticcheck's IntegerLiteral "1": an integer
// literal, optionally signed, whose constant value is one.
func isIntegerLiteralOne(info *types.Info, expression ast.Expr) bool {
	if !isSignedIntegerLiteral(expression) {
		return false
	}
	value := info.Types[ast.Unparen(expression)].Value
	return value != nil && value.ExactString() == "1"
}

func isSignedIntegerLiteral(expression ast.Expr) bool {
	switch expression := ast.Unparen(expression).(type) {
	case *ast.BasicLit:
		return expression.Kind == token.INT
	case *ast.UnaryExpr:
		return (expression.Op == token.ADD || expression.Op == token.SUB) &&
			isSignedIntegerLiteral(expression.X)
	default:
		return false
	}
}
