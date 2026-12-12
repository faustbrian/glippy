package rules

import (
	"bytes"
	"fmt"
	"go/ast"
	"strings"

	"github.com/faustbrian/glippy/internal/source"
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
		Summary: "detects deprecation notices with no text on the Deprecated: line",
		Documentation: "A doc comment paragraph that begins with Deprecated: is Go's deprecation notice. pkgsite shows its text to readers, and Staticcheck SA1019 and gopls report uses of the identifier with that text. A paragraph that holds only Deprecated: says nothing about what to use instead or why; Staticcheck and gopls do not recognize it as a notice at all, so callers are never warned, and pkgsite marks the identifier deprecated with no explanation. A notice whose text starts on the line after Deprecated: is reported too: Staticcheck and gopls look for a paragraph that starts with Deprecated: and a space, so they miss it.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetPedantic},
		MinimumGoVersion: "1.25",
		Requirement: RequireSyntax,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryStyle, CategoryMaintainability},
		KnownLimitations: []string{
			"Only doc comments of the package clause, package-level declarations, type and value specifications, and struct fields and interface methods are inspected; local declarations inside function bodies are not.",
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
			switch current.(type) {
			case *ast.BlockStmt, *ast.FuncLit:
				// Local declarations are not part of the package
				// documentation.
				return false
			}
			group := documentationGroup(current)
			if group == nil {
				return true
			}
			marker, nextLine, found := emptyDeprecationMarker(group)
			if !found {
				return true
			}
			range_, err := deprecationMarkerRange(ctx, marker)
			if err != nil {
				walkErr = err
				return false
			}
			finding := Finding{
				MessageKey: "empty-deprecation-notice",
				Message: "deprecation notice gives no replacement or reason",
				Range: range_,
				Help: "say what to use instead, or why the identifier should no longer be used, after Deprecated:",
			}
			if nextLine {
				finding = Finding{
					MessageKey: "deprecation-text-on-next-line",
					Message: "deprecation notice text starts on the next line, so Staticcheck and gopls do not recognize the notice",
					Range: range_,
					Help: "start the text on the same line, after Deprecated: and a space",
				}
			}
			findings = append(findings, finding)
			return true
		},
	)
	if walkErr != nil {
		return nil, walkErr
	}
	return findings, nil
}

// documentationGroup returns the doc comment owned by a package-level node
// that go doc renders, or nil when the node owns none.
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

// deprecationLine is one doc comment line with its position inside the
// comment that holds it.
type deprecationLine struct {
	text string
	comment *ast.Comment
	line int
}

// emptyDeprecationMarker returns the line holding a paragraph whose first
// line is exactly "Deprecated:", and whether the paragraph continues on the
// next line. Staticcheck and gopls recognize a notice only by a paragraph
// that starts with "Deprecated: " followed by text.
func emptyDeprecationMarker(group *ast.CommentGroup) (deprecationLine, bool, bool) {
	lines := docCommentLines(group)
	for index, current := range lines {
		if strings.TrimRight(current.text, " \t") != "Deprecated:" ||
			!startsCommentParagraph(lines, index) {
			continue
		}
		endsParagraph := index == len(lines) - 1 || blankCommentLine(lines[index + 1].text)
		return current, !endsParagraph, true
	}
	return deprecationLine{}, false, false
}

// docCommentLines returns the text lines of a doc comment following the
// go/doc/comment rules: directive lines are removed and the common
// indentation is stripped, so a line that is still indented belongs to a
// code block rather than a paragraph. One space after the slashes of a
// line comment is dropped first, as go/ast does.
func docCommentLines(group *ast.CommentGroup) []deprecationLine {
	var lines []deprecationLine
	for _, comment := range group.List {
		if text, found := strings.CutPrefix(comment.Text, "//"); found {
			if !goCommentDirective(text) {
				text = strings.TrimPrefix(text, " ")
				lines = append(lines, deprecationLine{text: text, comment: comment})
			}
			continue
		}
		text := strings.TrimSuffix(strings.TrimPrefix(comment.Text, "/*"), "*/")
		for index, current := range strings.Split(text, "\n") {
			lines = append(
				lines,
				deprecationLine{
					text: strings.TrimRight(current, "\r"),
					comment: comment,
					line: index,
				},
			)
		}
	}
	indent := commonIndentation(lines)
	for index := range lines {
		lines[index].text = strings.TrimPrefix(lines[index].text, indent)
	}
	return lines
}

// startsCommentParagraph reports whether the line at index begins a
// paragraph: it is the first line or follows a blank one.
func startsCommentParagraph(lines []deprecationLine, index int) bool {
	return index == 0 || blankCommentLine(lines[index - 1].text)
}

// commonIndentation returns the longest run of leading spaces and tabs shared
// by every non-blank line.
func commonIndentation(lines []deprecationLine) string {
	indent := ""
	first := true
	for _, current := range lines {
		if blankCommentLine(current.text) {
			continue
		}
		leading := current.text[:len(current.text) -
			len(strings.TrimLeft(current.text, " \t"))]
		if first {
			indent = leading
			first = false
			continue
		}
		for !strings.HasPrefix(leading, indent) {
			indent = indent[:len(indent) - 1]
		}
	}
	return indent
}

func blankCommentLine(text string) bool {
	return strings.TrimSpace(text) == ""
}

// goCommentDirective reports whether the text after // is a directive by the
// go/ast rule: line, extern, or export followed by a space, or a lowercase
// name and colon followed by a lowercase letter or digit, such as
// go:generate.
func goCommentDirective(text string) bool {
	for _, prefix := range []string{"line ", "extern ", "export "} {
		if strings.HasPrefix(text, prefix) {
			return true
		}
	}
	colon := strings.Index(text, ":")
	if colon <= 0 || colon + 1 >= len(text) {
		return false
	}
	for index := 0; index <= colon + 1; index++ {
		if index == colon {
			continue
		}
		character := text[index]
		if !('a' <= character && character <= 'z' || '0' <= character && character <= '9') {
			return false
		}
	}
	return true
}

// deprecationMarkerRange returns the physical range of the "Deprecated:"
// text.
func deprecationMarkerRange(ctx *Context, marker deprecationLine) (source.Range, error) {
	return commentLineTextRange(ctx, marker, "Deprecated:", "empty-deprecation-notice marker")
}

// commentLineTextRange returns the physical range of the first occurrence of
// text on a doc comment line. It is located in the physical source, because
// the scanner drops carriage returns from comment text, so the line is
// searched with its carriage returns skipped and the match mapped back.
// what names the text in errors.
func commentLineTextRange(
	ctx *Context,
	marker deprecationLine,
	text, what string,
) (source.Range, error) {
	rule, _, _ := strings.Cut(what, " ")
	start, found := ctx.File().PhysicalOffset(marker.comment.Slash)
	content := ctx.File().Bytes()
	if !found || start >= len(content) {
		return source.Range{}, fmt.Errorf("%s comment has an invalid source position", rule)
	}
	offset := start
	for line := 0; line < marker.line; line++ {
		next := bytes.IndexByte(content[offset:], '\n')
		if next < 0 {
			return source.Range{}, fmt.Errorf(
				"%s comment line is outside the source",
				rule,
			)
		}
		offset += next + 1
	}
	end := len(content)
	if next := bytes.IndexByte(content[offset:], '\n'); next >= 0 {
		end = offset + next
	}
	var stripped []byte
	var positions []int
	for index := offset; index < end; index++ {
		if content[index] != '\r' {
			stripped = append(stripped, content[index])
			positions = append(positions, index)
		}
	}
	column := bytes.Index(stripped, []byte(text))
	if column < 0 {
		if what == rule {
			what += " text"
		}
		return source.Range{}, fmt.Errorf("%s is missing from the source line", what)
	}
	return source.Range{
		Start: positions[column],
		End: positions[column + len(text) - 1] + 1,
	}, nil
}
