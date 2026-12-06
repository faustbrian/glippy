package source_test

import (
	"slices"
	"testing"

	"github.com/faustbrian/glippy/internal/source"
)

func TestWireDirectiveIsNotASuppression(t *testing.T) {
	t.Parallel()

	file, err := source.Load(
		"wire.go",
		[]byte(
			"package wire\n\n//glippy:wire\ntype A struct{}\n\n//glippy:wire marked\ntype B struct{}\n\n" +
				"//glippy:wired\ntype C struct{}\n",
		),
	)
	if err != nil {
		t.Fatal(err)
	}
	got := make([]source.DirectiveKind, 0, len(file.Directives()))
	for _, directive := range file.Directives() {
		got = append(got, directive.Kind)
	}
	want := []source.DirectiveKind{
		source.DirectiveGlippyWire,
		source.DirectiveGlippyWire,
		source.DirectiveGlippySuppression,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("directive kinds = %v, want %v", got, want)
	}
}

func TestWireDirectiveFragmentsValidate(t *testing.T) {
	t.Parallel()

	fragment, err := source.LoadFragment(
		"wire.go",
		source.FragmentDeclaration,
		[]byte("//glippy:wire\ntype A struct{}\n"),
	)
	if err != nil || fragment == nil {
		t.Fatalf("LoadFragment() = %v, %v", fragment, err)
	}
}
