package report

import (
	"strings"

	"github.com/faustbrian/glippy/internal/rules"
)

// TextOptions selects how the human text reporters render.
type TextOptions struct {
	// Short renders source-free, location-oriented lines instead of source
	// frames.
	Short bool
	// Color adds ANSI terminal colours in the style of rustc. Without it the
	// output holds no escape sequences.
	Color bool
	// FixCommand, when set, names the command that applies fixes, such as
	// "glippy lint", in output of a command that cannot apply them.
	FixCommand string
}

const (
	ansiBold = "1"
	ansiRed = "1;31"
	ansiYellow = "1;33"
	ansiBlue = "1;34"
	ansiCyan = "1;36"
	ansiGreen = "1;32"
)

// textStyle paints human output. The zero value paints nothing.
type textStyle struct {
	color bool
	fixCommand string
}

func newTextStyle(options TextOptions) textStyle {
	return textStyle{color: options.Color, fixCommand: options.FixCommand}
}

func (s textStyle) paint(code, text string) string {
	if !s.color || text == "" {
		return text
	}
	return "\x1b[" + code + "m" + text + "\x1b[0m"
}

func (s textStyle) bold(text string) string {
	return s.paint(ansiBold, text)
}

// gutter paints the line-number gutter, its bars and the --> arrow.
func (s textStyle) gutter(text string) string {
	return s.paint(ansiBlue, text)
}

// severityCode is the colour of a severity and of its primary markers.
func severityCode(severity rules.Severity) string {
	switch severity {
	case rules.SeverityError:
		return ansiRed
	case rules.SeverityWarn:
		return ansiYellow
	default:
		return ansiBold
	}
}

// marker paints the carets of a frame marker line, leaving its leading
// alignment spaces plain.
func (s textStyle) marker(code, marker string) string {
	carets := strings.TrimLeft(marker, " ")
	return marker[:len(marker) - len(carets)] + s.paint(code, carets)
}
