package rules

import (
	"strings"
	"testing"
)

func TestLineCommentOffsetAddsBackStrippedCarriageReturns(t *testing.T) {
	t.Parallel()

	input := []byte("package sample\n\n//go:embed x\r static\r\nvar files string\n")
	start := strings.Index(string(input), "//go:embed")
	// The scanner's text is "//go:embed x static".
	text := "//go:embed x static"
	staticStart := strings.Index(text, "static")
	if got := lineCommentOffset(input, start, staticStart, true);
		got != strings.Index(string(input), "static") {
		t.Fatalf("start offset = %d", got)
	}
	if got := lineCommentOffset(input, start, len(text), false);
		got != strings.Index(string(input), "\r\n") {
		t.Fatalf("end offset = %d", got)
	}
	xEnd := strings.Index(text, "x") + 1
	if got := lineCommentOffset(input, start, xEnd, false);
		got != strings.Index(string(input), "x\r") + 1 {
		t.Fatalf("end before a stray CR = %d", got)
	}
	if got := lineCommentOffset(input, start, 0, true); got != start {
		t.Fatalf("zero offset = %d", got)
	}
	if got := lineCommentOffset(input[:start + 3], start, 10, false); got != start + 3 {
		t.Fatalf("offset past the input = %d", got)
	}
}
