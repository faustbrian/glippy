package rules

import (
	"fmt"
	"go/ast"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/faustbrian/glippy/internal/source"
)

const (
	commentMissingSpaceID = "comment-missing-space"
	commentMissingSpaceFix = "insert-comment-space"
)

// commentKeyValue matches directive-like comments such as //go:noinline or
// //nolint:errcheck, which take no space after the slashes.
var commentKeyValue = regexp.MustCompile(`^//[\w-]+:.*$`)

// commentPrefixExemptions are comment prefixes, compared without regard to
// case, that tools read and that take no space after the slashes.
var commentPrefixExemptions = []string{
	"//go:generate ",
	"//line /",
	"//nolint ",
	"//noinspection ",
	"//region",
	"//endregion",
	"//<editor-fold",
	"//</editor-fold>",
	"//export ",
	"///",
	"//+",
	"//#",
	"//-",
	"//!",
}

type commentMissingSpaceRule struct{}

// NewCommentMissingSpaceRule constructs the rule for line comments whose
// text starts right after the slashes.
func NewCommentMissingSpaceRule() Rule {
	return commentMissingSpaceRule{}
}

func (commentMissingSpaceRule) Metadata() Metadata {
	return Metadata{
		ID: commentMissingSpaceID,
		Summary: "detects line comments without a space after //",
		Documentation: "Go comments are written with a space between // and the text, as in // Reset clears the buffer. A comment that starts right after the slashes, such as //this is a comment, reads like a directive, because the toolchain and other tools reserve the //word: form, and godoc renders it unlike the comments around it. The rule reports the first such comment in each comment group and offers a fix that inserts the space in every such comment of the group. Directives are left alone: every comment Glippy classifies as a directive, such as //go:, //line, //nolint and build constraints, plus //export, //extern, //sys and //sysnb, any //word: form, region markers, divider lines of /, +, #, - or !, and block comments. This is gocritic's commentFormatting.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireSyntax,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryStyle},
		Fixes: []FixMetadata{
			{
				Name: commentMissingSpaceFix,
				Description: "insert a space after // in each such comment of the group",
				Safety: FixSafe,
			},
		},
		KnownLimitations: []string{
			"As in gocritic, a group is reported once, at its first comment without a space, and a group that starts with a block comment is skipped.",
			"Any comment of the form //word: text is treated as a directive and left alone, so prose such as //note: check this is not reported.",
			"The fix covers every comment of the group that lacks the space; gocritic's fix covers only the reported comment.",
		},
		Examples: []Example{
			{
				Title: "Put a space after the slashes",
				Incorrect: "//Reset clears the buffer.\nfunc (b *Buffer) Reset()",
				Correct: "// Reset clears the buffer.\nfunc (b *Buffer) Reset()",
			},
		},
	}
}

func (commentMissingSpaceRule) RunSyntax(ctx *Context, node ast.Node) ([]Finding, error) {
	file, ok := node.(*ast.File)
	if !ok || ctx == nil || ctx.File() == nil {
		return nil, fmt.Errorf(
			"%s requires a file and source context",
			commentMissingSpaceID,
		)
	}
	// Comments that the source classifier treats as directives, such as
	// //line, //nolint and //go: forms, keep their exact text.
	directives := make(map[int]bool)
	for _, directive := range ctx.File().Directives() {
		directives[directive.Range.Start] = true
	}
	findings := make([]Finding, 0)
	for _, group := range file.Comments {
		if strings.HasPrefix(group.List[0].Text, "/*") {
			continue
		}
		groupRange, err := ctx.PositionRange(group.List[0].Pos(), group.List[0].End())
		if err != nil {
			return nil, err
		}
		// Offsets within one file are linear in token positions.
		offset := func(comment *ast.Comment) int {
			return groupRange.Start + int(comment.Pos() - group.List[0].Pos())
		}
		offending := make([]*ast.Comment, 0)
		for _, comment := range group.List {
			if commentNeedsSpace(comment.Text) && !directives[offset(comment)] {
				offending = append(offending, comment)
			}
		}
		if len(offending) == 0 {
			continue
		}
		start := offset(offending[0])
		range_ := source.Range{
			Start: start,
			End: lineCommentOffset(
				ctx.File().Bytes(),
				start,
				len(offending[0].Text),
				false,
			),
		}
		edits := make([]Edit, 0, len(offending))
		for _, comment := range offending {
			insertion := offset(comment) + len("//")
			edits = append(
				edits,
				Edit{
					Range: source.Range{Start: insertion, End: insertion},
					NewText: " ",
				},
			)
		}
		findings = append(
			findings,
			Finding{
				MessageKey: commentMissingSpaceID,
				Message: "put a space between // and the comment text",
				Range: range_,
				Help: "write // followed by a space",
				Fixes: []Fix{
					{
						Name: commentMissingSpaceFix,
						Safety: FixSafe,
						Edits: edits,
					},
				},
			},
		)
	}
	return findings, nil
}

// commentNeedsSpace reports whether a // comment starts its text right
// after the slashes and is not one of the exempt directive forms.
func commentNeedsSpace(text string) bool {
	if !strings.HasPrefix(text, "//") || len(text) <= len("// ") {
		return false
	}
	for _, prefix := range commentPrefixExemptions {
		if len(text) >= len(prefix) && strings.EqualFold(text[:len(prefix)], prefix) {
			return false
		}
	}
	if strings.EqualFold(text, "//nolint") || commentKeyValue.MatchString(text) {
		return false
	}
	for _, word := range []string{"//extern", "//sys", "//sysnb"} {
		if text == word ||
			strings.HasPrefix(text, word + " ") ||
			strings.HasPrefix(text, word + "\t") {
			return false
		}
	}
	first, _ := utf8.DecodeRuneInString(text[len("//"):])
	return !unicode.IsSpace(first)
}
