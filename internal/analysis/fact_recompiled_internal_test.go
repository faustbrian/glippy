package analysis

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

// recompiledFixture writes a module and returns the plan's recompiled list
// for patterns, loaded with or without tests.
func recompiledFixture(
	t *testing.T,
	files map[string]string,
	tests bool,
	patterns ...string,
) []packageFactRecompiled {
	t.Helper()
	root := t.TempDir()
	files["go.mod"] = "module example.com/recompiled\n\ngo 1.26.0\n"
	for path, contents := range files {
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for index, pattern := range patterns {
		if after, ok := strings.CutPrefix(pattern, "file="); ok {
			patterns[index] = "file=" + filepath.Join(root, after)
		}
	}
	loaded, err := LoadPackages(
		context.Background(),
		PackageLoadOptions{
			Dir: root,
			Patterns: patterns,
			Requirement: rules.RequireTypes,
			Tests: tests,
			ModuleMode: ModuleReadonly,
			Env: append(os.Environ(), "CGO_ENABLED=0", "GOENV=off"),
			GOOS: runtime.GOOS,
			GOARCH: runtime.GOARCH,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := preparePackageFactPlan(loaded)
	if err != nil {
		t.Fatal(err)
	}
	return recompiledPackages(loaded.Packages, plan.roots)
}

func recompiledFor(test string, paths ...string) []packageFactRecompiled {
	result := make([]packageFactRecompiled, len(paths))
	for index, path := range paths {
		result[index] = packageFactRecompiled{
			id: "example.com/recompiled/" +
				path +
				" [example.com/recompiled/" +
				test +
				".test]",
			path: "example.com/recompiled/" + path,
			forTest: "example.com/recompiled/" + test,
		}
	}
	return result
}

// TestPackageFactPlanListsDependenciesATestRecompiles covers which
// dependencies the plan lists as recompiled for a test, and their order.
func TestPackageFactPlanListsDependenciesATestRecompiles(t *testing.T) {
	t.Parallel()

	// helper imports p and zdeep, which imports p too, so zdeep comes
	// first although it sorts last; other imports neither and is not
	// recompiled.
	withHelper := func() map[string]string {
		return map[string]string{
			"p/p.go": "package p\n",
			"p/p_internal_test.go": "package p\n\nconst Test = 1\n",
			"other/other.go": "package other\n",
			"zdeep/zdeep.go": "package zdeep\n\nimport _ \"example.com/recompiled/p\"\n",
			"helper/helper.go": "package helper\n\nimport (\n\t_ \"example.com/recompiled/p\"\n\t_ \"example.com/recompiled/zdeep\"\n)\n",
			"p/p_test.go": "package p_test\n\nimport (\n\t_ \"example.com/recompiled/helper\"\n\t_ \"example.com/recompiled/other\"\n)\n",
		}
	}
	for _, test := range
		[]struct {
			name string
			files map[string]string
			tests bool
			patterns []string
			want []packageFactRecompiled
		}{
			{
				name: "dependency order",
				files: withHelper(),
				tests: true,
				patterns: []string{"./p"},
				want: recompiledFor("p", "zdeep", "helper"),
			},
			{name: "without tests", files: withHelper(), patterns: []string{"./p"}},
			{
				// Without an internal test file the go command recompiles
				// nothing for the external test, as go vet does not.
				name: "without an internal test file",
				files: map[string]string{
					"p/p.go": "package p\n",
					"helper/helper.go": "package helper\n\nimport _ \"example.com/recompiled/p\"\n",
					"p/p_test.go": "package p_test\n\nimport _ \"example.com/recompiled/helper\"\n",
				},
				tests: true,
				patterns: []string{"./p"},
			},
			{
				// A helper both roots' tests recompile is listed once for each.
				name: "two roots",
				files: map[string]string{
					"p/p.go": "package p\n",
					"p/p_internal_test.go": "package p\n\nconst Test = 1\n",
					"p/p_test.go": "package p_test\n\nimport _ \"example.com/recompiled/helper\"\n",
					"q/q.go": "package q\n",
					"q/q_internal_test.go": "package q\n\nconst Test = 1\n",
					"q/q_test.go": "package q_test\n\nimport _ \"example.com/recompiled/helper\"\n",
					"helper/helper.go": "package helper\n\nimport (\n\t_ \"example.com/recompiled/p\"\n\t_ \"example.com/recompiled/q\"\n)\n",
				},
				tests: true,
				patterns: []string{"./p", "./q"},
				want: append(
					recompiledFor("p", "helper"),
					recompiledFor("q", "helper")...,
				),
			},
			{
				// With only the external test a root, the package under test's
				// own test variant is listed before the helper.
				name: "file pattern",
				files: withHelper(),
				tests: true,
				patterns: []string{"file=p/p_test.go"},
				want: recompiledFor("p", "p", "zdeep", "helper"),
			},
		} {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()
				got := recompiledFixture(
					t,
					test.files,
					test.tests,
					test.patterns...,
				)
				slices.SortStableFunc(
					got,
					func(a, b packageFactRecompiled) int {
						return strings.Compare(a.forTest, b.forTest)
					},
				)
				if !slices.Equal(got, test.want) {
					t.Fatalf("recompiled = %#v, want %#v", got, test.want)
				}
			},
		)
	}
}
