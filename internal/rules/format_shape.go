package rules

import (
	"strings"
	"unicode/utf8"
)

// formatShape describes how the fmt package parses a constant format string.
// It mirrors fmt's doPrintf for formats without explicit argument indexes.
type formatShape struct {
	// known is false when the format uses an explicit argument index or ends
	// in an incomplete directive, so the other fields are not reliable.
	known bool
	// operands counts the directives and star widths or precisions that
	// each take one argument.
	operands int
	// wraps reports whether a directive uses the %w verb.
	wraps bool
	// endsWithArgument reports whether the last directive that writes output
	// formats an argument, whose text can end in anything.
	endsWithArgument bool
	// endsWithNewline reports whether the format ends with a literal newline
	// after its last directive.
	endsWithNewline bool
	// lastVerb is the verb of the last directive that takes an argument.
	lastVerb rune
}

func scanFormat(format string) formatShape {
	shape := formatShape{known: true}
	for index := 0; index < len(format); {
		if format[index] != '%' {
			shape.endsWithArgument = false
			shape.endsWithNewline = format[index] == '\n'
			index++
			continue
		}
		index++
		for index < len(format) && strings.IndexByte("#0+- ", format[index]) >= 0 {
			index++
		}
		var parsed bool
		index, parsed = scanFormatNumber(format, index, &shape)
		if parsed && index + 1 < len(format) && format[index] == '.' {
			index, parsed = scanFormatNumber(format, index + 1, &shape)
		}
		if !parsed || index >= len(format) || format[index] == '[' {
			return formatShape{}
		}
		verb, size := utf8.DecodeRuneInString(format[index:])
		index += size
		if verb == '%' {
			shape.endsWithArgument = false
			shape.endsWithNewline = false
			continue
		}
		shape.operands++
		shape.wraps = shape.wraps || verb == 'w'
		shape.lastVerb = verb
		shape.endsWithArgument = true
		shape.endsWithNewline = false
	}
	return shape
}

// scanFormatNumber skips a width or precision, which is either a star that
// takes one argument or a run of digits. It reports false for a number above
// one million, where fmt stops parsing the rest of the format.
func scanFormatNumber(format string, index int, shape *formatShape) (int, bool) {
	if index < len(format) && format[index] == '*' {
		shape.operands++
		return index + 1, true
	}
	number := 0
	for index < len(format) && '0' <= format[index] && format[index] <= '9' {
		if number > 1e6 {
			return index, false
		}
		number = number * 10 + int(format[index] - '0')
		index++
	}
	return index, true
}

// newlineAppendable reports whether formatting format+"\n" with arguments
// operands produces the output of format followed by a newline: the format
// must parse the same way with the newline appended and use every argument,
// since fmt reports unused arguments after the formatted text.
func newlineAppendable(format string, arguments int) bool {
	shape := scanFormat(format)
	extended := scanFormat(format + "\n")
	return shape.known &&
		extended.known &&
		extended.operands == shape.operands &&
		extended.endsWithNewline &&
		shape.operands >= arguments
}
