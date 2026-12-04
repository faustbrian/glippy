package rules

import (
	"fmt"
	"go/ast"
	"go/types"
)

type redundantDeleteGuardRule struct{}

const redundantDeleteGuardFix = "remove-delete-guard"

// NewRedundantDeleteGuardRule constructs the rule for membership checks whose
// only statement deletes the checked key.
func NewRedundantDeleteGuardRule() Rule {
	return redundantDeleteGuardRule{}
}

func (redundantDeleteGuardRule) Metadata() Metadata {
	return Metadata{
		ID: "redundant-delete-guard",
		Summary: "detects membership checks around delete of the same key",
		Documentation: "Deleting a key that a map does not hold, or deleting from a nil map, does nothing, so checking that the key is present before deleting it adds a lookup and a branch without changing behavior. This is Staticcheck's S1033.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeIfStmt},
		Categories: []Category{CategoryStyle, CategoryComplexity},
		Fixes: []FixMetadata{
			{
				Name: redundantDeleteGuardFix,
				Description: "replace the if statement with the delete call",
				Safety: FixSafe,
			},
		},
		KnownLimitations: []string{
			"Only if _, ok := m[key]; ok { delete(m, key) } with no other statements and no else branch or an empty one is reported, where the map and key expressions are the same after removing parentheses and every identifier denotes the same object.",
			"A diagnostic has no automatic fix when the map or key expression may have side effects, which follows Staticcheck's test and counts every call, including conversions and len and cap, every receive, and taking an address, because the guard evaluates them twice and the fix once.",
			"A delete wrapped in an extra block, such as if _, ok := m[key]; ok { { delete(m, key) } }, is not reported, unlike Staticcheck.",
			"A diagnostic has no automatic fix when removing the if statement would discard a comment, or when the if statement is the else branch of another if statement.",
		},
		Examples: []Example{
			{
				Title: "Delete the key directly",
				Incorrect: "if _, ok := cache[key]; ok {\n\tdelete(cache, key)\n}",
				Correct: "delete(cache, key)",
			},
		},
	}
}

func (redundantDeleteGuardRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	statement, ok := node.(*ast.IfStmt)
	if !ok {
		return nil, fmt.Errorf("redundant-delete-guard requires an if statement")
	}
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("redundant-delete-guard requires type information")
	}
	index, retained := redundantDeleteGuardStatement(ctx.Info(), statement)
	if retained == nil {
		return nil, nil
	}
	statementRange, err := ctx.Range(statement)
	if err != nil {
		return nil, err
	}
	finding := Finding{
		MessageKey: "redundant-delete-guard",
		Message: "unnecessary guard around call to delete",
		Range: statementRange,
		Help: "delete does nothing when the key is absent; call it directly",
	}
	if guardMayHaveSideEffects(index) {
		return []Finding{finding}, nil
	}
	redundantGuardFix(
		ctx,
		statement,
		retained,
		&finding,
		redundantDeleteGuardFix,
		FixSafe,
		"removing the guard would remove comments",
	)
	return []Finding{finding}, nil
}

// redundantDeleteGuardStatement returns the map index expression and the
// guarded statement when the if statement has Staticcheck S1033's shape.
func redundantDeleteGuardStatement(
	info *types.Info,
	statement *ast.IfStmt,
) (*ast.IndexExpr, ast.Stmt) {
	index, _ := commaOkMapGuard(info, statement)
	retained := singleStatement(statement.Body)
	if index == nil || retained == nil || !elseIsEmpty(statement) {
		return nil, nil
	}
	expression, ok := unlabeledStatement(retained).(*ast.ExprStmt)
	if !ok {
		return nil, nil
	}
	call, ok := ast.Unparen(expression.X).(*ast.CallExpr)
	if !ok ||
		!isUniverseBuiltin(info, call.Fun, "delete") ||
		len(call.Args) != 2 ||
		!sameGuardSyntax(info, index.X, call.Args[0]) ||
		!sameGuardSyntax(info, index.Index, call.Args[1]) {
		return nil, nil
	}
	return index, retained
}
