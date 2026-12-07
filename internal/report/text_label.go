package report

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

// textLabelWidth is the display width up to which a label follows its span's
// markers on the marker line; a longer one goes below with a connector.
const textLabelWidth = 100

// frameLabels holds the primary span's label and the labelled secondary spans
// a source frame may draw.
type frameLabels struct {
	primary string
	secondary []frameSpan
	// related draws the frame for a related span: a ::: arrow and - markers.
	related bool
	// width is the smallest gutter width, so every frame of one finding
	// shares the widest line number's gutter.
	width int
}

// frameSpanWindow is how many lines around the primary span a secondary span
// may be to be drawn in the primary frame.
const frameSpanWindow = 3

// nearbySpanLines returns the lines of secondary spans that a frame of the
// lines first through last draws: single-line spans within frameSpanWindow
// lines of it, on lines short enough to draw markers on.
func nearbySpanLines(textFile textSource, first, last int, spans []frameSpan) []int {
	lines := make([]int, 0, len(spans))
	for _, span := range spans {
		line := textFile.lineIndex(span.sourceRange.Start)
		lineStart, lineEnd := textFile.lineBounds(line)
		if span.sourceRange.End > lineEnd ||
			line < first - frameSpanWindow ||
			line > last + frameSpanWindow ||
			lineEnd - lineStart > textFrameMaxSourceBytes {
			continue
		}
		lines = append(lines, line)
	}
	return lines
}

// frameSpan is a labelled secondary span, drawn with - markers when it lies
// on one line of the frame.
type frameSpan struct {
	sourceRange source.Range
	label string
}

// spanLabel is one label of a marker line, at the display column of its
// span's first marker; end is the column after its span's last marker.
type spanLabel struct {
	column int
	end int
	text string
	code string
}

// writeFrameMarkers writes the marker line under one frame line: the primary
// carets from marker, - markers for the secondary spans on the line, and the
// labels. Without labels it writes the plain caret line. drawn records which
// secondary spans were drawn.
func writeFrameMarkers(
	output *strings.Builder,
	style textStyle,
	bar string,
	physical []byte,
	lineStart int,
	marker string,
	markerCode string,
	primaryLabel string,
	secondary []frameSpan,
	drawn []bool,
) {
	cells := []byte(marker)
	codes := make([]string, len(cells))
	for index, cell := range cells {
		if cell != ' ' {
			codes[index] = markerCode
		}
	}
	labels := make([]spanLabel, 0, 1 + len(secondary))
	if primaryLabel != "" {
		column := len(marker) - len(strings.TrimLeft(marker, " "))
		labels = append(
			labels,
			spanLabel{
				column: column,
				end: len(marker),
				text: safeHumanText(primaryLabel),
				code: markerCode,
			},
		)
	}
	lineEnd := lineStart + len(physical)
	drewSecondary := false
	for index, span := range secondary {
		if span.sourceRange.Start < lineStart ||
			span.sourceRange.End > lineEnd ||
			len(physical) > textFrameMaxSourceBytes {
			continue
		}
		_, spanMarker := renderFrameLine(
			physical,
			span.sourceRange.Start - lineStart,
			span.sourceRange.End - lineStart,
		)
		column := len(spanMarker) - len(strings.TrimLeft(spanMarker, " "))
		for len(cells) < len(spanMarker) {
			cells = append(cells, ' ')
			codes = append(codes, "")
		}
		for cell := column; cell < len(spanMarker); cell++ {
			if cells[cell] == ' ' {
				cells[cell] = '-'
				codes[cell] = ansiBlue
			}
		}
		drawn[index] = true
		drewSecondary = true
		if span.label == "" {
			continue
		}
		labels = append(
			labels,
			spanLabel{
				column: column,
				end: len(spanMarker),
				text: safeHumanText(span.label),
				code: ansiBlue,
			},
		)
	}
	if !drewSecondary && len(labels) == 0 {
		output.WriteString(bar + " " + style.marker(markerCode, marker) + "\n")
		return
	}
	painted := paintCells(style, cells, codes)
	if len(labels) == 0 {
		output.WriteString(bar + " " + painted + "\n")
		return
	}
	sortSpanLabels(labels)
	// The last label follows the markers only when its span owns the
	// line's last marker cell; otherwise it could sit beside another span.
	last := labels[len(labels) - 1]
	below := labels[:len(labels) - 1]
	markerEnd := len(strings.TrimRight(string(cells), " "))
	if last.end == markerEnd &&
		markerEnd + 1 + utf8.RuneCountInString(last.text) <= textLabelWidth {
		output.WriteString(
			bar + " " + painted + " " + style.paint(last.code, last.text) + "\n",
		)
	} else {
		output.WriteString(bar + " " + painted + "\n")
		below = labels
	}
	if len(below) == 0 {
		return
	}
	// One connector row joins every label below to its span, then each
	// label takes a row, rightmost first, under the connectors to its left.
	output.WriteString(bar + " " + connectorLine(style, below) + "\n")
	for index := len(below) - 1; index >= 0; index-- {
		output.WriteString(
			bar +
				" " +
				connectorLine(style, below[:index]) +
				labelAt(style, below[:index], below[index]) +
				"\n",
		)
	}
}

// sortSpanLabels orders labels by column, keeping the primary first on ties.
func sortSpanLabels(labels []spanLabel) {
	for index := 1; index < len(labels); index++ {
		for cursor := index;
			cursor > 0 && labels[cursor].column < labels[cursor - 1].column;
			cursor-- {
			labels[cursor], labels[cursor - 1] = labels[cursor - 1], labels[cursor]
		}
	}
}

// connectorLine draws a | at each label's column, in its colour.
func connectorLine(style textStyle, labels []spanLabel) string {
	var line strings.Builder
	cursor := 0
	for _, label := range labels {
		if label.column < cursor {
			continue
		}
		line.WriteString(strings.Repeat(" ", label.column - cursor))
		line.WriteString(style.paint(label.code, "|"))
		cursor = label.column + 1
	}
	return line.String()
}

// labelAt writes label at its column after the connectors drawn for the
// labels to its left.
func labelAt(style textStyle, left []spanLabel, label spanLabel) string {
	cursor := 0
	for _, item := range left {
		if item.column >= cursor {
			cursor = item.column + 1
		}
	}
	// A label that shares its column with a connector starts after it.
	spaces := label.column - cursor
	if spaces < 0 {
		spaces = 1
	}
	return strings.Repeat(" ", spaces) + style.paint(label.code, label.text)
}

// paintCells paints runs of marker cells in their colours.
func paintCells(style textStyle, cells []byte, codes []string) string {
	end := len(cells)
	var painted strings.Builder
	for start := 0; start < end; {
		next := start + 1
		for next < end && codes[next] == codes[start] {
			next++
		}
		if codes[start] == "" {
			painted.Write(cells[start:next])
		} else {
			painted.WriteString(style.paint(codes[start], string(cells[start:next])))
		}
		start = next
	}
	return painted.String()
}

// drawnSpans reports which secondary spans a frame with plan draws: those on
// one of its lines, within that line, on a line short enough for markers.
func drawnSpans(textFile textSource, plan framePlan, spans []frameSpan) []bool {
	drawn := make([]bool, len(spans))
	for index, span := range spans {
		line := textFile.lineIndex(span.sourceRange.Start)
		lineStart, lineEnd := textFile.lineBounds(line)
		_, shown := slices.BinarySearch(plan.lines, line)
		drawn[index] = shown &&
			span.sourceRange.End <= lineEnd &&
			lineEnd - lineStart <= textFrameMaxSourceBytes
	}
	return drawn
}

// relatedFrame is one ::: frame: an anchor related span and the related
// spans near it that the frame also draws.
type relatedFrame struct {
	anchor rules.Related
	position source.Position
	members []frameSpan
	plan framePlan
}

// relatedFrameGroups groups the related spans the primary frame does not
// draw into ::: frames in source order. Each frame starts at the first span
// left and also draws the later spans nearbySpanLines finds near it.
func relatedFrameGroups(
	textFile textSource,
	related []rules.Related,
	positions []source.Position,
	drawn []bool,
) []relatedFrame {
	order := make([]int, 0, len(related))
	for index := range related {
		if !drawn[index] {
			order = append(order, index)
		}
	}
	slices.SortStableFunc(
		order,
		func(left, right int) int {
			return related[left].Range.Start - related[right].Range.Start
		},
	)
	groups := make([]relatedFrame, 0, len(order))
	for len(order) > 0 {
		anchor := order[0]
		rest := order[1:]
		candidates := make([]frameSpan, len(rest))
		for index, member := range rest {
			candidates[index] = frameSpan{
				sourceRange: related[member].Range,
				label: relatedLabel(related[member]),
			}
		}
		// The anchor's range is valid, so its plan cannot fail.
		plan, _ := planFrame(
			textFile,
			related[anchor].Range,
			positions[anchor],
			frameLabels{secondary: candidates},
		)
		taken := drawnSpans(textFile, plan, candidates)
		group := relatedFrame{
			anchor: related[anchor],
			position: positions[anchor],
			plan: plan,
		}
		remaining := make([]int, 0, len(rest))
		for index, member := range rest {
			if taken[index] {
				group.members = append(group.members, candidates[index])
				continue
			}
			remaining = append(remaining, member)
		}
		groups = append(groups, group)
		order = remaining
	}
	return groups
}
