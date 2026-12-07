package fix

import (
	"fmt"

	glippyformat "github.com/faustbrian/glippy/internal/format"
	"github.com/faustbrian/glippy/internal/source"
	"golang.org/x/tools/imports"
)

// Formatter selects how the coordinator normalizes a file after it applies
// fixes. The zero value is FormatterGlippy.
type Formatter int

const (
	// FormatterGlippy formats the whole fixed file with glippy fmt.
	FormatterGlippy Formatter = iota
	// FormatterGofmt formats the fixed file with gofmt and sorts and groups
	// its imports the way goimports does, without adding or removing any.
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
		return imports.Process(
			file.Path(),
			file.Bytes(),
			&imports.Options{
				Comments: true,
				TabIndent: true,
				TabWidth: 8,
				FormatOnly: true,
			},
		)
	default:
		return nil, fmt.Errorf("unknown fix formatter %v", formatter)
	}
}
