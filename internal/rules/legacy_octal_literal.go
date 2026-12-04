package rules

import (
	"fmt"
	"go/ast"
	"go/token"
)

type legacyOctalLiteralRule struct{}

const legacyOctalLiteralFix = "use-0o-prefix"

// NewLegacyOctalLiteralRule constructs the rule for integer literals written
// with the legacy leading-zero octal prefix.
func NewLegacyOctalLiteralRule() Rule {
	return legacyOctalLiteralRule{}
}

func (legacyOctalLiteralRule) Metadata() Metadata {
	return Metadata{
		ID: "legacy-octal-literal",
		Summary: "detects octal integer literals written with a bare leading zero instead of 0o",
		Documentation: "Since Go 1.13 an octal integer literal can say so with the 0o prefix. The legacy spelling with a bare leading zero, such as 0644, reads like a decimal number with padding, so 0100 looks like one hundred but is sixty-four. 100 Go Mistakes #17 recommends 0o for every octal literal, and gofumpt rewrote these literals until Glippy's formatter replaced it.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireSyntax,
		NodeInterests: []NodeKind{NodeBasicLit},
		Categories: []Category{CategoryStyle},
		Fixes: []FixMetadata{
			{
				Name: legacyOctalLiteralFix,
				Description: "insert o after the leading zero",
				Safety: FixSafe,
			},
		},
		KnownLimitations: []string{
			"Only integer literals are reported; a leading zero on an imaginary literal such as 0123i is decimal, and floating-point literals are never octal.",
		},
		Examples: []Example{
			{
				Title: "Spell octal literals with 0o",
				Incorrect: "os.WriteFile(path, data, 0644)",
				Correct: "os.WriteFile(path, data, 0o644)",
			},
		},
	}
}

func (legacyOctalLiteralRule) RunSyntax(ctx *Context, node ast.Node) ([]Finding, error) {
	literal, ok := node.(*ast.BasicLit)
	if !ok {
		return nil, fmt.Errorf("legacy-octal-literal requires a basic literal")
	}
	if ctx == nil {
		return nil, fmt.Errorf("legacy-octal-literal requires a syntax context")
	}
	if !legacyOctalSpelling(literal) {
		return nil, nil
	}
	literalRange, err := ctx.Range(literal)
	if err != nil {
		return nil, err
	}
	prefixRange, err := ctx.PositionRange(literal.ValuePos, literal.ValuePos + 1)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "legacy-octal-literal",
			Message: fmt.Sprintf(
				"octal literal %s uses the legacy leading-zero prefix",
				literal.Value,
			),
			Range: literalRange,
			Help: "write it as 0o" + literal.Value[1:],
			Fixes: []Fix{
				{
					Name: legacyOctalLiteralFix,
					Safety: FixSafe,
					Edits: []Edit{{Range: prefixRange, NewText: "0o"}},
				},
			},
		},
	}, nil
}

// legacyOctalSpelling reports whether the literal is an integer that starts
// with a bare zero followed by another digit or an underscore, which Go
// reads as octal.
func legacyOctalSpelling(literal *ast.BasicLit) bool {
	if literal.Kind != token.INT || len(literal.Value) < 2 || literal.Value[0] != '0' {
		return false
	}
	next := literal.Value[1]
	return next == '_' || '0' <= next && next <= '7'
}
