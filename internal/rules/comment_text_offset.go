package rules

// lineCommentOffset maps a byte offset in a line comment's text to its
// physical source offset. go/scanner strips every carriage return from a //
// comment's text, so each one before the offset is added back. start is the
// physical offset of the comment's //. A start offset also skips carriage
// returns that directly follow it, so a span never begins on one; an end
// offset stops before them.
func lineCommentOffset(input []byte, start, textOffset int, spanStart bool) int {
	physical := start
	for remaining := textOffset; remaining > 0 && physical < len(input); physical++ {
		if input[physical] != '\r' {
			remaining--
		}
	}
	for spanStart && physical < len(input) && input[physical] == '\r' {
		physical++
	}
	return physical
}
