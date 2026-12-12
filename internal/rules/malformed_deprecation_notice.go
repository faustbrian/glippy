package rules

import (
	"fmt"
	"go/ast"
	"regexp"
	"strings"
)

const malformedDeprecationNoticeID = "malformed-deprecation-notice"

const deprecationNoticePrefix = "Deprecated: "

// misspelledDeprecationPrefixes are the misspellings of the notice prefix
// that gocritic's deprecatedComment check reports, each missing or swapping
// one letter.
var misspelledDeprecationPrefixes = []string{
	"Dprecated: ",
	"Derecated: ",
	"Depecated: ",
	"Deprcated: ",
	"Depreated: ",
	"Deprecaed: ",
	"Deprecatd: ",
	"Deprecate: ",
	"Derpecate: ",
	"Derpecated: ",
	"Depreacted: ",
}

// deprecationProse matches the prose forms of a deprecation that gocritic's
// deprecatedComment check reports.
var deprecationProse = []*regexp.Regexp{
	regexp.MustCompile(`(?i)this (?:function|type) is deprecated`),
	regexp.MustCompile(`(?i)deprecated[.!]? use \S* instead`),
	regexp.MustCompile(`(?i)\[\[deprecated\]\].*`),
	regexp.MustCompile(`(?i)note: deprecated\b.*`),
}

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
		Documentation: "Go recognizes a deprecation only in a doc comment paragraph that begins with Deprecated: and a space. pkgsite then marks the identifier deprecated, and Staticcheck SA1019 and gopls warn at every use. A notice spelled deprecated:, DEPRECATED:, Deprecated. or Deprecated, or misspelled as Depreacted:, and prose such as This function is deprecated or deprecated, use X instead, tell a reader but no tool, so callers are never warned. The rule reports, in a doc comment with no Deprecated: paragraph, a line that begins with such a prefix or contains such prose, as gocritic's deprecatedComment check does.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireSyntax,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategorySuspicious, CategoryMaintainability},
		KnownLimitations: []string{
			"Only doc comments of the package clause, package-level declarations, type and value specifications, and struct fields and interface methods are inspected; local declarations inside function bodies are not.",
			"A doc comment that already has a Deprecated: paragraph is not checked further, and lines in code blocks are skipped.",
			"Only the misspellings and prose forms gocritic lists are recognized; a correctly spelled Deprecated: that does not start a paragraph, or that lacks the space after the colon, is not reported.",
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

// malformedDeprecation returns the first line of a doc comment without a
// Deprecated: paragraph that begins with a malformed notice prefix or holds
// deprecation prose, with the text to report and its message.
func malformedDeprecation(group *ast.CommentGroup) (deprecationLine, string, string, bool) {
	lines := docCommentLines(group)
	texts := make([]string, len(lines))
	for index, line := range lines {
		texts[index] = line.text
		if strings.HasPrefix(line.comment.Text, "//") {
			// go/doc drops one space after the slashes.
			texts[index] = strings.TrimPrefix(line.text, " ")
		}
		if startsCommentParagraph(lines, index) &&
			strings.HasPrefix(texts[index], deprecationNoticePrefix) {
			return deprecationLine{}, "", "", false
		}
	}
	for index, line := range lines {
		text := texts[index]
		if strings.HasPrefix(text, " ") || strings.HasPrefix(text, "\t") {
			// A code block line.
			continue
		}
		if prefix, found := malformedDeprecationPrefix(text); found {
			return line, prefix, fmt.Sprintf(
				`deprecation notice starts with %q instead of %q, so pkgsite, gopls and Staticcheck do not recognize it`,
				prefix,
				deprecationNoticePrefix,
			), true
		}
		for _, pattern := range deprecationProse {
			if prose := pattern.FindString(text); prose != "" {
				return line, prose, `comment says the identifier is deprecated without a "Deprecated: " paragraph, so pkgsite, gopls and Staticcheck do not recognize it`, true
			}
		}
	}
	return deprecationLine{}, "", "", false
}

// malformedDeprecationPrefix returns the prefix of a line that begins like a
// deprecation notice with the wrong case, punctuation or spelling.
func malformedDeprecationPrefix(text string) (string, bool) {
	if len(text) < len(deprecationNoticePrefix) {
		return "", false
	}
	prefix := text[:len(deprecationNoticePrefix)]
	switch upper := strings.ToUpper(prefix); {
	case prefix == deprecationNoticePrefix:
		return "", false
	case upper == "DEPRECATED: ", upper == "DEPRECATED. ", prefix == "Deprecated, ":
		return prefix, true
	}
	for _, misspelled := range misspelledDeprecationPrefixes {
		if strings.HasPrefix(text, misspelled) {
			return misspelled, true
		}
	}
	return "", false
}
