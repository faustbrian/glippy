package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
)

type compareForEqualRule struct{}

const useBytesEqualFix = "use-bytes-equal"

// NewCompareForEqualRule constructs the rule for bytes.Compare results
// compared with zero only to test equality.
func NewCompareForEqualRule() Rule {
	return compareForEqualRule{}
}

func (compareForEqualRule) Metadata() Metadata {
	return Metadata{
		ID: "compare-for-equal",
		Summary: "detects bytes.Compare results compared with zero to test equality",
		Documentation: "bytes.Compare orders two byte slices; comparing its result with zero using == or != only asks whether they are equal. bytes.Equal answers that directly, treats nil and empty slices the same way, and states the intent. This is Staticcheck's S1004.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeBinaryExpr},
		Categories: []Category{CategoryStyle, CategoryComplexity},
		Fixes: []FixMetadata{
			{
				Name: useBytesEqualFix,
				Description: "replace the comparison with bytes.Equal, negated for !=",
				Safety: FixSafe,
			},
		},
		KnownLimitations: []string{
			"Only a bytes.Compare call written as a package-qualified selector on the left of == 0 or != 0 is reported; the reversed form, such as 0 == bytes.Compare(a, b), and dot imports are not.",
			"Ordering comparisons such as < 0 and > 0 are not reported.",
			"A comparison whose result is converted to a defined boolean type is reported without a fix, because bytes.Equal returns bool.",
			"A diagnostic has no automatic fix when replacing the comparison would discard a comment.",
		},
		Examples: []Example{
			{
				Title: "Test byte slices for equality with bytes.Equal",
				Incorrect: "if bytes.Compare(got, want) != 0 {\n\treturn errMismatch\n}",
				Correct: "if !bytes.Equal(got, want) {\n\treturn errMismatch\n}",
			},
		},
	}
}

func (compareForEqualRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	comparison, ok := node.(*ast.BinaryExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"compare-for-equal requires a binary expression and type information",
		)
	}
	if comparison.Op != token.EQL && comparison.Op != token.NEQ {
		return nil, nil
	}
	call, qualifier := packageSelectorCall(ctx.Info(), comparison.X, "bytes")
	if call == nil || qualifier.function != "Compare" {
		return nil, nil
	}
	value := ctx.Info().Types[comparison.Y].Value
	if value == nil || value.Kind() != constant.Int || !constantEquals(value, 0) {
		return nil, nil
	}
	replacement := qualifier.ident.Name + ".Equal"
	if comparison.Op == token.NEQ {
		replacement = "!" + replacement
	}
	return selectorCallComparisonFinding(
		ctx,
		comparison,
		call,
		selectorCallComparison{
			messageKey: "compare-for-equal",
			message: "use " + replacement + " to test byte slices for equality",
			help: "bytes.Equal reports whether bytes.Compare would return zero",
			fix: useBytesEqualFix,
			replacement: replacement,
		},
	)
}
