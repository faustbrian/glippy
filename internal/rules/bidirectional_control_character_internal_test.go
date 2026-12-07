package rules

import (
	"go/ast"
	"testing"

	"github.com/faustbrian/glippy/internal/source"
)

func TestBidirectionalControlCharacterRequiresAFile(t *testing.T) {
	t.Parallel()

	file, err := source.Load("sample.go", []byte("package sample\n"))
	if err != nil {
		t.Fatal(err)
	}
	rule := bidirectionalControlCharacterRule{}
	if findings, err := rule.RunSyntax(&Context{file: file}, &ast.Ident{});
		err == nil || findings != nil {
		t.Fatalf("RunSyntax(ident) = %#v, %v", findings, err)
	}
}

func TestContainsBidirectionalControl(t *testing.T) {
	t.Parallel()

	for input, want := range
		map[string]bool{
			"": false,
			"plain": false,
			"\xe2": false,
			"\xe2\x80": false,
			"a\u2029\u202f\u2065\u206a\u200e": false,
			"—\u202a": true,
			"\u202e": true,
			"\u2066": true,
			"\u2069": true,
		} {
		if got := containsBidirectionalControl([]byte(input)); got != want {
			t.Fatalf("containsBidirectionalControl(%q) = %v, want %v", input, got, want)
		}
	}
}
