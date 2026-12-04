package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"

	"github.com/faustbrian/glippy/internal/source"
)

type indexForContainsRule struct{}

const useContainsFix = "use-contains"

// NewIndexForContainsRule constructs the rule for strings and bytes Index
// calls compared with -1 or 0 only to test whether a match exists.
func NewIndexForContainsRule() Rule {
	return indexForContainsRule{}
}

func (indexForContainsRule) Metadata() Metadata {
	return Metadata{
		ID: "index-for-contains",
		Summary: "detects Index, IndexAny, and IndexRune results compared only to test for a match",
		Documentation: "Comparing the result of strings.Index, strings.IndexAny, or strings.IndexRune, or their bytes counterparts, with -1 or 0 only asks whether a match exists. Contains, ContainsAny, and ContainsRune are defined as exactly that comparison and say so directly. This is Staticcheck's S1003.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeBinaryExpr},
		Categories: []Category{CategoryStyle, CategoryComplexity},
		Fixes: []FixMetadata{
			{
				Name: useContainsFix,
				Description: "replace the comparison with the matching Contains call, negated when the comparison tests for no match",
				Safety: FixSafe,
			},
		},
		KnownLimitations: []string{
			"Only a call written as a package-qualified selector on the left of the comparison is reported; the reversed form, such as -1 != strings.Index(s, sub), and dot imports are not.",
			"Comparisons that are not exact match tests, such as > 0, >= -1, or != 0, are not reported.",
			"A comparison whose result is converted to a defined boolean type is reported without a fix, because the Contains call returns bool.",
			"A diagnostic has no automatic fix when replacing the comparison would discard a comment.",
		},
		Examples: []Example{
			{
				Title: "Test for a substring with Contains",
				Incorrect: "if strings.Index(line, \"#\") != -1 {\n\treturn\n}",
				Correct: "if strings.Contains(line, \"#\") {\n\treturn\n}",
			},
		},
	}
}

// indexForContainsReplacements maps each Index function to the Contains
// function defined as its result being non-negative.
var indexForContainsReplacements = map[string]string{
	"Index": "Contains",
	"IndexAny": "ContainsAny",
	"IndexRune": "ContainsRune",
}

func (indexForContainsRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	comparison, ok := node.(*ast.BinaryExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"index-for-contains requires a binary expression and type information",
		)
	}
	call, qualifier, found := indexForContainsMatch(ctx.Info(), comparison)
	if call == nil {
		return nil, nil
	}
	replacement := qualifier.ident.Name + "." + indexForContainsReplacements[qualifier.function]
	if !found {
		replacement = "!" + replacement
	}
	return selectorCallComparisonFinding(
		ctx,
		comparison,
		call,
		selectorCallComparison{
			messageKey: "index-for-contains",
			message: "use " + replacement + " to test for a match",
			help: "Contains, ContainsAny, and ContainsRune report whether the Index result is non-negative",
			fix: useContainsFix,
			replacement: replacement,
		},
	)
}

// indexForContainsMatch returns the Index call and its package qualifier
// when the comparison is an exact match test of that call, with whether it
// tests for a match (true) or for no match (false). The call is nil when the
// comparison is not such a test.
func indexForContainsMatch(
	info *types.Info,
	comparison *ast.BinaryExpr,
) (*ast.CallExpr, packageQualifier, bool) {
	call, qualifier := packageSelectorCall(info, comparison.X, "strings", "bytes")
	if call == nil || indexForContainsReplacements[qualifier.function] == "" {
		return nil, packageQualifier{}, false
	}
	found, matched := indexComparisonOutcome(info.Types[comparison.Y].Value, comparison.Op)
	if !matched {
		return nil, packageQualifier{}, false
	}
	return call, qualifier, found
}

// indexComparisonOutcome reports whether comparing an Index result with the
// constant tests for a match (true) or for no match (false), and whether the
// comparison is such a test at all.
func indexComparisonOutcome(value constant.Value, operator token.Token) (bool, bool) {
	if value == nil || value.Kind() != constant.Int {
		return false, false
	}
	switch {
	case constantEquals(value, -1):
		switch operator {
		case token.GTR, token.NEQ:
			return true, true
		case token.EQL:
			return false, true
		}
	case constantEquals(value, 0):
		switch operator {
		case token.GEQ:
			return true, true
		case token.LSS:
			return false, true
		}
	}
	return false, false
}

// packageQualifier is the package identifier of a package-qualified call,
// the imported package's path, and the selected function's name.
type packageQualifier struct {
	ident *ast.Ident
	path string
	function string
}

// packageSelectorCall returns the call when the expression is a call whose
// function is written as a selector on an imported package with one of the
// given paths. Every exported function of those packages is a plain
// function, so the selected name identifies it.
func packageSelectorCall(
	info *types.Info,
	expression ast.Expr,
	paths ...string,
) (*ast.CallExpr, packageQualifier) {
	call, _ := ast.Unparen(expression).(*ast.CallExpr)
	if call == nil {
		return nil, packageQualifier{}
	}
	selector, _ := call.Fun.(*ast.SelectorExpr)
	if selector == nil {
		return nil, packageQualifier{}
	}
	ident, _ := selector.X.(*ast.Ident)
	if ident == nil {
		return nil, packageQualifier{}
	}
	name, _ := info.Uses[ident].(*types.PkgName)
	if name == nil {
		return nil, packageQualifier{}
	}
	for _, path := range paths {
		if name.Imported().Path() == path {
			return call, packageQualifier{
				ident: ident,
				path: path,
				function: selector.Sel.Name,
			}
		}
	}
	return nil, packageQualifier{}
}

type selectorCallComparison struct {
	messageKey string
	message string
	help string
	fix string
	replacement string
}

// selectorCallComparisonFinding reports a comparison of a package function
// call and offers to replace the comparison with another function of the
// same package, called with the same parenthesized argument list.
func selectorCallComparisonFinding(
	ctx *TypesContext,
	comparison *ast.BinaryExpr,
	call *ast.CallExpr,
	report selectorCallComparison,
) ([]Finding, error) {
	comparisonRange, err := ctx.Range(comparison)
	if err != nil {
		return nil, err
	}
	argumentsRange := nestedRange(comparisonRange, comparison, call.Lparen, call.Rparen + 1)
	finding := Finding{
		MessageKey: report.messageKey,
		Message: report.message,
		Range: comparisonRange,
		Help: report.help,
	}
	if !isFixSafeBoolean(ctx.Info().Types[comparison].Type) {
		return []Finding{finding}, nil
	}
	if commentsOutsideRetainedRange(ctx.File().Comments(), comparisonRange, argumentsRange) {
		finding.WithheldFixes = commentWithheldFix(
			report.fix,
			"replacing the comparison would remove comments",
		)
		return []Finding{finding}, nil
	}
	arguments, _ := ctx.File().Slice(argumentsRange)
	finding.Fixes = []Fix{
		{
			Name: report.fix,
			Safety: FixSafe,
			Edits: []Edit{
				{Range: comparisonRange, NewText: report.replacement + arguments},
			},
		},
	}
	return []Finding{finding}, nil
}

// nestedRange maps positions inside a node to physical offsets using the
// node's already mapped range, since offsets within one file differ exactly
// as their positions do.
func nestedRange(outer source.Range, node ast.Node, start, end token.Pos) source.Range {
	return source.Range{
		Start: outer.Start + int(start - node.Pos()),
		End: outer.Start + int(end - node.Pos()),
	}
}
