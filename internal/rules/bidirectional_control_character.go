package rules

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/token"
	"unicode/utf8"

	"github.com/faustbrian/glippy/internal/source"
)

type bidirectionalControlCharacterRule struct{}

// NewBidirectionalControlCharacterRule constructs the rule for Unicode
// bidirectional control characters outside string literals.
func NewBidirectionalControlCharacterRule() Rule {
	return bidirectionalControlCharacterRule{}
}

// bidirectionalControlNames holds the embedding, override, and isolate
// controls that bidichk reports, by their Unicode names.
var bidirectionalControlNames = map[rune]string{
	'\u202a': "LEFT-TO-RIGHT EMBEDDING",
	'\u202b': "RIGHT-TO-LEFT EMBEDDING",
	'\u202c': "POP DIRECTIONAL FORMATTING",
	'\u202d': "LEFT-TO-RIGHT OVERRIDE",
	'\u202e': "RIGHT-TO-LEFT OVERRIDE",
	'\u2066': "LEFT-TO-RIGHT ISOLATE",
	'\u2067': "RIGHT-TO-LEFT ISOLATE",
	'\u2068': "FIRST STRONG ISOLATE",
	'\u2069': "POP DIRECTIONAL ISOLATE",
}

func (bidirectionalControlCharacterRule) Metadata() Metadata {
	return Metadata{
		ID: "bidirectional-control-character",
		Summary: "detects Unicode bidirectional control characters in comments and rune literals",
		Documentation: "A bidirectional embedding, override, or isolate character reorders the text around it when an editor or a review tool displays it, so code can read differently from how it compiles. The Trojan Source attack (CVE-2021-42574) uses one in a comment to make an active check look commented out. bidichk and gosec G116 report the same characters. Controls inside string literals are left to invisible-character-literal, which reports every invisible format character there and offers an escape fix.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		RunOnGenerated: true,
		MinimumGoVersion: "1.25",
		Requirement: RequireSyntax,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategorySuspicious, CategorySafety},
		KnownLimitations: []string{
			"The rule reports U+202A to U+202E and U+2066 to U+2069, as bidichk does. The left-to-right, right-to-left, and Arabic letter marks U+200E, U+200F, and U+061C are not reported: they cannot override a strong letter's direction and appear in ordinary right-to-left text. gosec G116 also reports U+200E and U+200F.",
			"String literals are not reported, because invisible-character-literal in the style preset reports them; every built-in profile that enables suspicious also enables style. A configuration that selects suspicious without style does not see controls in string literals.",
			"Generated files are checked, as bidichk and gosec G116 check them, because a generator can copy a control character from its input and a generated-code marker anywhere in a file must not hide one.",
			"No fix is offered, because removing a character from a comment may break intended right-to-left text and a reviewer should see what the text was hiding.",
		},
		Examples: []Example{
			{
				Title: "Keep direction overrides out of comments",
				Incorrect: "/*<RLO> } <LRI>if isAdmin<PDI> <LRI> begin admins only */ // <RLO>, <LRI>, and <PDI> stand for U+202E, U+2066, and U+2069",
				Correct: "if isAdmin { // admins only",
			},
		},
	}
}

func (bidirectionalControlCharacterRule) RunSyntax(ctx *Context, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.File() == nil {
		return nil, fmt.Errorf("bidirectional-control-character requires a source file")
	}
	if _, ok := node.(*ast.File); !ok {
		return nil, fmt.Errorf("bidirectional-control-character requires a file")
	}
	if !containsBidirectionalControl(ctx.File().Bytes()) {
		return nil, nil
	}
	findings := make([]Finding, 0)
	for _, lexical := range ctx.File().Tokens() {
		place := "comment"
		switch lexical.Kind {
		case token.COMMENT:
		case token.CHAR:
			place = "rune literal"
		default:
			continue
		}
		for offset, character := range lexical.Raw {
			name, found := bidirectionalControlNames[character]
			if !found {
				continue
			}
			start := lexical.Range.Start + offset
			range_ := source.Range{Start: start, End: start + utf8.RuneLen(character)}
			findings = append(
				findings,
				Finding{
					MessageKey: "bidirectional-control-character",
					Message: fmt.Sprintf(
						"%s contains the bidirectional control character %U %s, which can make code display differently from how it compiles",
						place,
						character,
						name,
					),
					Range: range_,
					Help: "remove the character; in a rune literal, write it as an escape sequence such as '\\u202e'",
				},
			)
		}
	}
	return findings, nil
}

// containsBidirectionalControl reports whether content holds a control, so a
// file without one never copies its token ledger. Every control encodes as
// E2 80 AA-AE or E2 81 A6-A9.
func containsBidirectionalControl(content []byte) bool {
	for {
		index := bytes.IndexByte(content, 0xe2)
		if index < 0 || index + 2 >= len(content) {
			return false
		}
		second, third := content[index + 1], content[index + 2]
		if second == 0x80 && third >= 0xaa && third <= 0xae ||
			second == 0x81 && third >= 0xa6 && third <= 0xa9 {
			return true
		}
		content = content[index + 1:]
	}
}
