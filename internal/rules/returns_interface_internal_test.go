package rules

import (
	"go/types"
	"testing"
)

func TestStandardLibraryPackageJudgesImportPaths(t *testing.T) {
	t.Parallel()

	cases := []struct {
		current, imported string
		standard bool
	}{
		{"example.com/app", "io/fs", true},
		{"example.com/app", "example.com/app/store", false},
		{"example.com/app", "github.com/jackc/pgx/v5", false},
		{"app", "app/store", false},
		{"app_test", "app", false},
		{"app", "other/store", true},
	}
	for _, test := range cases {
		current := types.NewPackage(test.current, "current")
		imported := types.NewPackage(test.imported, "imported")
		if got := standardLibraryPackage(current, imported); got != test.standard {
			t.Fatalf(
				"standardLibraryPackage(%q, %q) = %v",
				test.current,
				test.imported,
				got,
			)
		}
	}
}
