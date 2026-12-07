package rules

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/token"
	"sort"

	"github.com/faustbrian/glippy/internal/source"
)

const (
	blockPaddingID = "block-padding"
	removeBlankLinesFix = "remove-blank-lines"
)

type blockPaddingRule struct{}

// NewBlockPaddingRule constructs the rule for blocks that start or end with
// a blank line.
func NewBlockPaddingRule() Rule {
	return blockPaddingRule{}
}

func (blockPaddingRule) Metadata() Metadata {
	return Metadata{
		ID: blockPaddingID,
		Summary: "detects blocks that start or end with a blank line",
		Documentation: "A blank line right after a block's opening brace or right before its closing brace separates nothing, so it only spreads the code out. glippy fmt removes these lines; the rule reports them in code formatted with gofmt, which keeps them. Like every Glippy fix, its fix is formatted with glippy fmt, so a gofmt codebase applies the change by hand or reviews the formatted diff. It reports a block, including a function body and the body of a switch or select, whose first statement or comment starts more than one line below the opening brace, or whose last statement or comment ends more than one line above the closing brace. A comment on the opening brace's line moves the start to the comment's end, a comment that starts on that line and continues below counts as the first content, and a comment that starts on the closing brace's line is not content, while one that only ends there is. It follows whitespace v0.2.0 with its multi-if and multi-func options off.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireSyntax,
		NodeInterests: []NodeKind{NodeBlockStmt},
		Categories: []Category{CategoryStyle},
		Fixes: []FixMetadata{
			{
				Name: removeBlankLinesFix,
				Description: "delete the blank lines",
				Safety: FixSafe,
			},
		},
		KnownLimitations: []string{
			"Blank lines at the start or end of a case or select clause, a struct or interface type, or a composite literal are not reported, as in whitespace; glippy fmt removes some of them.",
			"An empty block is not reported, whatever its blank lines.",
			"whitespace checks only blocks inside function declarations; the rule also checks function literals at package level.",
		},
		Examples: []Example{
			{
				Title: "Start the body right after the brace",
				Incorrect: "func run() {\n\n\tstart()\n}",
				Correct: "func run() {\n\tstart()\n}",
			},
		},
	}
}

func (blockPaddingRule) RunSyntax(ctx *Context, node ast.Node) ([]Finding, error) {
	block, ok := node.(*ast.BlockStmt)
	if !ok || ctx == nil || ctx.File() == nil {
		return nil, fmt.Errorf("%s requires a block and source context", blockPaddingID)
	}
	if len(block.List) == 0 {
		return nil, nil
	}
	text := ctx.File().Bytes()
	offset := func(position token.Pos) (int, error) {
		range_, err := ctx.PositionRange(position, position)
		return range_.Start, err
	}
	opening, err := offset(block.Lbrace + 1)
	if err != nil {
		return nil, err
	}
	closing, err := offset(block.Rbrace)
	if err != nil {
		return nil, err
	}
	first, err := offset(block.List[0].Pos())
	if err != nil {
		return nil, err
	}
	last, err := offset(block.List[len(block.List) - 1].End())
	if err != nil {
		return nil, err
	}
	comments := ctx.File().Comments()
	// Comments are in source order, so only those from the opening on matter.
	from := sort.Search(
		len(comments),
		func(index int) bool {
			return comments[index].Range.Start >= opening
		},
	)
	for _, comment := range comments[from:] {
		if comment.Range.Start >= closing {
			break
		}
		switch {
		case sameLine(text, comment.Range.Start, opening) &&
			!sameLine(text, comment.Range.End, opening):
			first = min(first, comment.Range.Start)
		case sameLine(text, comment.Range.Start, opening):
			opening = comment.Range.End
		case sameLine(text, comment.Range.Start, closing):
		default:
			first = min(first, comment.Range.Start)
			last = max(last, comment.Range.End)
		}
	}
	var findings []Finding
	if start, end := lineAfter(text, opening), lineStart(text, first); end > start {
		findings = append(findings, blockPaddingFinding("leading", start, end))
	}
	if start, end := lineAfter(text, last), lineStart(text, closing); end > start {
		findings = append(findings, blockPaddingFinding("trailing", start, end))
	}
	return findings, nil
}

func blockPaddingFinding(where string, start, end int) Finding {
	range_ := source.Range{Start: start, End: end}
	return Finding{
		MessageKey: blockPaddingID,
		Message: "block has an unnecessary " + where + " blank line",
		Range: range_,
		Help: "remove the blank line",
		Fixes: []Fix{
			{
				Name: removeBlankLinesFix,
				Safety: FixSafe,
				Edits: []Edit{{Range: range_, NewText: ""}},
			},
		},
	}
}

// lineStart returns the offset where the line holding offset starts.
func lineStart(text []byte, offset int) int {
	return bytes.LastIndexByte(text[:offset], '\n') + 1
}

// lineAfter returns the offset where the line after the one holding offset
// starts.
func lineAfter(text []byte, offset int) int {
	return offset + bytes.IndexByte(text[offset:], '\n') + 1
}

// sameLine reports whether two offsets are on the same line.
func sameLine(text []byte, left, right int) bool {
	low, high := min(left, right), max(left, right)
	return bytes.IndexByte(text[low:high], '\n') < 0
}
