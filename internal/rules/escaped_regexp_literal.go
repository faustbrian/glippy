package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"strings"
)

type escapedRegexpLiteralRule struct{}

const escapedRegexpLiteralFix = "use-raw-string"

// escapedRegexpPatternFunctions lists the regexp package functions whose
// first argument is a pattern.
var escapedRegexpPatternFunctions = []string{
	"Compile",
	"CompilePOSIX",
	"Match",
	"MatchReader",
	"MatchString",
	"MustCompile",
	"MustCompilePOSIX",
}

// NewEscapedRegexpLiteralRule constructs the rule for regular expression
// patterns written as interpreted string literals that double every
// backslash.
func NewEscapedRegexpLiteralRule() Rule {
	return escapedRegexpLiteralRule{}
}

func (escapedRegexpLiteralRule) Metadata() Metadata {
	return Metadata{
		ID: "escaped-regexp-literal",
		Summary: "detects regexp patterns that escape backslashes in an interpreted string literal",
		Documentation: "A regular expression pattern written as an interpreted string literal has to escape each backslash twice, once for Go and once for the regexp syntax, so \"\\\\.\" means a literal dot. A raw string literal such as `\\.` holds the pattern exactly as the regexp package reads it. This is Staticcheck's S1007.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryStyle},
		Fixes: []FixMetadata{
			{
				Name: escapedRegexpLiteralFix,
				Description: "rewrite the pattern as a raw string literal with the same value",
				Safety: FixSafe,
			},
		},
		KnownLimitations: []string{
			"Only a string literal passed directly as the pattern is reported; constants, variables, and concatenations are not.",
			"Literals that use any escape other than \\\\, contain a backquote, or contain a carriage return are not reported, because a raw string literal cannot hold the same value.",
			"Staticcheck checks regexp.Compile and regexp.MustCompile; this rule also checks the POSIX variants and regexp.Match, regexp.MatchReader, and regexp.MatchString.",
		},
		Examples: []Example{
			{
				Title: "Write the pattern as a raw string",
				Incorrect: "regexp.MustCompile(\"\\\\d+\\\\.\\\\d+\")",
				Correct: "regexp.MustCompile(`\\d+\\.\\d+`)",
			},
		},
	}
}

func (escapedRegexpLiteralRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok {
		return nil, fmt.Errorf("escaped-regexp-literal requires a call expression")
	}
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("escaped-regexp-literal requires type information")
	}
	if len(call.Args) == 0 {
		return nil, nil
	}
	function, found := regexpPatternFunction(ctx, call.Fun)
	if !found {
		return nil, nil
	}
	literal, isLiteral := ast.Unparen(call.Args[0]).(*ast.BasicLit)
	if !isLiteral || literal.Kind != token.STRING {
		return nil, nil
	}
	raw, convertible := rawRegexpLiteral(literal.Value)
	if !convertible {
		return nil, nil
	}
	literalRange, err := ctx.Range(literal)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "escaped-regexp-literal",
			Message: "pattern passed to regexp." +
				function +
				" escapes backslashes in an interpreted string literal",
			Range: literalRange,
			Help: "write the pattern as a raw string literal",
			Fixes: []Fix{
				{
					Name: escapedRegexpLiteralFix,
					Safety: FixSafe,
					Edits: []Edit{{Range: literalRange, NewText: raw}},
				},
			},
		},
	}, nil
}

func regexpPatternFunction(ctx *TypesContext, expression ast.Expr) (string, bool) {
	// Methods such as (*regexp.Regexp).MatchString take the subject text,
	// not a pattern.
	if selector, isSelector := ast.Unparen(expression).(*ast.SelectorExpr);
		isSelector && ctx.Info().Selections[selector] != nil {
		return "", false
	}
	for _, name := range escapedRegexpPatternFunctions {
		if isStandardFunction(ctx.Info(), expression, "regexp", name) {
			return name, true
		}
	}
	return "", false
}

// rawRegexpLiteral returns the raw string literal with the same value as an
// interpreted literal whose only escapes are doubled backslashes, and reports
// whether such a literal exists.
func rawRegexpLiteral(literal string) (string, bool) {
	if !strings.HasPrefix(literal, `"`) || !strings.Contains(literal, `\\`) {
		return "", false
	}
	escaped := false
	for _, character := range literal {
		switch {
		case escaped && character != '\\':
			return "", false
		case character == '\\':
			escaped = !escaped
		}
	}
	value := strings.ReplaceAll(literal[1:len(literal) - 1], `\\`, `\`)
	if strings.ContainsAny(value, "`\r") {
		return "", false
	}
	return "`" + value + "`", true
}
