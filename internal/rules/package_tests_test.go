package rules_test

import (
	"reflect"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

func TestPackageContextTestsAreIndependentCopies(t *testing.T) {
	t.Parallel()

	if got := (*rules.PackageContext)(nil).Tests(); got.Loaded || got.Files != nil {
		t.Fatalf("nil Tests() = %#v", got)
	}
	files := []string{"/module/a_test.go"}
	ctx := rules.NewPackageContext(
		nil,
		"example.com/a",
		nil,
		nil,
		nil,
		false,
		nil,
		nil,
		rules.OptionSet{},
		rules.PackageTests{Loaded: true, Files: files},
	)
	files[0] = "/changed"
	got := ctx.Tests()
	got.Files[0] = "/mutated"
	if want := (rules.PackageTests{Loaded: true, Files: []string{"/module/a_test.go"}});
		!reflect.DeepEqual(ctx.Tests(), want) {
		t.Fatalf("Tests() = %#v, want %#v", ctx.Tests(), want)
	}
}
