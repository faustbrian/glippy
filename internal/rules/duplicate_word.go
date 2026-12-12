package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"regexp"
	"strings"
	"unicode"

	"github.com/faustbrian/glippy/internal/source"
)

const duplicateWordID = "duplicate-word"

var (
	// duplicateWordField matches a run of text between whitespace.
	duplicateWordField = regexp.MustCompile(`\S+`)
	// duplicateWordSecond matches a word that may end a sentence or a
	// clause; the word before it must equal its letters exactly.
	duplicateWordSecond = regexp.MustCompile(`^([A-Za-z]+)[.,;:!?)]*$`)
)

type duplicateWordRule struct{}

// NewDuplicateWordRule constructs the rule for words repeated next to each
// other in comments and string literals.
func NewDuplicateWordRule() Rule {
	return duplicateWordRule{}
}

func (duplicateWordRule) Metadata() Metadata {
	return Metadata{
		ID: duplicateWordID,
		Summary: "detects words repeated next to each other in comments and string literals",
		Documentation: "A word written twice in a row, such as \"the the\", is almost always a slip made while editing a sentence, and in a doc comment or a message it reaches every reader. The rule is adapted from golangci-lint's dupword. It reports a word of letters immediately repeated in a comment, across at most one line break, or on one line of a string literal, at the second occurrence; both words must stand alone between whitespace, the second optionally followed by punctuation, so code such as `findings=%d` or `read:user` does not pair. Like misspelled-word it skips example output, cgo preambles, directives, import paths, struct tags, URLs, file paths, code spans and doc links.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireSyntax,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryStyle},
		Fixes: []FixMetadata{
			{
				Name: "remove-duplicate-word",
				Description: "remove the repeated word in a comment",
				Safety: FixSafe,
			},
		},
		KnownLimitations: []string{
			"Words are compared exactly, case included, as dupword does, so \"The the\" is not reported.",
			"A word repeated on purpose, such as \"bye bye\", a grammatical double such as \"had had\" or \"that that\", or a repeated test value, is reported; suppress it with the reason.",
			"In a string literal only words on the same line pair, because a multi-line string is usually SQL, Lua or shell text where a keyword ends one line and starts the next. A comment repeat may span consecutive lines of a block comment or consecutive // lines of one comment group.",
			"Repeated words in a string literal get no fix, because the string may be data that other code matches.",
		},
		Examples: []Example{
			{
				Title: "Remove the repeated word",
				Incorrect: "// Load reads the the configuration.",
				Correct: "// Load reads the configuration.",
			},
		},
	}
}

func (duplicateWordRule) RunSyntax(ctx *Context, node ast.Node) ([]Finding, error) {
	file, ok := node.(*ast.File)
	if !ok || ctx == nil || ctx.File() == nil {
		return nil, fmt.Errorf("%s requires a file and source context", duplicateWordID)
	}
	findings := make([]Finding, 0)
	physical := make(map[int]source.Comment)
	for _, comment := range ctx.File().Comments() {
		physical[comment.Range.Start] = comment
	}
	skipped := textBearingCommentGroups(file)
	for _, group := range file.Comments {
		if skipped[group] {
			continue
		}
		// previous is the last line comment of the group, when the comment
		// before this one is a line comment.
		var previous *source.Comment
		for _, comment := range group.List {
			start, err := ctx.PositionRange(comment.Pos(), comment.Pos())
			if err != nil {
				return nil, err
			}
			raw, found := physical[start.Start]
			if !found {
				return nil, fmt.Errorf(
					"%s found no source comment at offset %d",
					duplicateWordID,
					start.Start,
				)
			}
			if isGoDirective(raw.Raw) {
				previous = nil
				continue
			}
			redacted := withoutDocReferences(withoutMisspellNonWords(raw.Raw))
			line := duplicateWords(raw.Raw, redacted, raw.Range.Start, true)
			if !strings.HasPrefix(raw.Raw, "//") {
				findings = append(findings, line...)
				previous = nil
				continue
			}
			if previous != nil {
				if finding, ok := duplicateWordAcrossLines(*previous, raw); ok {
					findings = append(findings, finding)
					// A pair on this line that starts with the reported word
					// overlaps it and is left for the next run.
					line = withoutPairStartingAt(line, finding.Range.End)
				}
			}
			findings = append(findings, line...)
			previous = &raw
		}
	}
	data := make(map[*ast.BasicLit]bool)
	for _, imported := range file.Imports {
		data[imported.Path] = true
	}
	var err error
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			if err != nil {
				return false
			}
			if field, ok := node.(*ast.Field); ok && field.Tag != nil {
				data[field.Tag] = true
			}
			literal, ok := node.(*ast.BasicLit)
			if !ok || literal.Kind != token.STRING || data[literal] {
				return true
			}
			var start source.Range
			start, err = ctx.PositionRange(literal.Pos(), literal.Pos())
			if err != nil {
				return false
			}
			tokenRange, found := ctx.File().TokenRangeAtOffset(start.Start)
			if !found {
				err = fmt.Errorf(
					"%s found no source token at offset %d",
					duplicateWordID,
					start.Start,
				)
				return false
			}
			text, _ := ctx.File().Slice(tokenRange)
			findings = append(
				findings,
				duplicateWords(
					text,
					withoutQuotes(withoutMisspellNonWords(text)),
					tokenRange.Start,
					false,
				)...,
			)
			return false
		},
	)
	if err != nil {
		return nil, err
	}
	return findings, nil
}

// duplicateWords reports each word of text immediately repeated, finding
// pairs of fields in redacted, the text with its non-words blanked out,
// which starts at offset in the source. Both fields must be plain words,
// the second optionally followed by punctuation, so code such as
// "findings=%d" or "read:user" never pairs. A comment allows one line
// break between the words and gets a fix that removes the repeat; a
// string literal, which is often SQL, Lua or shell text written over
// several lines, pairs words only on the same line.
func duplicateWords(text, redacted string, offset int, comment bool) []Finding {
	var findings []Finding
	fields := duplicateWordField.FindAllStringIndex(redacted, -1)
	for index := 1; index < len(fields); index++ {
		previous, current := fields[index - 1], fields[index]
		first := text[previous[0]:previous[1]]
		second := duplicateWordSecond.FindStringSubmatch(text[current[0]:current[1]])
		if second == nil ||
			second[1] != first ||
			!duplicateWordBounded(text, previous[0], current[1], comment) {
			continue
		}
		// Text blanked out between the words, such as a URL or an escape
		// sequence, keeps them apart.
		gap := text[previous[1]:current[0]]
		if strings.TrimSpace(gap) != "" {
			continue
		}
		breaks := strings.Count(gap, "\n")
		if breaks > 1 || (!comment && breaks > 0) {
			continue
		}
		end := current[0] + len(first)
		range_ := source.Range{Start: offset + current[0], End: offset + end}
		finding := Finding{
			MessageKey: duplicateWordID,
			Message: fmt.Sprintf("`%s` is repeated", first),
			Range: range_,
			Help: "remove one `" + first + "`",
		}
		if comment {
			finding.Fixes = []Fix{
				{
					Name: "remove-duplicate-word",
					Safety: FixSafe,
					Edits: []Edit{
						{
							Range: source.Range{
								Start: offset + previous[1],
								End: range_.End,
							},
						},
					},
				},
			}
		}
		findings = append(findings, finding)
		// A third repeat pairs with the second word only after it.
		index++
	}
	return findings
}

// duplicateWordAcrossLines reports the first word of the line comment
// current when it repeats the last word of the line comment previous, the
// line above it in the same group. The fix removes the word and the space
// after it, and is offered only when more text follows on the line, since
// an emptied line would split the comment into paragraphs.
func duplicateWordAcrossLines(previous, current source.Comment) (Finding, bool) {
	before := withoutDocReferences(withoutMisspellNonWords(previous.Raw))
	after := withoutDocReferences(withoutMisspellNonWords(current.Raw))
	last := duplicateWordField.FindAllStringIndex(before[2:], -1)
	fields := duplicateWordField.FindAllStringIndex(after[2:], -1)
	if len(last) == 0 || len(fields) == 0 {
		return Finding{}, false
	}
	end := 2 + last[len(last) - 1][1]
	first := previous.Raw[2 + last[len(last) - 1][0]:end]
	word := fields[0]
	second := duplicateWordSecond.FindStringSubmatch(current.Raw[2 + word[0]:2 + word[1]])
	// Text blanked out after the last word or before the first one, such
	// as a doc link or a word joined to the comment marker, keeps them
	// apart.
	if second == nil ||
		second[1] != first ||
		strings.TrimSpace(previous.Raw[end:]) != "" ||
		strings.TrimSpace(current.Raw[2:2 + word[0]]) != "" ||
		!duplicateWordBounded(
			previous.Raw,
			2 + last[len(last) - 1][0],
			len(previous.Raw),
			true,
		) ||
		!duplicateWordBounded(current.Raw, 2, 2 + word[1], true) {
		return Finding{}, false
	}
	start := current.Range.Start + 2 + word[0]
	finding := Finding{
		MessageKey: duplicateWordID,
		Message: fmt.Sprintf("`%s` is repeated", first),
		Range: source.Range{Start: start, End: start + len(first)},
		Help: "remove one `" + first + "`",
	}
	rest := current.Raw[2 + word[1]:]
	trimmed := strings.TrimLeft(rest, " \t")
	if len(second[0]) == len(first) && strings.TrimSpace(trimmed) != "" {
		finding.Fixes = []Fix{
			{
				Name: "remove-duplicate-word",
				Safety: FixSafe,
				Edits: []Edit{
					{
						Range: source.Range{
							Start: start,
							End: start + len(first) + len(rest) -
								len(trimmed),
						},
					},
				},
			},
		}
	}
	return finding, true
}

// withoutPairStartingAt drops the line finding whose repeat follows the
// word ending at end, which its fix edit starts from.
func withoutPairStartingAt(findings []Finding, end int) []Finding {
	kept := findings[:0]
	for _, finding := range findings {
		if finding.Fixes[0].Edits[0].Range.Start != end {
			kept = append(kept, finding)
		}
	}
	return kept
}

// duplicateWordBounded reports whether the text from start to end stands
// alone in text, a comment or a quoted string literal: whitespace, the
// comment markers or the string's quotes on both sides, so a field that
// redaction cut short, such as the in the[0], does not pair.
func duplicateWordBounded(text string, start, end int, comment bool) bool {
	before := start == 0 || unicode.IsSpace(rune(text[start - 1]))
	after := end == len(text) || unicode.IsSpace(rune(text[end]))
	if comment {
		before = before ||
			start == 2 &&
				(strings.HasPrefix(text, "//") || strings.HasPrefix(text, "/*"))
		after = after || strings.HasPrefix(text[end:], "*/")
	} else {
		before = before || start == 1
		after = after || end == len(text) - 1
	}
	return before && after
}

// withoutQuotes blanks out the delimiters of a string literal, keeping its
// length, so the first and last words stand alone.
func withoutQuotes(literal string) string {
	return " " + literal[1:len(literal) - 1] + " "
}
