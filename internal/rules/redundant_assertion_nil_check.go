package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"

	"github.com/faustbrian/glippy/internal/source"
)

type redundantAssertionNilCheckRule struct{}

const redundantAssertionNilCheckFix = "remove-assertion-nil-check"

// NewRedundantAssertionNilCheckRule constructs the rule for nil checks that a
// successful comma-ok type assertion already implies.
func NewRedundantAssertionNilCheckRule() Rule {
	return redundantAssertionNilCheckRule{}
}

func (redundantAssertionNilCheckRule) Metadata() Metadata {
	return Metadata{
		ID: "redundant-assertion-nil-check",
		Summary: "detects nil checks implied by a successful comma-ok type assertion",
		Documentation: "A comma-ok type assertion on a nil interface value always fails, so when its ok result is true the asserted value cannot be nil. Checking the value against nil next to ok, or around the assertion, repeats what ok already says. This is Staticcheck's S1020.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeIfStmt},
		Categories: []Category{CategoryStyle, CategoryComplexity},
		Fixes: []FixMetadata{
			{
				Name: redundantAssertionNilCheckFix,
				Description: "drop the nil check and keep the comma-ok test",
				Safety: FixSafe,
			},
		},
		KnownLimitations: []string{
			"Only the shapes Staticcheck matches are reported: an if statement whose initializer is _, ok := x.(T) or _, ok = x.(T) and whose condition is ok && x != nil or x != nil && ok, and an if x != nil statement without an else branch, or with an empty one, whose only statement is an if with that initializer, the condition ok, and no else branch or an empty one. Parentheses around any part are ignored.",
			"The asserted value must be an identifier, and nil checks written as nil != x are not matched, as in Staticcheck. Unlike Staticcheck, a labeled inner if statement is not matched.",
			"The fix for the nested form is withheld when the inner initializer assigns to an existing ok with =, because removing the outer check would then assign ok when the value is nil.",
			"The fix for the nested form is withheld when the inner statement contains a multi-line raw string literal or a line that does not carry the inner indentation, because its lines are moved one level out.",
			"A diagnostic has no automatic fix when removing the nil check would discard a comment.",
		},
		Examples: []Example{
			{
				Title: "Rely on ok",
				Incorrect: "if _, ok := value.(fmt.Stringer); ok && value != nil {}",
				Correct: "if _, ok := value.(fmt.Stringer); ok {}",
			},
		},
	}
}

func (redundantAssertionNilCheckRule) RunTypes(
	ctx *TypesContext,
	node ast.Node,
) ([]Finding, error) {
	statement, ok := node.(*ast.IfStmt)
	if !ok {
		return nil, fmt.Errorf("redundant-assertion-nil-check requires an if statement")
	}
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("redundant-assertion-nil-check requires type information")
	}
	if statement.Init != nil {
		return assertionNilCheckInCondition(ctx, statement)
	}
	return assertionNilCheckAround(ctx, statement)
}

// assertionNilCheckInCondition reports if _, ok := x.(T); ok && x != nil.
func assertionNilCheckInCondition(ctx *TypesContext, statement *ast.IfStmt) ([]Finding, error) {
	info := ctx.Info()
	okObject, value, found := blankCommaOkAssertion(info, statement.Init)
	if !found {
		return nil, nil
	}
	condition, _ := ast.Unparen(statement.Cond).(*ast.BinaryExpr)
	if condition == nil || condition.Op != token.LAND {
		return nil, nil
	}
	var okOperand ast.Expr
	var nilCheck ast.Expr
	switch {
	case identifierOf(info, condition.X, okObject) &&
		nonNilComparisonOf(info, condition.Y, value):
		okOperand, nilCheck = condition.X, condition.Y
	case nonNilComparisonOf(info, condition.X, value) &&
		identifierOf(info, condition.Y, okObject):
		okOperand, nilCheck = condition.Y, condition.X
	default:
		return nil, nil
	}
	ranges, err := nodeRanges(ctx, condition, nilCheck, okOperand)
	if err != nil {
		return nil, err
	}
	conditionRange, nilRange, okRange := ranges[0], ranges[1], ranges[2]
	finding := assertionNilCheckFinding(nilRange, okObject, value)
	if commentsOutsideRetainedRange(ctx.File().Comments(), conditionRange, okRange) {
		finding.WithheldFixes = commentWithheldFix(
			redundantAssertionNilCheckFix,
			"removing the nil check would remove comments",
		)
		return []Finding{finding}, nil
	}
	finding.Fixes = []Fix{
		{
			Name: redundantAssertionNilCheckFix,
			Safety: FixSafe,
			Edits: []Edit{{Range: conditionRange, NewText: okObject.Name()}},
		},
	}
	return []Finding{finding}, nil
}

// assertionNilCheckAround reports if x != nil { if _, ok := x.(T); ok {} }.
func assertionNilCheckAround(ctx *TypesContext, outer *ast.IfStmt) ([]Finding, error) {
	info := ctx.Info()
	if !emptyElse(outer.Else) || len(outer.Body.List) != 1 {
		return nil, nil
	}
	inner, _ := outer.Body.List[0].(*ast.IfStmt)
	if inner == nil || inner.Init == nil || !emptyElse(inner.Else) {
		return nil, nil
	}
	okObject, value, found := blankCommaOkAssertion(info, inner.Init)
	if !found ||
		!identifierOf(info, inner.Cond, okObject) ||
		!nonNilComparisonOf(info, outer.Cond, value) {
		return nil, nil
	}
	ranges, err := nodeRanges(ctx, outer.Cond, outer, inner)
	if err != nil {
		return nil, err
	}
	nilRange, outerRange, innerRange := ranges[0], ranges[1], ranges[2]
	finding := assertionNilCheckFinding(nilRange, okObject, value)
	if commentsOutsideRetainedRange(ctx.File().Comments(), outerRange, innerRange) {
		finding.WithheldFixes = commentWithheldFix(
			redundantAssertionNilCheckFix,
			"removing the enclosing nil check would remove comments",
		)
		return []Finding{finding}, nil
	}
	if inner.Init.(*ast.AssignStmt).Tok != token.DEFINE {
		finding.Notes = []string{
			"no fix is offered because removing the enclosing nil check would assign ok when the value is nil",
		}
		return []Finding{finding}, nil
	}
	replacement, found := dedentedStatement(ctx, outerRange, innerRange, inner)
	if !found {
		finding.Notes = []string{
			"no fix is offered because the inner statement cannot move out one level without changing its text",
		}
		return []Finding{finding}, nil
	}
	finding.Fixes = []Fix{
		{
			Name: redundantAssertionNilCheckFix,
			Safety: FixSafe,
			Edits: []Edit{{Range: outerRange, NewText: replacement}},
		},
	}
	return []Finding{finding}, nil
}

func assertionNilCheckFinding(range_ source.Range, okObject, value types.Object) Finding {
	return Finding{
		MessageKey: "redundant-assertion-nil-check",
		Message: "when " + okObject.Name() + " is true, " + value.Name() + " can't be nil",
		Range: range_,
		Help: "rely on " + okObject.Name() + " and drop the nil check",
	}
}

// blankCommaOkAssertion matches _, ok := x.(T) and _, ok = x.(T) where x and
// ok are identifiers, and returns the objects of ok and x.
func blankCommaOkAssertion(
	info *types.Info,
	statement ast.Stmt,
) (types.Object, types.Object, bool) {
	assignment, _ := statement.(*ast.AssignStmt)
	if assignment == nil || len(assignment.Lhs) != 2 || len(assignment.Rhs) != 1 {
		return nil, nil, false
	}
	blank, _ := assignment.Lhs[0].(*ast.Ident)
	okIdentifier, _ := assignment.Lhs[1].(*ast.Ident)
	assertion, _ := ast.Unparen(assignment.Rhs[0]).(*ast.TypeAssertExpr)
	if blank == nil || blank.Name != "_" || okIdentifier == nil || assertion == nil {
		return nil, nil, false
	}
	valueIdentifier, _ := ast.Unparen(assertion.X).(*ast.Ident)
	if valueIdentifier == nil {
		return nil, nil, false
	}
	okObject := info.ObjectOf(okIdentifier)
	value := info.ObjectOf(valueIdentifier)
	if okObject == nil || value == nil {
		return nil, nil, false
	}
	return okObject, value, true
}

func identifierOf(info *types.Info, expression ast.Expr, object types.Object) bool {
	identifier, _ := ast.Unparen(expression).(*ast.Ident)
	return identifier != nil && info.ObjectOf(identifier) == object
}

// nonNilComparisonOf matches x != nil with the predeclared nil.
func nonNilComparisonOf(info *types.Info, expression ast.Expr, object types.Object) bool {
	comparison, _ := ast.Unparen(expression).(*ast.BinaryExpr)
	if comparison == nil ||
		comparison.Op != token.NEQ ||
		!identifierOf(info, comparison.X, object) {
		return false
	}
	identifier, _ := ast.Unparen(comparison.Y).(*ast.Ident)
	return identifier != nil && info.ObjectOf(identifier) == types.Universe.Lookup("nil")
}

func emptyElse(statement ast.Stmt) bool {
	if statement == nil {
		return true
	}
	block, _ := statement.(*ast.BlockStmt)
	return block != nil && len(block.List) == 0
}

// dedentedStatement returns the inner statement's source with one level of
// indentation, the difference between the inner and outer lines, removed from
// every line after the first. It reports false when a line does not carry
// that indentation or when the inner statement has a multi-line raw string
// literal, whose content would change.
func dedentedStatement(
	ctx *TypesContext,
	outerRange source.Range,
	innerRange source.Range,
	inner ast.Node,
) (string, bool) {
	text, _ := ctx.File().Slice(innerRange)
	outerIndent, outerFound := lineIndentation(ctx, outerRange.Start)
	innerIndent, innerFound := lineIndentation(ctx, innerRange.Start)
	if !outerFound ||
		!innerFound ||
		!strings.HasPrefix(innerIndent, outerIndent) ||
		len(innerIndent) == len(outerIndent) ||
		multiLineRawString(inner) {
		return "", false
	}
	extra := innerIndent[len(outerIndent):]
	lines := strings.Split(text, "\n")
	for index := 1; index < len(lines); index++ {
		switch {
		case strings.TrimSpace(lines[index]) == "":
			lines[index] = ""
		case strings.HasPrefix(lines[index], extra):
			lines[index] = lines[index][len(extra):]
		default:
			return "", false
		}
	}
	return strings.Join(lines, "\n"), true
}

// lineIndentation returns the whitespace before a source offset when only
// whitespace precedes it on its line.
func lineIndentation(ctx *TypesContext, offset int) (string, bool) {
	prefix, _ := ctx.File().Slice(source.Range{Start: 0, End: offset})
	indentation := prefix[strings.LastIndexByte(prefix, '\n') + 1:]
	return indentation, strings.TrimLeft(indentation, " \t") == ""
}

func multiLineRawString(node ast.Node) bool {
	found := false
	ast.Inspect(
		node,
		func(current ast.Node) bool {
			literal, _ := current.(*ast.BasicLit)
			if literal != nil &&
				literal.Kind == token.STRING &&
				strings.HasPrefix(literal.Value, "`") &&
				strings.Contains(literal.Value, "\n") {
				found = true
			}
			return !found
		},
	)
	return found
}

// nodeRanges maps syntax nodes to their physical source ranges, in order.
func nodeRanges(ctx *TypesContext, nodes ...ast.Node) ([]source.Range, error) {
	ranges := make([]source.Range, len(nodes))
	for index, node := range nodes {
		range_, err := ctx.Range(node)
		if err != nil {
			return nil, err
		}
		ranges[index] = range_
	}
	return ranges, nil
}
