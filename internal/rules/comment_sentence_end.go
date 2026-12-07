package rules

import (
	"fmt"
	"go/ast"
	"regexp"
	"strings"
	"unicode"

	"github.com/faustbrian/glippy/internal/source"
)

const (
	commentSentenceEndID = "comment-sentence-end"
	addPeriodFix = "add-period"
)

var (
	// sentenceEndings are godot's valid ends of a last sentence, including
	// one closed by a parenthesis and the full-width forms.
	sentenceEndings = []string{".", "?", "!", ".)", "?)", "!)", "。", "？", "！", "。）", "？）", "！）"}
	// commentTag matches tags such as nolint: or +k8s: at a line's start.
	commentTag = regexp.MustCompile(`^\+?[a-z0-9-]+:`)
	// commentHashtag matches hashtags such as #nosec at a line's start.
	commentHashtag = regexp.MustCompile(`^#[a-z]+($|\s)`)
	// commentEndURL matches a URL that ends a line.
	commentEndURL = regexp.MustCompile(`[a-z]+://[^\s]+$`)
)

type commentSentenceEndRule struct{}

// NewCommentSentenceEndRule constructs the rule for top-level declaration
// comments whose last sentence does not end with a period.
func NewCommentSentenceEndRule() Rule {
	return commentSentenceEndRule{}
}

func (commentSentenceEndRule) Metadata() Metadata {
	return Metadata{
		ID: commentSentenceEndID,
		Summary: "detects declaration comments whose last sentence does not end with a period",
		Documentation: "Go's code review comments ask for doc comments that are full sentences ending in a period, and go doc renders them as prose. The rule reports the doc comment of a top-level declaration, and a comment at the top level of a parenthesized const, var, type or import block, whose last line of text does not end with ., ?, !, one of those followed by ), or their full-width forms. It follows godot v1.5.6 with its default declarations scope and its period check: a comment without letters is skipped, and a last line that is indented, as code examples are, ends with a URL, or starts with a tag such as nolint: or go:generate, a hashtag such as #nosec, //export or +build counts as a valid end. cgo preambles, including the doc of import \"C\" in any comment style, and Output: blocks of examples are skipped, and a go/ast directive such as //line or //extern as the last line counts as a valid end.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetPedantic},
		MinimumGoVersion: "1.25",
		Requirement: RequireSyntax,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryStyle},
		Fixes: []FixMetadata{
			{
				Name: addPeriodFix,
				Description: "append a period to the last line of text",
				Safety: FixSafe,
			},
		},
		KnownLimitations: []string{
			"Only top-level declaration comments and comments that start in the second column of a top-level parenthesized block are checked, as in godot's default scope; comments inside functions, struct fields and inline comments are not.",
			"A sentence that ends with a closing quotation mark, such as \"done.\", is reported, as in godot.",
			"godot's optional capital-letter check and its exclude patterns are not ported.",
		},
		Examples: []Example{
			{
				Title: "End the doc comment with a period",
				Incorrect: "// Sum adds two integers\nfunc Sum(a, b int) int",
				Correct: "// Sum adds two integers.\nfunc Sum(a, b int) int",
			},
		},
	}
}

// commentLine is one line of a comment's text with the source offset where
// the text starts.
type commentLine struct {
	text string
	start int
	special bool
}

func (commentSentenceEndRule) RunSyntax(ctx *Context, node ast.Node) ([]Finding, error) {
	file, ok := node.(*ast.File)
	if !ok || ctx == nil || ctx.File() == nil {
		return nil, fmt.Errorf(
			"%s requires a file and source context",
			commentSentenceEndID,
		)
	}
	var groups []*ast.CommentGroup
	for _, declaration := range file.Decls {
		switch declaration := declaration.(type) {
		case *ast.FuncDecl:
			groups = append(groups, declaration.Doc)
		case *ast.GenDecl:
			groups = append(groups, declaration.Doc)
			if declaration.Lparen.IsValid() {
				blockGroups, err := blockComments(ctx, file, declaration)
				if err != nil {
					return nil, err
				}
				groups = append(groups, blockGroups...)
			}
		}
	}
	findings := make([]Finding, 0)
	skipped := textBearingCommentGroups(file)
	physical := make(map[int]source.Comment)
	for _, comment := range ctx.File().Comments() {
		physical[comment.Range.Start] = comment
	}
	for _, group := range groups {
		if group == nil || skipped[group] {
			continue
		}
		finding, found, err := commentSentenceEndFinding(ctx, group, physical)
		if err != nil {
			return nil, err
		}
		if found {
			findings = append(findings, finding)
		}
	}
	return findings, nil
}

// blockComments returns the comment groups that start in the second column
// inside a parenthesized declaration block.
func blockComments(
	ctx *Context,
	file *ast.File,
	declaration *ast.GenDecl,
) ([]*ast.CommentGroup, error) {
	var groups []*ast.CommentGroup
	text := ctx.File().Bytes()
	for _, group := range file.Comments {
		if group.Pos() < declaration.Lparen || group.Pos() > declaration.Rparen {
			continue
		}
		range_, err := ctx.PositionRange(group.Pos(), group.Pos())
		if err != nil {
			return nil, err
		}
		lineStart := strings.LastIndexByte(string(text[:range_.Start]), '\n') + 1
		if range_.Start - lineStart == 1 {
			groups = append(groups, group)
		}
	}
	return groups, nil
}

func commentSentenceEndFinding(
	ctx *Context,
	group *ast.CommentGroup,
	physical map[int]source.Comment,
) (Finding, bool, error) {
	first := group.List[0].Text
	if (strings.HasPrefix(first, "/*") &&
		(strings.Contains(first, "#include") || strings.Contains(first, "#define"))) ||
		strings.HasPrefix(first, "// Output:") ||
		strings.HasPrefix(first, "// Unordered output:") {
		return Finding{}, false, nil
	}
	var lines []commentLine
	for _, comment := range group.List {
		start, err := ctx.PositionRange(comment.Pos(), comment.Pos())
		if err != nil {
			return Finding{}, false, err
		}
		// go/scanner drops carriage returns from Comment.Text, so offsets
		// come from the source bytes of the comment.
		raw, found := physical[start.Start]
		if !found {
			return Finding{}, false, fmt.Errorf(
				"%s found no source comment at offset %d",
				commentSentenceEndID,
				start.Start,
			)
		}
		lines = append(lines, splitCommentLines(raw.Raw, raw.Range.Start)...)
	}
	hasLetters := false
	for _, line := range lines {
		hasLetters = hasLetters ||
			(!line.special && strings.IndexFunc(line.text, unicode.IsLetter) >= 0)
	}
	if !hasLetters {
		return Finding{}, false, nil
	}
	// A line with letters exists, so the search stops at one at the latest.
	last := len(lines) - 1
	for !lines[last].special && strings.TrimRightFunc(lines[last].text, unicode.IsSpace) == "" {
		last--
	}
	line := lines[last]
	trimmed := strings.TrimRightFunc(line.text, unicode.IsSpace)
	if line.special {
		return Finding{}, false, nil
	}
	for _, ending := range sentenceEndings {
		if strings.HasSuffix(trimmed, ending) {
			return Finding{}, false, nil
		}
	}
	content := strings.TrimLeftFunc(trimmed, unicode.IsSpace)
	start := line.start + len(trimmed) - len(content)
	end := line.start + len(trimmed)
	return Finding{
		MessageKey: commentSentenceEndID,
		Message: "comment should end in a period",
		Range: source.Range{Start: start, End: end},
		Help: "end the last sentence with a period",
		Fixes: []Fix{
			{
				Name: addPeriodFix,
				Safety: FixSafe,
				Edits: []Edit{
					{Range: source.Range{Start: end, End: end}, NewText: "."},
				},
			},
		},
	}, true, nil
}

// splitCommentLines splits one comment into its lines of text, without the
// comment markers, and marks the lines godot treats as special.
func splitCommentLines(text string, offset int) []commentLine {
	block := strings.HasPrefix(text, "/*")
	body := text
	bodyOffset := offset
	if block {
		body = strings.TrimSuffix(strings.TrimPrefix(text, "/*"), "*/")
		bodyOffset += len("/*")
	}
	var lines []commentLine
	for _, raw := range strings.Split(body, "\n") {
		line := commentLine{text: raw, start: bodyOffset}
		bodyOffset += len(raw) + 1
		if isGoDirective(raw) || specialCommentText(raw) {
			line.special = true
		}
		if !block {
			line.text = strings.TrimPrefix(raw, "//")
			line.start += len("//")
		}
		lines = append(lines, line)
	}
	return lines
}

// specialCommentText reports whether a comment line is indented, as code is,
// or is a tag, a hashtag, a build constraint or ends with a URL, all of which
// need no period.
func specialCommentText(line string) bool {
	line = strings.TrimPrefix(strings.TrimPrefix(line, "//"), "/*")
	if strings.HasPrefix(line, "  ") ||
		strings.HasPrefix(line, " \t") ||
		strings.HasPrefix(line, "\t") {
		return true
	}
	line = strings.TrimSpace(line)
	return commentTag.MatchString(line) ||
		commentHashtag.MatchString(line) ||
		commentEndURL.MatchString(line) ||
		strings.HasPrefix(line, "+build")
}
