package source_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/source"
)

func TestLoadModuleFileKeepsOnlySuppressionDirectives(t *testing.T) {
	t.Parallel()

	input := "// The service.\nmodule example.com/service //glippy:ignore-line a -- why\n" +
		"//gox:ignore b\n//nolint\n"
	var comments []source.Range
	for _, raw := range
		[]string{
			"// The service.",
			"//glippy:ignore-line a -- why",
			"//gox:ignore b",
			"//nolint",
		} {
		start := strings.Index(input, raw)
		comments = append(comments, source.Range{Start: start, End: start + len(raw)})
	}
	file, err := source.LoadModuleFile("/work/./go.mod", []byte(input), comments)
	if err != nil {
		t.Fatal(err)
	}
	want := []source.Directive{
		{
			Kind: source.DirectiveGlippySuppression,
			Range: comments[1],
			Raw: "//glippy:ignore-line a -- why",
		},
		{
			Kind: source.DirectiveLegacyGoxSuppression,
			Range: comments[2],
			Raw: "//gox:ignore b",
		},
	}
	if got := file.Directives(); !slices.Equal(got, want) {
		t.Fatalf("Directives() = %#v, want %#v", got, want)
	}
	if file.Path() != "/work/go.mod" ||
		string(file.Bytes()) != input ||
		!file.CanAnalyze() ||
		file.CanFormat() ||
		len(file.Tokens()) != 0 ||
		len(file.Comments()) != 0 {
		t.Fatalf("LoadModuleFile() = %#v", file)
	}
	position, found := file.Position(16)
	if !found || position.Line != 2 || position.Column != 1 {
		t.Fatalf("Position(16) = %#v, %v", position, found)
	}
}

func TestLoadModuleFileRejectsInvalidInput(t *testing.T) {
	t.Parallel()

	input := []byte("module m // a\n// b\n")
	for name, comments := range
		map[string][]source.Range{
			"unordered": {{Start: 14, End: 18}, {Start: 9, End: 13}},
			"reversed": {{Start: 13, End: 9}},
			"past the end": {{Start: 14, End: 40}},
			"not a comment": {{Start: 0, End: 6}},
		} {
		file, err := source.LoadModuleFile("/go.mod", input, comments)
		if file != nil || err == nil {
			t.Fatalf("%s: LoadModuleFile() = %v, %v", name, file, err)
		}
	}
	file, err := source.LoadModuleFile("/go.mod", make([]byte, source.MaxFileSize + 1), nil)
	if file != nil || !errors.Is(err, source.ErrTooLarge) {
		t.Fatalf("oversized LoadModuleFile() = %v, %v", file, err)
	}
}
