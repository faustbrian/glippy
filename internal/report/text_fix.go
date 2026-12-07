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

// fixHeading renders "fix[safety]: name (apply with --flag; needs import "p")".
// Output of a command that cannot apply fixes names the command that can.
func fixHeading(style textStyle, fix rules.Fix) string {
	flag := fixFlag(fix.Safety)
	if style.fixCommand != "" {
		flag = style.fixCommand + " " + flag
	}
	details := []string{"apply with " + flag}
	for _, requirement := range fix.RequiredImports {
		details = append(
			details,
			"needs import " + strconv.Quote(safeHumanText(requirement.Path)),
		)
	}
	return style.bold("fix[" + safeHumanText(string(fix.Safety)) + "]:") +
		" " +
		safeHumanText(fix.Name) +
		" (" +
		strings.Join(details, "; ") +
		")"
}

// Signs of fix snippet lines.
const (
	fixSignRemoved = '-'
	fixSignAdded = '+'
	fixSignInserted = '|'
	fixSignGap = '.'
)

// fixSnippetLine is one line of a fix snippet: a removed line, an added line,
// a line with text inserted inside it, or the gap between two hunks. raw is
// the line's physical text; focus is the byte the rendering keeps in view
// when it crops a long line, and insertEnd ends the inserted text.
type fixSnippetLine struct {
	number int
	sign byte
	raw string
	focus int
	insertEnd int
}

// fixHunk is a run of edits whose touched lines overlap or adjoin.
type fixHunk struct {
	edits []rules.Edit
	firstLine int
	lastLine int
}

// fixSnippet applies a fix's edits to the lines they touch and returns the
// lines to show, hunk by hunk. Lines a hunk leaves unchanged at its start or
// end are omitted, removed lines carry -, added lines +, numbered as in the
// fixed file, and one insertion inside a single line keeps the line and marks
// the inserted text. It returns no lines for a fix without edits, with
// overlapping edits, or with two insertions at one offset, which the fix
// engine rejects.
func fixSnippet(textFile textSource, fix rules.Fix) []fixSnippetLine {
	if len(fix.Edits) == 0 {
		return nil
	}
	edits := slices.Clone(fix.Edits)
	slices.SortFunc(
		edits,
		func(left, right rules.Edit) int {
			if left.Range.Start != right.Range.Start {
				return left.Range.Start - right.Range.Start
			}
			return left.Range.End - right.Range.End
		},
	)
	hunks := make([]fixHunk, 0, len(edits))
	for index, edit := range edits {
		if index > 0 {
			previous := edits[index - 1].Range
			if edit.Range.Start < previous.End ||
				edit.Range == previous && edit.Range.Start == edit.Range.End {
				return nil
			}
		}
		lastOffset := edit.Range.Start
		if edit.Range.End > edit.Range.Start {
			lastOffset = edit.Range.End - 1
		}
		firstLine := textFile.lineIndex(edit.Range.Start)
		lastLine := textFile.lineIndex(lastOffset)
		if count := len(hunks); count > 0 && firstLine <= hunks[count - 1].lastLine + 1 {
			hunks[count - 1].edits = append(hunks[count - 1].edits, edit)
			hunks[count - 1].lastLine = max(hunks[count - 1].lastLine, lastLine)
			continue
		}
		hunks = append(
			hunks,
			fixHunk{
				edits: []rules.Edit{edit},
				firstLine: firstLine,
				lastLine: lastLine,
			},
		)
	}
	lines := make([]fixSnippetLine, 0)
	shift := 0
	for _, hunk := range hunks {
		hunkLines, change := hunkSnippet(textFile, hunk, shift)
		shift += change
		if len(hunkLines) == 0 {
			continue
		}
		if len(lines) > 0 {
			lines = append(lines, fixSnippetLine{sign: fixSignGap})
		}
		lines = append(lines, hunkLines...)
	}
	return lines
}

// hunkSnippet returns the lines of one hunk, numbering added lines after the
// net line change shift of earlier hunks, and the hunk's own net change.
func hunkSnippet(textFile textSource, hunk fixHunk, shift int) ([]fixSnippetLine, int) {
	spanStart := textFile.lineStarts[hunk.firstLine]
	spanEnd := len(textFile.bytes)
	if hunk.lastLine + 1 < len(textFile.lineStarts) {
		spanEnd = textFile.lineStarts[hunk.lastLine + 1]
	}
	var replaced strings.Builder
	cursor := spanStart
	for _, edit := range hunk.edits {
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
	// The net change counts line breaks, so a hunk left blank still
	// occupies the lines its breaks keep.
	change := strings.Count(replaced.String(), "\n") -
		strings.Count(string(textFile.bytes[spanStart:spanEnd]), "\n")
	if edit := hunk.edits[0];
		len(hunk.edits) == 1 &&
			edit.Range.Start == edit.Range.End &&
			len(before) == 1 &&
			len(after) == 1 {
		offset := edit.Range.Start - spanStart
		return []fixSnippetLine{
			{
				number: hunk.firstLine + shift + 1,
				sign: fixSignInserted,
				raw: after[0],
				focus: offset,
				insertEnd: offset + len(edit.NewText),
			},
		}, change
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
	removed := before[prefix:len(before) - suffix]
	added := after[prefix:len(after) - suffix]
	lines := make([]fixSnippetLine, 0, len(removed) + len(added))
	for index, raw := range removed {
		focus := 0
		if index < len(added) {
			focus = firstDifference(raw, added[index])
		}
		lines = append(
			lines,
			fixSnippetLine{
				number: hunk.firstLine + prefix + index + 1,
				sign: fixSignRemoved,
				raw: raw,
				focus: focus,
			},
		)
	}
	for index, raw := range added {
		focus := 0
		if index < len(removed) {
			focus = firstDifference(removed[index], raw)
		}
		lines = append(
			lines,
			fixSnippetLine{
				number: hunk.firstLine + shift + prefix + index + 1,
				sign: fixSignAdded,
				raw: raw,
				focus: focus,
			},
		)
	}
	return lines, change
}

// firstDifference returns the first byte offset where two lines differ.
func firstDifference(left, right string) int {
	index := 0
	for index < len(left) && index < len(right) && left[index] == right[index] {
		index++
	}
	return index
}

// snippetLines splits text into lines without their line endings. Empty text
// has no lines.
func snippetLines(text string) []string {
	if text == "" {
		return nil
	}
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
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

// writeFixSnippet writes a fix's lines in a frame, rendering at most
// textFrameMaxLines of them.
func writeFixSnippet(output *strings.Builder, style textStyle, lines []fixSnippetLine) {
	if len(lines) == 0 {
		return
	}
	shown := make([]fixSnippetLine, 0, textFrameMaxLines)
	hidden := 0
	for _, line := range lines {
		switch {
		case line.sign == fixSignGap:
			if len(shown) - gapCount(shown) < textFrameMaxLines {
				shown = append(shown, line)
			}
		case len(shown) - gapCount(shown) < textFrameMaxLines:
			shown = append(shown, line)
		default:
			hidden++
		}
	}
	width := 0
	for _, line := range shown {
		width = max(width, len(strconv.Itoa(line.number)))
	}
	bar := style.gutter(fmt.Sprintf("%*s |", width + 1, ""))
	output.WriteString(bar + "\n")
	for _, line := range shown {
		switch line.sign {
		case fixSignGap:
			fmt.Fprintf(output, "%s ...\n", bar)
		case fixSignRemoved, fixSignAdded:
			code := ansiGreen
			if line.sign == fixSignRemoved {
				code = ansiRed
			}
			text, _ := renderFrameLine([]byte(line.raw), line.focus, line.focus)
			fmt.Fprintf(
				output,
				"%s %s %s\n",
				style.gutter(fmt.Sprintf(" %*d", width, line.number)),
				style.paint(code, string(line.sign)),
				text,
			)
		default:
			text, marker := renderFrameLine(
				[]byte(line.raw),
				line.focus,
				line.insertEnd,
			)
			fmt.Fprintf(
				output,
				"%s %s\n",
				style.gutter(fmt.Sprintf(" %*d |", width, line.number)),
				text,
			)
			fmt.Fprintf(
				output,
				"%s %s\n",
				bar,
				style.marker(ansiGreen, strings.ReplaceAll(marker, "^", "~")),
			)
		}
	}
	if hidden == 1 {
		fmt.Fprintf(output, "%s ... 1 more line\n", bar)
	} else if hidden > 1 {
		fmt.Fprintf(output, "%s ... %d more lines\n", bar, hidden)
	}
	output.WriteString(bar + "\n")
}

func gapCount(lines []fixSnippetLine) int {
	count := 0
	for _, line := range lines {
		if line.sign == fixSignGap {
			count++
		}
	}
	return count
}
