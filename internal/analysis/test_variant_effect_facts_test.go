package analysis_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rules"
)

// TestFilePatternOnExternalTestSeesTestOnlyHelpersEffects runs nilness and
// discarded-pure-result on an external test that calls helpers declared
// only in the package's export_test.go: one that never returns and one
// with no side effects. A file= query for the external test must report
// what a query for the whole directory does, cold and in a session: no
// nil dereference after the helper that exits, and the discarded result
// of the pure one and of a function of the external test that only calls
// it (DEVELOP-7642). An edit to export_test.go that makes the exiting
// helper return then reports the dereference in both runs.
func TestFilePatternOnExternalTestSeesTestOnlyHelpersEffects(t *testing.T) {
	t.Parallel()

	const (
		exported = "package dep\n\nimport \"os\"\n\n" +
			"func Fatal() { os.Exit(1) }\n\n" +
			"func Add(a, b int) int { return a + b }\n"
		exportedReturning = "package dep\n\nimport \"os\"\n\n" +
			"func Fatal() { _ = os.Args }\n\n" +
			"func Add(a, b int) int { return a + b }\n"
	)
	for _, test := range
		[]struct {
			name string
			session bool
		}{{name: "cold"}, {name: "in a session", session: true}} {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()

				root := t.TempDir()
				external := filepath.Join(root, "dep", "x_test.go")
				for name, content := range
					map[string]string{
						"go.mod": "module example.com/m\n\ngo 1.26.0\n",
						"dep/dep.go": "package dep\n\ntype T struct{ F int }\n",
						"dep/export_test.go": exported,
						"dep/x_test.go": "package dep_test\n\n" +
							"import (\n\t\"testing\"\n\n\t\"example.com/m/dep\"\n)\n\n" +
							"func TestFatal(t *testing.T) {\n" +
							"\tvar p *dep.T\n" +
							"\tif p == nil {\n\t\tdep.Fatal()\n\t}\n" +
							"\t_ = p.F\n}\n\n" +
							"func TestAdd(t *testing.T) {\n\tdep.Add(1, 2)\n}\n\n" +
							"func sum() int { return dep.Add(1, 2) }\n\n" +
							"func TestSum(t *testing.T) {\n\tsum()\n}\n",
					} {
					path := filepath.Join(root, filepath.FromSlash(name))
					if err := os.MkdirAll(filepath.Dir(path), 0o700);
						err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(path, []byte(content), 0o600);
						err != nil {
						t.Fatal(err)
					}
				}
				selected := []rules.Rule{rules.NewDiscardedPureResultRule()}
				for _, rule := range rules.DefaultRules() {
					if rule.Metadata().ID == "nilness" {
						selected = append(selected, rule)
					}
				}
				registry, err := rules.NewRegistry(selected...)
				if err != nil {
					t.Fatal(err)
				}
				run := func(
					session *analysis.PackageSession,
					pattern string,
					overlay map[string][]byte,
				) []string {
					t.Helper()
					result, err := analysis.RunPackages(
						context.Background(),
						registry,
						analysis.RunOptions{
							Presets: []rules.Preset{
								rules.PresetSuspicious,
							},
							SourceGoVersion: "go1.26",
							PackageSession: session,
						},
						analysis.PackageLoadOptions{
							Dir: root,
							Patterns: []string{pattern},
							Tests: true,
							ModuleMode: analysis.ModuleReadonly,
							Overlay: overlay,
						},
					)
					if err != nil {
						t.Fatal(err)
					}
					reported := make([]string, 0)
					for _, file := range result.Files {
						for _, diagnostic := range file.Diagnostics {
							reported = append(
								reported,
								filepath.Base(file.Path) +
									" " +
									diagnostic.Message,
							)
						}
					}
					slices.Sort(reported)
					return reported
				}
				var session *analysis.PackageSession
				if test.session {
					session = analysis.NewPackageSession()
				}
				check := func(overlay map[string][]byte, want []string) {
					t.Helper()
					if got := run(nil, "./dep", overlay);
						!slices.Equal(got, want) {
						t.Fatalf(
							"./dep diagnostics = %q, want %q",
							got,
							want,
						)
					}
					for range 2 {
						got := run(session, "file=" + external, overlay)
						if !slices.Equal(got, want) {
							t.Fatalf(
								"file= diagnostics = %q, want %q",
								got,
								want,
							)
						}
					}
				}
				check(
					nil,
					[]string{
						"x_test.go Add has no side effects and its result is discarded",
						"x_test.go sum has no side effects and its result is discarded",
						"x_test.go tautological condition: nil == nil",
					},
				)
				check(
					map[string][]byte{
						filepath.Join(
							root,
							"dep",
							"export_test.go",
						): []byte(exportedReturning),
					},
					[]string{
						"x_test.go Add has no side effects and its result is discarded",
						"x_test.go nil dereference in field selection",
						"x_test.go sum has no side effects and its result is discarded",
						"x_test.go tautological condition: nil == nil",
					},
				)
			},
		)
	}
}
