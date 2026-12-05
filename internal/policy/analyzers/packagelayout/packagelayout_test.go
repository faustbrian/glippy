package packagelayout_test

import (
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"

	"github.com/faustbrian/glippy/internal/policy"
	"github.com/faustbrian/glippy/internal/policy/analyzers/packagelayout"
)

func TestAnalyzerReportsLayoutViolations(t *testing.T) {
	t.Parallel()

	analyzer, err := packagelayout.New(
		[]policy.PackageLayoutPolicy{
			{
				Pattern: "example.com/app/{package}",
				RequiredFiles: []string{"{package}.go"},
				OptionalFiles: []string{"doc.go"},
				RequiredSubpackages: []string{"cache"},
				Subpackages: []string{"model", "stor*", "{package}api"},
				Closed: true,
				Contents: []policy.PackageLayoutContentPolicy{
					{
						Files: "{package}.go",
						Require: []string{"// Package {package}"},
						Deny: []string{
							"fmt.Println",
							"panic(",
							"legacy_{package}",
						},
					},
				},
			},
			{
				Pattern: "example.com/app/{package}",
				RequiredSubpackages: []string{
					"model",
					"{package}api",
					"ext*",
					"storage",
				},
			},
			{
				Pattern: "example.com/tree/...",
				Contents: []policy.PackageLayoutContentPolicy{
					{Files: "*.go", Deny: []string{"TODO" + "-tree"}},
				},
			},
			{
				Pattern: "example.com/open/*",
				Contents: []policy.PackageLayoutContentPolicy{
					{Files: "*.go", Require: []string{"SPDX" + "-License"}},
				},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	analysistest.Run(
		t,
		analysistest.TestData(),
		analyzer,
		"example.com/app/users",
		"example.com/app/users/model",
		"example.com/app/users/cache",
		"example.com/app/orders",
		"example.com/plain",
		"example.com/open/billing",
		"toplevel",
		"example.com/app/users/extra/helpers",
		"example.com/app/users/model/sub",
		"example.com/app/users/usersapi",
		"example.com/tree/a/b",
	)
}

// TestAnalyzerReportsForDirectoriesWithoutGoFiles covers a matching
// directory that holds no Go file: the package reached through its first
// subdirectories reports for it once, a later subdirectory does not, a
// matching package with Go files still reports itself alone, and a first
// subdirectory that leads to no package, such as one holding only a README,
// is passed over for the next one.
func TestAnalyzerReportsForDirectoriesWithoutGoFiles(t *testing.T) {
	t.Parallel()

	analyzer, err := packagelayout.New(
		[]policy.PackageLayoutPolicy{
			{
				Pattern: "example.com/ctx/{package}",
				RequiredSubpackages: []string{"domain", "application"},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	analysistest.Run(
		t,
		analysistest.TestData(),
		analyzer,
		"example.com/ctx/orders/adapter/http",
		"example.com/ctx/orders/application",
		"example.com/ctx/billing",
		"example.com/ctx/billing/domain",
		"example.com/ctx/empty/zzz",
	)
}

func TestAnalyzerWithoutPolicyReportsNothing(t *testing.T) {
	t.Parallel()

	analyzer, err := packagelayout.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	analysistest.Run(t, analysistest.TestData(), analyzer, "example.com/plain")
}

func TestNewRejectsInvalidPolicy(t *testing.T) {
	t.Parallel()

	tooMany := make([]string, 1025)
	for index := range tooMany {
		tooMany[index] = "a.go"
	}
	tooManyContents := make([]policy.PackageLayoutContentPolicy, 1025)
	for _, test := range
		[]struct {
			layout policy.PackageLayoutPolicy
			want string
		}{
			{
				policy.PackageLayoutPolicy{
					Pattern: "a/b*",
					RequiredFiles: []string{"a.go"},
				},
				`pattern "a/b*": package pattern segments`,
			},
			{
				policy.PackageLayoutPolicy{Pattern: "a"},
				"layout has no enforceable policy",
			},
			{
				policy.PackageLayoutPolicy{
					Pattern: "a",
					RequiredFiles: []string{"a.go"},
					OptionalFiles: []string{"b.go"},
				},
				"optional-files and subpackages only apply to a closed layout",
			},
			{
				policy.PackageLayoutPolicy{
					Pattern: "a",
					RequiredFiles: []string{"a.go"},
					Subpackages: []string{"b"},
				},
				"only apply to a closed layout",
			},
			{
				policy.PackageLayoutPolicy{
					Pattern: "a",
					RequiredFiles: []string{""},
				},
				`required-files "": must be a non-empty name without a slash`,
			},
			{
				policy.PackageLayoutPolicy{
					Pattern: "a",
					RequiredFiles: []string{"README.md"},
				},
				`required-files "README.md": must end in .go`,
			},
			{
				policy.PackageLayoutPolicy{
					Pattern: "a",
					Closed: true,
					OptionalFiles: []string{"*"},
				},
				`optional-files "*": must end in .go`,
			},
			{
				policy.PackageLayoutPolicy{
					Pattern: "a",
					Contents: []policy.PackageLayoutContentPolicy{
						{Files: "*.md", Deny: []string{"x"}},
					},
				},
				`files "*.md": must end in .go`,
			},
			{
				policy.PackageLayoutPolicy{
					Pattern: "a/...",
					RequiredFiles: []string{"a.go"},
				},
				"a /... pattern takes only contents",
			},
			{
				policy.PackageLayoutPolicy{Pattern: "a/...", Closed: true},
				"a /... pattern takes only contents",
			},
			{
				policy.PackageLayoutPolicy{
					Pattern: "a/...",
					RequiredSubpackages: []string{"model"},
				},
				"required-subpackages, and closed apply to one package level",
			},
			{
				policy.PackageLayoutPolicy{
					Pattern: "a",
					RequiredSubpackages: []string{"model/sub"},
				},
				`required-subpackages "model/sub": must be a non-empty name without a slash`,
			},
			{
				policy.PackageLayoutPolicy{
					Pattern: "a",
					RequiredSubpackages: []string{"{package}"},
				},
				`required-subpackages "{package}": names {package}, which the layout pattern does not capture`,
			},
			{
				policy.PackageLayoutPolicy{
					Pattern: "a",
					RequiredSubpackages: []string{".cache"},
				},
				`required-subpackages ".cache": can never match`,
			},
			{
				policy.PackageLayoutPolicy{
					Pattern: "a",
					RequiredSubpackages: []string{"_internal"},
				},
				`required-subpackages "_internal": can never match`,
			},
			{
				policy.PackageLayoutPolicy{
					Pattern: "a",
					RequiredSubpackages: []string{"testdata"},
				},
				`required-subpackages "testdata": can never match`,
			},
			{
				policy.PackageLayoutPolicy{
					Pattern: "a",
					RequiredSubpackages: tooMany,
				},
				"required-subpackages accepts at most 1024 entries",
			},
			{
				policy.PackageLayoutPolicy{
					Pattern: "a",
					Contents: []policy.PackageLayoutContentPolicy{
						{Files: "*.go", Deny: []string{"x{package}"}},
					},
				},
				`text "x{package}" names {package}, which the layout pattern does not capture`,
			},
			{
				policy.PackageLayoutPolicy{
					Pattern: "a",
					RequiredFiles: []string{"b/c.go"},
				},
				"without a slash",
			},
			{
				policy.PackageLayoutPolicy{
					Pattern: "a",
					RequiredFiles: []string{"{package}.go"},
				},
				"names {package}, which the layout pattern does not capture",
			},
			{
				policy.PackageLayoutPolicy{
					Pattern: "a",
					RequiredFiles: []string{"[.go"},
				},
				`required-files "[.go": is not a valid path.Match pattern`,
			},
			{
				policy.PackageLayoutPolicy{
					Pattern: "a",
					Closed: true,
					OptionalFiles: tooMany,
				},
				"optional-files accepts at most 1024 entries",
			},
			{
				policy.PackageLayoutPolicy{
					Pattern: "a",
					Closed: true,
					Subpackages: []string{"["},
				},
				`subpackages "["`,
			},
			{
				policy.PackageLayoutPolicy{Pattern: "a", Contents: tooManyContents},
				"contents accepts at most 1024 entries",
			},
			{
				policy.PackageLayoutPolicy{
					Pattern: "a",
					Contents: []policy.PackageLayoutContentPolicy{
						{Files: "", Require: []string{"x"}},
					},
				},
				`contents entry 0: files "": must be a non-empty name`,
			},
			{
				policy.PackageLayoutPolicy{
					Pattern: "a",
					Contents: []policy.PackageLayoutContentPolicy{
						{Files: "*.go"},
					},
				},
				"contents entry needs require or deny text",
			},
			{
				policy.PackageLayoutPolicy{
					Pattern: "a",
					Contents: []policy.PackageLayoutContentPolicy{
						{Files: "*.go", Deny: tooMany},
					},
				},
				"require and deny accept at most 1024 entries",
			},
			{
				policy.PackageLayoutPolicy{
					Pattern: "a",
					Contents: []policy.PackageLayoutContentPolicy{
						{Files: "*.go", Require: []string{"x", ""}},
					},
				},
				"require and deny text must not be empty",
			},
		} {
		_, err := packagelayout.New(
			[]policy.PackageLayoutPolicy{{Pattern: "ok", Closed: true}, test.layout},
		)
		if err == nil ||
			!strings.HasPrefix(err.Error(), "package-layouts entry 1: ") ||
			!strings.Contains(err.Error(), test.want) {
			t.Fatalf("New(%#v) error = %v, want %q", test.layout, err, test.want)
		}
	}
	if _, err := packagelayout.New(make([]policy.PackageLayoutPolicy, 1025));
		err == nil || err.Error() != "package-layouts accepts at most 1024 entries" {
		t.Fatalf("New(1025 entries) error = %v", err)
	}
}

func TestRuleMetadataIsValid(t *testing.T) {
	t.Parallel()

	if err := packagelayout.Rule.Validate(); err != nil {
		t.Fatal(err)
	}
}
