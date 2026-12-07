package report

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/faustbrian/glippy/internal/rules"
)

// fixFlag names the lint flag that applies fixes of a safety level.
func fixFlag(safety rules.FixSafety) string {
	switch safety {
	case rules.FixSafe:
		return "--fix"
	case rules.FixSuggestion:
		return "--fix-suggestions"
	default:
		return "--fix-unsafe"
	}
}

// fixHeading renders "fix[safety]: name (apply with --flag; adds import "p")".
func fixHeading(style textStyle, fix rules.Fix) string {
	details := []string{"apply with " + fixFlag(fix.Safety)}
	for _, requirement := range fix.RequiredImports {
		details = append(
			details,
			"adds import " + strconv.Quote(safeHumanText(requirement.Path)),
		)
	}
	return style.bold("fix[" + safeHumanText(string(fix.Safety)) + "]:") +
		" " +
		safeHumanText(fix.Name) +
		" (" +
		strings.Join(details, "; ") +
		")"
}

// fixSnippetLine is one rendered line of a fix snippet: a removed line, an
// added line, or a line with inserted text and its ~ marker.
type fixSnippetLine struct {
	number int
	sign byte
	text string
	marker string
}

// fixSnippet applies a fix's edits to the lines they touch and returns the
// lines to show. Lines the edits leave unchanged are omitted, removed lines
// carry -, added lines +, and one insertion inside a single line keeps the
// line and marks the inserted text with ~. It returns no lines for a fix
// without edits or with overlapping edits.
func fixSnippet(textFile textSource, fix rules.Fix) []fixSnippetLine {
	if len(fix.Edits) == 0 {
		return nil
	}
	edits := slices.Clone(fix.Edits)
	slices.SortFunc(
		edits,
		func(left, right rules.Edit) int {
			return left.Range.Start - right.Range.Start
		},
	)
	for index := 1; index < len(edits); index++ {
		if edits[index].Range.Start < edits[index - 1].Range.End {
			return nil
		}
	}
	first := edits[0].Range.Start
	last := edits[len(edits) - 1].Range
	lastOffset := last.Start
	if last.End > last.Start {
		lastOffset = last.End - 1
	}
	firstLine := textFile.lineIndex(first)
	lastLine := textFile.lineIndex(lastOffset)
	spanStart := textFile.lineStarts[firstLine]
	spanEnd := len(textFile.bytes)
	if lastLine + 1 < len(textFile.lineStarts) {
		spanEnd = textFile.lineStarts[lastLine + 1]
	}
	var replaced strings.Builder
	cursor := spanStart
	for _, edit := range edits {
		replaced.Write(textFile.bytes[cursor:edit.Range.Start])
		replaced.WriteString(edit.NewText)
		cursor = edit.Range.End
	}
	replaced.Write(textFile.bytes[cursor:spanEnd])
	before := snippetLines(string(textFile.bytes[spanStart:spanEnd]))
	after := snippetLines(replaced.String())
	if strings.TrimSpace(replaced.String()) == "" {
		after = nil
	}
	if len(edits) == 1 &&
		edits[0].Range.Start == edits[0].Range.End &&
		len(before) == 1 &&
		len(after) == 1 {
		offset := edits[0].Range.Start - spanStart
		line, marker := renderFrameLine(
			[]byte(after[0]),
			offset,
			offset + len(edits[0].NewText),
		)
		return []fixSnippetLine{
			{
				number: firstLine + 1,
				sign: '|',
				text: line,
				marker: strings.ReplaceAll(marker, "^", "~"),
			},
		}
	}
	prefix := 0
	for prefix < len(before) && prefix < len(after) && before[prefix] == after[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < len(before) - prefix &&
		suffix < len(after) - prefix &&
		before[len(before) - 1 - suffix] == after[len(after) - 1 - suffix] {
		suffix++
	}
	lines := make([]fixSnippetLine, 0)
	for index, text := range before[prefix:len(before) - suffix] {
		line, _ := renderFrameLine([]byte(text), 0, 0)
		lines = append(
			lines,
			fixSnippetLine{
				number: firstLine + prefix + index + 1,
				sign: '-',
				text: line,
			},
		)
	}
	for index, text := range after[prefix:len(after) - suffix] {
		line, _ := renderFrameLine([]byte(text), 0, 0)
		lines = append(
			lines,
			fixSnippetLine{
				number: firstLine + prefix + index + 1,
				sign: '+',
				text: line,
			},
		)
	}
	return lines
}

// snippetLines splits text into lines without their line endings.
func snippetLines(text string) []string {
	text = strings.TrimSuffix(text, "\n")
	lines := strings.Split(text, "\n")
	for index, line := range lines {
		lines[index] = strings.TrimSuffix(line, "\r")
	}
	return lines
}

// lineIndex returns the zero-based line that holds offset.
func (textFile textSource) lineIndex(offset int) int {
	index, found := slices.BinarySearch(textFile.lineStarts, offset)
	if !found {
		index--
	}
	return index
}

// writeFixSnippet writes a fix's lines in a frame, showing at most
// textFrameMaxLines of them.
func writeFixSnippet(output *strings.Builder, style textStyle, lines []fixSnippetLine) {
	if len(lines) == 0 {
		return
	}
	shown := lines
	if len(shown) > textFrameMaxLines {
		shown = shown[:textFrameMaxLines]
	}
	width := 0
	for _, line := range shown {
		width = max(width, len(strconv.Itoa(line.number)))
	}
	bar := style.gutter(fmt.Sprintf("%*s |", width + 1, ""))
	output.WriteString(bar + "\n")
	for _, line := range shown {
		gutter := style.gutter(fmt.Sprintf(" %*d", width, line.number))
		switch line.sign {
		case '-':
			fmt.Fprintf(
				output,
				"%s %s %s\n",
				gutter,
				style.paint(ansiRed, "-"),
				line.text,
			)
		case '+':
			fmt.Fprintf(
				output,
				"%s %s %s\n",
				gutter,
				style.paint(ansiGreen, "+"),
				line.text,
			)
		default:
			fmt.Fprintf(
				output,
				"%s %s\n",
				style.gutter(fmt.Sprintf(" %*d |", width, line.number)),
				line.text,
			)
			fmt.Fprintf(output, "%s %s\n", bar, style.marker(ansiGreen, line.marker))
		}
	}
	if hidden := len(lines) - len(shown); hidden > 0 {
		fmt.Fprintf(output, "%s ... %d more lines\n", bar, hidden)
	}
	output.WriteString(bar + "\n")
}
