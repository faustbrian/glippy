package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"math"
	"strconv"
	"strings"
)

type approximateMathConstantRule struct{}

// NewApproximateMathConstantRule constructs the rule for float literals that
// approximate a math package constant.
func NewApproximateMathConstantRule() Rule {
	return approximateMathConstantRule{}
}

// knownMathConstant is one math package constant with the shortest literal
// length, in characters, that still counts as an approximation of it.
type knownMathConstant struct {
	name string
	value float64
	minimumLength int
}

// The lengths follow rust-clippy's approx_constant table: a literal must be
// longer than the minimum, so 3.14 approximates Pi but 2.72 does not
// approximate E. Constants without a clippy counterpart use the common five.
var knownMathConstants = []knownMathConstant{
	{name: "E", value: math.E, minimumLength: 4},
	{name: "Pi", value: math.Pi, minimumLength: 3},
	{name: "Phi", value: math.Phi, minimumLength: 5},
	{name: "Sqrt2", value: math.Sqrt2, minimumLength: 5},
	{name: "SqrtE", value: math.SqrtE, minimumLength: 5},
	{name: "SqrtPi", value: math.SqrtPi, minimumLength: 5},
	{name: "SqrtPhi", value: math.SqrtPhi, minimumLength: 5},
	{name: "Ln2", value: math.Ln2, minimumLength: 5},
	{name: "Log2E", value: math.Log2E, minimumLength: 5},
	{name: "Ln10", value: math.Ln10, minimumLength: 5},
	{name: "Log10E", value: math.Log10E, minimumLength: 5},
}

func (approximateMathConstantRule) Metadata() Metadata {
	return Metadata{
		ID: "approximate-math-constant",
		Summary: "detects float literals that approximate a math package constant",
		Documentation: "A float literal such as 3.14159 or 2.718 that truncates or rounds a constant from the math package, such as math.Pi or math.E, loses precision the named constant keeps and hides which value was meant. The math constants are untyped and exact, so they can replace the literal in any float expression.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireSyntax,
		NodeInterests: []NodeKind{NodeBasicLit},
		Categories: []Category{CategoryStyle, CategoryMaintainability},
		KnownLimitations: []string{
			"Only decimal float literals are compared; hexadecimal floats, imaginary literals, and constant expressions such as 22.0 / 7 are not.",
			"Only the constants the math package declares are recognized: E, Pi, Phi, Sqrt2, SqrtE, SqrtPi, SqrtPhi, Ln2, Log2E, Ln10, and Log10E. Derived values such as Pi / 2 or 2 * Pi are not.",
			"A literal must be longer than a per-constant minimum, so short values such as 3.1 or 2.72 are not reported.",
			"No fix is offered because the named constant changes the value, which a test expectation or external format may depend on.",
		},
		Examples: []Example{
			{
				Title: "Use the named constant",
				Incorrect: "area := 3.14159 * radius * radius",
				Correct: "area := math.Pi * radius * radius",
			},
		},
	}
}

func (approximateMathConstantRule) RunSyntax(ctx *Context, node ast.Node) ([]Finding, error) {
	literal, ok := node.(*ast.BasicLit)
	if !ok || ctx == nil {
		return nil, fmt.Errorf("approximate-math-constant requires a basic literal")
	}
	if literal.Kind != token.FLOAT {
		return nil, nil
	}
	constant, found := approximatedMathConstant(literal.Value)
	if !found {
		return nil, nil
	}
	range_, err := ctx.Range(literal)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "approximate-math-constant",
			Message: fmt.Sprintf(
				"literal %s approximates math.%s",
				literal.Value,
				constant.name,
			),
			Range: range_,
			Help: fmt.Sprintf("use math.%s", constant.name),
		},
	}, nil
}

// approximatedMathConstant returns the first known constant that a decimal
// float literal truncates or rounds, using clippy's approx_constant test.
func approximatedMathConstant(literal string) (knownMathConstant, bool) {
	text := strings.ReplaceAll(literal, "_", "")
	if strings.HasPrefix(text, "0x") || strings.HasPrefix(text, "0X") {
		return knownMathConstant{}, false
	}
	if strings.HasPrefix(text, ".") {
		// Rust has no leading-dot literals; compare .69315 as 0.69315.
		text = "0" + text
	}
	value, err := strconv.ParseFloat(text, 64)
	if err != nil {
		return knownMathConstant{}, false
	}
	for _, constant := range knownMathConstants {
		if approximatesConstant(constant, text, value) {
			return constant, true
		}
	}
	return knownMathConstant{}, false
}

func approximatesConstant(constant knownMathConstant, text string, value float64) bool {
	if len(text) <= constant.minimumLength {
		return false
	}
	shortest := strconv.FormatFloat(value, 'f', -1, 64)
	if len(shortest) > constant.minimumLength &&
		strings.HasPrefix(strconv.FormatFloat(constant.value, 'f', -1, 64), shortest) {
		return true
	}
	precision := 0
	if dot := strings.IndexByte(text, '.'); dot >= 0 {
		precision = len(text) - dot - 1
	}
	rounded := strconv.FormatFloat(constant.value, 'f', precision, 64)
	if len(rounded) < len(text) {
		rounded = strings.Repeat("0", len(text) - len(rounded)) + rounded
	}
	return rounded == text
}
