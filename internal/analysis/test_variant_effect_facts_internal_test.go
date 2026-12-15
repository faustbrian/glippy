package analysis

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

// TestFilePatternLoadsTestOnlyHelpersEffectFacts loads the effect facts of
// a file= query for an external test whose package declares helpers only
// in export_test.go. The query must record their no-return, return-state
// and purity facts as a query for the whole directory does, with and
// without a package session's root layer (DEVELOP-7642).
func TestFilePatternLoadsTestOnlyHelpersEffectFacts(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	for name, content := range
		map[string]string{
			"go.mod": "module example.com/m\n\ngo 1.26.0\n",
			"dep/dep.go": "package dep\n\ntype T struct{ F int }\n",
			"dep/export_test.go": "package dep\n\nimport (\n\t\"errors\"\n\t\"os\"\n)\n\n" +
				"func Fatal() { os.Exit(1) }\n\n" +
				"func Add(a, b int) int { return a + b }\n\n" +
				"func Lookup(ok bool) (*T, error) {\n" +
				"\tif !ok {\n\t\treturn nil, errors.New(\"missing\")\n\t}\n" +
				"\treturn &T{}, nil\n}\n",
			"dep/x_test.go": "package dep_test\n\n" +
				"import (\n\t\"testing\"\n\n\t\"example.com/m/dep\"\n)\n\n" +
				"func TestX(t *testing.T) {\n\tdep.Fatal()\n}\n",
		} {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const (
		fatal = "func example.com/m/dep.Fatal()"
		add = "func example.com/m/dep.Add(a int, b int) int"
		lookup = "func example.com/m/dep.Lookup(ok bool) (*example.com/m/dep.T, error)"
	)
	for _, pattern := range
		[]string{"./dep", "file=" + filepath.Join(root, "dep", "x_test.go")} {
		for _, rootLayer := range []bool{true, false} {
			loaded, err := LoadPackages(
				context.Background(),
				PackageLoadOptions{
					Dir: root,
					Patterns: []string{pattern},
					Tests: true,
					Requirement: rules.RequireSSA,
					LoadEffectFacts: true,
					LoadPurityFacts: true,
					ModuleMode: ModuleReadonly,
					rootEffectLayer: rootLayer,
				},
			)
			if err != nil {
				t.Fatal(err)
			}
			facts := loaded.effectFacts
			if pattern == "./dep" && !rootLayer {
				// The rule tier solves a session's roots, which include
				// the test variant here.
				continue
			}
			_, noReturn := facts.noReturns[fatal]
			_, pure := facts.pure[add]
			if !noReturn || !pure || len(facts.returns[lookup]) == 0 {
				t.Errorf(
					"%s, root layer %t: no-return %t, pure %t, return states %v; want all",
					pattern,
					rootLayer,
					noReturn,
					pure,
					facts.returns[lookup],
				)
			}
		}
	}
}
