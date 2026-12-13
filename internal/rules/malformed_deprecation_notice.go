package rules

import (
	"fmt"
	"go/ast"
	"strings"
)

const malformedDeprecationNoticeID = "malformed-deprecation-notice"

const deprecationNoticePrefix = "Deprecated: "

// misspelledDeprecationPrefixes are the misspellings of the notice prefix
// that gocritic's deprecatedComment check reports, compared without regard
// to case.
var misspelledDeprecationPrefixes = []string{
	"Dprecated: ",
	"Derecated: ",
	"Depecated: ",
	"Depekated: ",
	"Deprcated: ",
	"Depreated: ",
	"Deprected: ",
	"Deprecaed: ",
	"Deprecatd: ",
	"Deprecate: ",
	"Derpecate: ",
	"Derpecated: ",
	"Depreacted: ",
}

// deprecationProsePrefixes are the line openings that gocritic's
// deprecatedComment check reports as a deprecation in prose, compared
// without regard to case.
var deprecationProsePrefixes = []string{
	"this type is deprecated",
	"this function is deprecated",
	"[[deprecated]]",
	"note: deprecated",
	"deprecated in",
	"deprecated. use",
	"deprecated! use",
	"deprecated use",
}

const (
	malformedPrefixMessage = `deprecation notice starts with %q instead of "Deprecated: ", so pkgsite, gopls and Staticcheck do not recognize it`
	deprecationProseMessage = `this line describes a deprecation in a form that pkgsite, gopls and Staticcheck do not recognize`
	deprecationParagraphMessage = `"Deprecated: " does not start a paragraph, so pkgsite, gopls and Staticcheck do not recognize the notice`
	tabbedDeprecationMessage = `deprecation notice separates %q from its text with a tab, but pkgsite, gopls and Staticcheck need a space after "Deprecated:" to recognize the notice`
)

type malformedDeprecationNoticeRule struct{}

// NewMalformedDeprecationNoticeRule constructs the rule for deprecation
// notices that Go tooling does not recognize.
func NewMalformedDeprecationNoticeRule() Rule {
	return malformedDeprecationNoticeRule{}
}

func (malformedDeprecationNoticeRule) Metadata() Metadata {
	return Metadata{
		ID: malformedDeprecationNoticeID,
		Summary: "detects deprecation notices that Go tooling does not recognize",
		Documentation: "Go recognizes a deprecation only in a doc comment paragraph that begins with Deprecated: and a space. pkgsite then marks the identifier deprecated, and Staticcheck SA1019 and gopls warn at every use. A notice spelled deprecated: or DEPRECATED:, written Deprecated, with a comma, separated from its text by a tab, misspelled as Depreacted:, placed inside another paragraph, or written as prose such as This function is deprecated or Deprecated! Use X tells a reader but no tool, so callers are never warned. The rule reports the first such line of a doc comment, as gocritic's deprecatedComment check does.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireSyntax,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategorySuspicious, CategoryMaintainability},
		KnownLimitations: []string{
			"Only doc comments of the package clause, package-level declarations, type and value specifications, and struct fields and interface methods are inspected; local declarations inside function bodies are not.",
			"A line is checked only at its start, including a wrapped line of a sentence, for Deprecated: followed by a tab in any case, and for gocritic's prefixes: a case or comma variant of Deprecated:, one of its thirteen misspellings, such as Depreacted: or Deprcated:, and the prose openings this type is deprecated, this function is deprecated, [[deprecated]], note: deprecated, deprecated in, and deprecated use with an optional period or exclamation mark. Prose elsewhere in a line is not reported, and neither is Deprecated: followed by a space and then a tab, which tools recognize.",
			"Unlike gocritic, lines in code blocks and the wrapped lines of a recognized notice are skipped, a dropped directive line neither starts nor ends a paragraph, so a notice right after a blank line and a directive still starts one, block comments and the doc comments of the package clause and of struct fields outside type declarations are checked, import specifications are not, and the comma variant is matched in any case where it starts a paragraph.",
			"A marker followed only by a tab, with no text, is not reported here: an exactly-cased Deprecated: is left to empty-deprecation-notice, and a lower-case deprecated: followed only by a tab is reported by neither rule.",
			"No fix is offered because the notice's wording is a maintainer decision.",
		},
		Examples: []Example{
			{
				Title: "Start the notice with Deprecated:",
				Incorrect: "// Open opens path.\n//\n// deprecated: use OpenFile.\nfunc Open(path string) (*File, error)",
				Correct: "// Open opens path.\n//\n// Deprecated: Use OpenFile.\nfunc Open(path string) (*File, error)",
			},
		},
	}
}

func (malformedDeprecationNoticeRule) RunSyntax(ctx *Context, node ast.Node) ([]Finding, error) {
	file, ok := node.(*ast.File)
	if !ok || ctx == nil || ctx.File() == nil {
		return nil, fmt.Errorf(
			"%s requires a file and source context",
			malformedDeprecationNoticeID,
		)
	}
	findings := make([]Finding, 0)
	var walkErr error
	ast.Inspect(
		file,
		func(current ast.Node) bool {
			if walkErr != nil {
				return false
			}
			switch current.(type) {
			case *ast.BlockStmt, *ast.FuncLit:
				return false
			}
			group := documentationGroup(current)
			if group == nil {
				return true
			}
			line, text, message, found := malformedDeprecation(group)
			if !found {
				return true
			}
			range_, err := commentLineTextRange(
				ctx,
				line,
				text,
				malformedDeprecationNoticeID,
			)
			if err != nil {
				walkErr = err
				return false
			}
			findings = append(
				findings,
				Finding{
					MessageKey: malformedDeprecationNoticeID,
					Message: message,
					Range: range_,
					Help: `start a paragraph with "Deprecated: " followed by the replacement or the reason`,
				},
			)
			return true
		},
	)
	if walkErr != nil {
		return nil, walkErr
	}
	return findings, nil
}

// malformedDeprecation returns the first line of a doc comment, outside
// code blocks, that opens like a malformed deprecation notice, with the
// text to report and its message, checking each line as gocritic does.
func malformedDeprecation(group *ast.CommentGroup) (deprecationLine, string, string, bool) {
	previous := ""
	inNotice := false
	for _, line := range docCommentLines(group) {
		text := line.text
		switch {
		case strings.TrimSpace(text) == "":
			inNotice = false
		case previous == "" && strings.HasPrefix(text, deprecationNoticePrefix):
			// A recognized notice: its wrapped lines are its text.
			inNotice = true
		}
		if inNotice || strings.HasPrefix(text, " ") || strings.HasPrefix(text, "\t") {
			// A recognized notice's paragraph or a code block line.
			previous = strings.TrimSpace(text)
			continue
		}
		if prefix, message, found := malformedDeprecationLine(text, previous); found {
			return line, prefix, message, true
		}
		previous = strings.TrimSpace(text)
	}
	return deprecationLine{}, "", "", false
}

// malformedDeprecationLine returns the opening of a line that is a
// malformed deprecation notice and its message. previous is the line
// before it, empty when it starts a paragraph.
func malformedDeprecationLine(text, previous string) (string, string, bool) {
	text = strings.TrimRight(text, " \t")
	if len(text) < len(deprecationNoticePrefix) {
		return "", "", false
	}
	opening := text[:len(deprecationNoticePrefix)]
	// doc.Text keeps a tab after the colon, and tools match the paragraph
	// against "Deprecated: " exactly, so a tab separator hides the notice.
	if marker := strings.TrimSuffix(deprecationNoticePrefix, " ");
		strings.EqualFold(opening, marker + "\t") {
		if previous != "" {
			// Inside a paragraph the separator is not the first problem.
			return opening[:len(marker)], deprecationParagraphMessage, true
		}
		return opening, fmt.Sprintf(tabbedDeprecationMessage, opening), true
	}
	// gocritic matches the comma exactly; any case is also matched where
	// the line starts a paragraph, so "deprecated, use X" is reported but
	// a sentence wrapped onto a line that begins "deprecated, " is not.
	comma := opening == "Deprecated, " ||
		previous == "" && strings.EqualFold(opening, "Deprecated, ")
	if opening != deprecationNoticePrefix &&
		strings.EqualFold(opening, deprecationNoticePrefix) ||
		comma {
		return opening, fmt.Sprintf(malformedPrefixMessage, opening), true
	}
	for _, prose := range deprecationProsePrefixes {
		if len(text) >= len(prose) && strings.EqualFold(text[:len(prose)], prose) {
			return text[:len(prose)], deprecationProseMessage, true
		}
	}
	for _, misspelled := range misspelledDeprecationPrefixes {
		if len(text) >= len(misspelled) &&
			strings.EqualFold(text[:len(misspelled)], misspelled) {
			return text[:len(
				misspelled,
			)], fmt.Sprintf(malformedPrefixMessage, text[:len(misspelled)]), true
		}
	}
	if opening == deprecationNoticePrefix && previous != "" {
		return "Deprecated:", deprecationParagraphMessage, true
	}
	return "", "", false
}
