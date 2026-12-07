package source_test

import (
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/source"
)

func TestNodeEndMovesAnOffsetInsideATokenToItsPhysicalEnd(t *testing.T) {
	t.Parallel()

	input := "package sample\r\n\r\n/* a\r\nb */\r\nvar x = 1\r\n"
	file, err := source.Load("sample.go", []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	commentStart := strings.Index(input, "/*")
	commentEnd := commentStart + len("/* a\r\nb */")
	for name, test := range
		map[string]struct {
			offset int
			want int
		}{
			"file start": {offset: 0, want: 0},
			"inside a comment": {offset: commentEnd - 1, want: commentEnd},
			"comment end": {offset: commentEnd, want: commentEnd},
			"trivia": {offset: commentEnd + 1, want: commentEnd + 1},
			"file end": {offset: len(input), want: len(input)},
		} {
		if got := file.NodeEnd(test.offset); got != test.want {
			t.Fatalf("%s: NodeEnd(%d) = %d, want %d", name, test.offset, got, test.want)
		}
	}
	var missing *source.File
	if got := missing.NodeEnd(7); got != 7 {
		t.Fatalf("nil NodeEnd(7) = %d, want 7", got)
	}
}
