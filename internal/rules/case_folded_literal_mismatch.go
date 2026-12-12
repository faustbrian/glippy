package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"strconv"
)

type caseFoldedLiteralMismatchRule struct{}

// NewCaseFoldedLiteralMismatchRule constructs the rule for constant strings
// compared with a case-folded value they can never equal.
func NewCaseFoldedLiteralMismatchRule() Rule {
	return caseFoldedLiteralMismatchRule{}
}

func (caseFoldedLiteralMismatchRule) Metadata() Metadata {
	return Metadata{
		ID: "case-folded-literal-mismatch",
		Summary: "detects constant strings compared with a case-folded value they can never equal",
		Documentation: "The result of strings.ToLower never contains an ASCII uppercase letter, and the result of strings.ToUpper never contains an ASCII lowercase letter. A switch case or equality comparison that tests such a result against a constant string containing an ASCII letter of the other case can never match, so the branch is dead and the intended input is silently unhandled.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetCorrectness, PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeSwitchStmt, NodeBinaryExpr},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only direct strings.ToLower and strings.ToUpper calls used as a switch tag or as one operand of == or != are recognized; values stored in variables first are not followed.",
			"Only ASCII letters decide a mismatch, because some non-ASCII cased letters, such as ϒ or ß, have no simple case mapping and survive the folding call unchanged; a constant whose only mismatched letters are outside ASCII is not reported.",
			"No fix is offered because the intended literal, folding function, or comparison is a program decision.",
		},
		Examples: []Example{
			{
				Title: "Compare with a lowercase literal",
				Incorrect: "switch strings.ToLower(method) { case \"GET\": return read() }",
				Correct: "switch strings.ToLower(method) { case \"get\": return read() }",
			},
		},
	}
}

func (caseFoldedLiteralMismatchRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("case-folded-literal-mismatch requires type information")
	}
	info := ctx.Info()
	var candidates []ast.Expr
	var folding string
	switch value := node.(type) {
	case *ast.SwitchStmt:
		folding = caseFoldingFunction(info, value.Tag)
		if folding == "" {
			return nil, nil
		}
		for _, statement := range value.Body.List {
			clause, _ := statement.(*ast.CaseClause)
			if clause != nil {
				candidates = append(candidates, clause.List...)
			}
		}
	case *ast.BinaryExpr:
		if value.Op != token.EQL && value.Op != token.NEQ {
			return nil, nil
		}
		if folding = caseFoldingFunction(info, value.X); folding != "" {
			candidates = []ast.Expr{value.Y}
		} else if folding = caseFoldingFunction(info, value.Y); folding != "" {
			candidates = []ast.Expr{value.X}
		}
	default:
		return nil, fmt.Errorf(
			"case-folded-literal-mismatch requires a switch statement or binary expression",
		)
	}
	findings := make([]Finding, 0)
	for _, candidate := range candidates {
		text, ok := constantString(info, candidate)
		if !ok || !containsFoldedAwayLetter(text, folding) {
			continue
		}
		range_, err := ctx.Range(candidate)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "case-folded-literal-mismatch",
				Message: fmt.Sprintf(
					"constant %s can never equal the result of strings.%s",
					strconv.Quote(text),
					folding,
				),
				Range: range_,
				Help: fmt.Sprintf(
					"compare with the %s form of the constant or remove the dead comparison",
					foldedCaseName(folding),
				),
			},
		)
	}
	return findings, nil
}

// caseFoldingFunction returns "ToLower" or "ToUpper" when the expression is a
// direct call of that strings package function, and an empty string
// otherwise.
func caseFoldingFunction(info *types.Info, expression ast.Expr) string {
	call, _ := ast.Unparen(expression).(*ast.CallExpr)
	if call == nil || len(call.Args) != 1 {
		return ""
	}
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil {
		return ""
	}
	object := info.Uses[selector.Sel]
	for _, name := range []string{"ToLower", "ToUpper"} {
		if exactPackageFunction(object, "strings", name) {
			return name
		}
	}
	return ""
}

func constantString(info *types.Info, expression ast.Expr) (string, bool) {
	value := info.Types[expression].Value
	if value == nil || value.Kind() != constant.String {
		return "", false
	}
	return constant.StringVal(value), true
}

// containsFoldedAwayLetter reports whether the text contains an ASCII letter
// that the folding function never produces.
func containsFoldedAwayLetter(text string, folding string) bool {
	for index := range len(text) {
		character := text[index]
		if folding == "ToLower" && 'A' <= character && character <= 'Z' {
			return true
		}
		if folding == "ToUpper" && 'a' <= character && character <= 'z' {
			return true
		}
	}
	return false
}

func foldedCaseName(folding string) string {
	if folding == "ToLower" {
		return "lowercase"
	}
	return "uppercase"
}
