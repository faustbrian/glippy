package fix

import (
	"bytes"
	"errors"
	"fmt"
	"go/format"
	"slices"
	"strings"

	glippyformat "github.com/faustbrian/glippy/internal/format"
	"github.com/faustbrian/glippy/internal/source"
	"github.com/faustbrian/glippy/internal/suppressions"
)

// Formatter selects how the coordinator normalizes a file after it applies
// fixes. The zero value is FormatterGlippy.
type Formatter int

const (
	// FormatterGlippy formats the whole fixed file with glippy fmt.
	FormatterGlippy Formatter = iota
	// FormatterGofmt formats the fixed file with gofmt.
	FormatterGofmt
)

// ParseFormatter returns the formatter with the stable name, as written in
// configuration and on the command line.
func ParseFormatter(name string) (Formatter, bool) {
	switch name {
	case "glippy":
		return FormatterGlippy, true
	case "gofmt":
		return FormatterGofmt, true
	default:
		return 0, false
	}
}

// String returns the formatter's stable name.
func (f Formatter) String() string {
	switch f {
	case FormatterGlippy:
		return "glippy"
	case FormatterGofmt:
		return "gofmt"
	default:
		return fmt.Sprintf("Formatter(%d)", int(f))
	}
}

func formatFixed(
	file *source.File,
	formatter Formatter,
	options glippyformat.Options,
) ([]byte, error) {
	switch formatter {
	case FormatterGlippy:
		return glippyformat.File(file, options)
	case FormatterGofmt:
		return gofmtFile(file)
	default:
		return nil, fmt.Errorf("unknown fix formatter %v", formatter)
	}
}

var byteOrderMark = []byte{0xef, 0xbb, 0xbf}

// gofmtFile formats a fixed file with gofmt, keeping a leading byte-order
// mark, which go/printer drops. gofmt sorts import specifications within each
// block and can carry comments with them, so the result must keep every
// comment's text and order and every suppression's ownership, as glippy fmt
// guarantees for its own output.
func gofmtFile(file *source.File) ([]byte, error) {
	body, _ := bytes.CutPrefix(file.Bytes(), byteOrderMark)
	formatted, err := format.Source(body)
	if err != nil {
		return nil, err
	}
	formatted = restoreByteOrderMark(file.Bytes(), formatted)
	formattedFile, err := source.Load(file.Path(), formatted)
	if err != nil {
		return nil, fmt.Errorf("gofmt output did not parse: %w", err)
	}
	if err := validateGofmtComments(file, formattedFile); err != nil {
		return nil, err
	}
	if err := suppressions.ValidateStable(file, formattedFile); err != nil {
		return nil, fmt.Errorf("gofmt output failed suppression validation: %w", err)
	}
	return formatted, nil
}

// validateGofmtComments rejects gofmt output, or a goimports-style import
// placement printed by gofmt, that changes any comment's text or order or the
// code any suppression owns.
func validateGofmtComments(before, after *source.File) error {
	if !slices.Equal(commentTexts(before), commentTexts(after)) {
		return errors.New("gofmt changed comment text or order")
	}
	if err := suppressions.ValidateOwnedText(before, after); err != nil {
		return fmt.Errorf("gofmt output failed suppression validation: %w", err)
	}
	return nil
}

// restoreByteOrderMark puts back the byte-order mark of original, which
// go/printer drops, on gofmt output.
func restoreByteOrderMark(original, formatted []byte) []byte {
	if !bytes.HasPrefix(original, byteOrderMark) {
		return formatted
	}
	return append(slices.Clone(byteOrderMark), formatted...)
}

// commentTexts returns each comment's text in source order. Carriage
// returns are left out, because gofmt writes LF line endings.
func commentTexts(file *source.File) []string {
	comments := file.Comments()
	texts := make([]string, len(comments))
	for index, comment := range comments {
		texts[index] = strings.ReplaceAll(comment.Raw, "\r", "")
	}
	return texts
}
