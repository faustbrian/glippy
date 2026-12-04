package rules

import (
	"fmt"
	"go/ast"
	"strings"
)

type emptyDeprecationNoticeRule struct{}

// NewEmptyDeprecationNoticeRule constructs the rule for doc comment
// deprecation paragraphs that give no replacement or reason.
func NewEmptyDeprecationNoticeRule() Rule {
	return emptyDeprecationNoticeRule{}
}

func (emptyDeprecationNoticeRule) Metadata() Metadata {
	return Metadata{
		ID: "empty-deprecation-notice",
		Summary: "detects deprecation paragraphs with no explanation",
		Documentation: "A doc comment paragraph that begins with Deprecated: marks the identifier as deprecated for go doc, gopls, and staticcheck, which show the rest of the paragraph to every caller. A paragraph that holds only Deprecated: tells callers to move away without saying what to use instead or why, so each caller has to rediscover the replacement.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetPedantic},
		MinimumGoVersion: "1.25",
		Requirement: RequireSyntax,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryStyle, CategoryMaintainability},
		KnownLimitations: []string{
			"Only doc comments of the package clause, declarations, type and value specifications, and struct fields and interface methods are inspected.",
			"A notice whose text starts on the line after Deprecated: is not reported, although deprecation tooling expects the text on the same line.",
			"No fix is offered because the replacement or reason is a maintainer decision.",
		},
		Examples: []Example{
			{
				Title: "Name the replacement",
				Incorrect: "// Open opens path.\n//\n// Deprecated:\nfunc Open(path string) (*File, error)",
				Correct: "// Open opens path.\n//\n// Deprecated: Use OpenFile, which reports permission errors.\nfunc Open(path string) (*File, error)",
			},
		},
	}
}

func (emptyDeprecationNoticeRule) RunSyntax(ctx *Context, node ast.Node) ([]Finding, error) {
	file, ok := node.(*ast.File)
	if !ok || ctx == nil || ctx.File() == nil {
		return nil, fmt.Errorf(
			"empty-deprecation-notice requires a file and source context",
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
			group := documentationGroup(current)
			if group == nil {
				return true
			}
			comment := emptyDeprecationComment(group)
			if comment == nil {
				return true
			}
			range_, err := ctx.Range(comment)
			if err != nil {
				walkErr = err
				return false
			}
			findings = append(
				findings,
				Finding{
					MessageKey: "empty-deprecation-notice",
					Message: "deprecation notice gives no replacement or reason",
					Range: range_,
					Help: "say what to use instead, or why the identifier should no longer be used, after Deprecated:",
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

// documentationGroup returns the doc comment owned by a node that go doc
// renders, or nil when the node owns none.
func documentationGroup(node ast.Node) *ast.CommentGroup {
	switch value := node.(type) {
	case *ast.File:
		return value.Doc
	case *ast.GenDecl:
		return value.Doc
	case *ast.FuncDecl:
		return value.Doc
	case *ast.TypeSpec:
		return value.Doc
	case *ast.ValueSpec:
		return value.Doc
	case *ast.Field:
		return value.Doc
	default:
		return nil
	}
}

// emptyDeprecationComment returns the comment holding a paragraph that is
// exactly "Deprecated:", or nil when the group has none.
func emptyDeprecationComment(group *ast.CommentGroup) *ast.Comment {
	type line struct {
		text string
		comment *ast.Comment
	}
	var lines []line
	for _, comment := range group.List {
		for _, text := range commentTextLines(comment.Text) {
			lines = append(lines, line{text: text, comment: comment})
		}
	}
	for index, current := range lines {
		if strings.TrimRight(current.text, " \t") != "Deprecated:" {
			continue
		}
		startsParagraph := index == 0 || strings.TrimSpace(lines[index - 1].text) == ""
		endsParagraph := index == len(lines) - 1 || paragraphBreak(lines[index + 1].text)
		if startsParagraph && endsParagraph {
			return current.comment
		}
	}
	return nil
}

// commentTextLines strips comment markers and returns the comment's lines.
// A line comment keeps any indentation after its first space, so an indented
// code block line never reads as a paragraph. Directive lines such as
// //go:generate are returned as the empty string because they end a doc
// comment paragraph.
func commentTextLines(raw string) []string {
	if text, found := strings.CutPrefix(raw, "//"); found {
		if commentDirective(text) {
			return []string{""}
		}
		return []string{strings.TrimPrefix(text, " ")}
	}
	text := strings.TrimSuffix(strings.TrimPrefix(raw, "/*"), "*/")
	lines := strings.Split(text, "\n")
	for index, current := range lines {
		lines[index] = strings.TrimPrefix(strings.TrimSpace(current), "*")
	}
	return lines
}

func paragraphBreak(text string) bool {
	return strings.TrimSpace(text) == ""
}

// commentDirective reports whether the text after // is a tool directive,
// such as go:generate or glippy:ignore, which has no space after the
// slashes.
func commentDirective(text string) bool {
	name, _, found := strings.Cut(text, ":")
	if !found || name == "" {
		return false
	}
	for _, character := range name {
		if !('a' <= character && character <= 'z' || '0' <= character && character <= '9') {
			return false
		}
	}
	return true
}
