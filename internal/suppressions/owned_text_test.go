package suppressions_test

import (
	"testing"

	"github.com/faustbrian/glippy/internal/source"
	"github.com/faustbrian/glippy/internal/suppressions"
)

func TestValidateOwnedTextRejectsDifferentCodeUnderADirective(t *testing.T) {
	t.Parallel()

	load := func(input string) *source.File {
		t.Helper()
		file, err := source.Load("sample.go", []byte(input))
		if err != nil {
			t.Fatal(err)
		}
		return file
	}
	before := load(
		"package sample\n\nimport (\n" +
			"\t//glippy:ignore deprecated-import -- legacy\n\t\"zz\"\n\t\"strings\"\n)\n\n" +
			"//glippy:ignore-start unused -- generated\nvar a = 1\n//glippy:ignore-end unused\n",
	)
	same := load(
		"package sample\n\nimport (\n" +
			"\t//glippy:ignore deprecated-import -- legacy\n\t\"zz\"\n\t\"strings\"\n)\n\n" +
			"//glippy:ignore-start unused -- generated\nvar a = 1\n//glippy:ignore-end unused\n",
	)
	sorted := load(
		"package sample\n\nimport (\n" +
			"\t//glippy:ignore deprecated-import -- legacy\n\t\"strings\"\n\t\"zz\"\n)\n\n" +
			"//glippy:ignore-start unused -- generated\nvar a = 1\n//glippy:ignore-end unused\n",
	)
	if err := suppressions.ValidateOwnedText(before, same); err != nil {
		t.Fatalf("ValidateOwnedText(same) = %v", err)
	}
	// Token positions are unchanged, so ValidateStable alone accepts it.
	if err := suppressions.ValidateStable(before, sorted); err != nil {
		t.Fatalf("ValidateStable(sorted) = %v", err)
	}
	if err := suppressions.ValidateOwnedText(before, sorted);
		err == nil || err.Error() != "suppression owned text changed" {
		t.Fatalf("ValidateOwnedText(sorted) = %v", err)
	}
	if err := suppressions.ValidateOwnedText(nil, same); err == nil {
		t.Fatal("ValidateOwnedText(nil) accepted")
	}
}
