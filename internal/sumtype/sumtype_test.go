package sumtype_test

import (
	"testing"

	"github.com/faustbrian/glippy/internal/sumtype"
)

func TestPackageMayDeclare(t *testing.T) {
	t.Parallel()

	for source, want := range
		map[string]bool{
			"package p\n//sumtype:decl\ntype T interface{ t() }\n": true,
			"package p\n//sumtype:\rdecl\ntype T interface{ t() }\n": true,
			"package p\n// sumtype:decl\n": false,
			"package p\ntype T interface{ t() }\n": false,
		} {
		if got := sumtype.PackageMayDeclare([]byte(source)); got != want {
			t.Fatalf("PackageMayDeclare(%q) = %v, want %v", source, got, want)
		}
	}
}
