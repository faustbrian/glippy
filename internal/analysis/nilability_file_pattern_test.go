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

// TestFilePatternOnExternalTestSeesTheTestVariantsSummaries runs nil-flow
// on an external test whose package may also have in-package test files,
// so the external test imports the package's test variant. A file= query
// for the external test must report the dereference of a summary's
// possibly nil result just as a query for the whole directory does, cold
// and in a session, whether the function is declared in a non-test file
// or only in export_test.go (DEVELOP-7601). An edit that makes the
// summary non-nil, to the non-test file or only to the in-package test
// file, then clears the finding, in the session as in a cold run.
func TestFilePatternOnExternalTestSeesTheTestVariantsSummaries(t *testing.T) {
	t.Parallel()

	const (
		dep = "package dep\n\ntype T struct{ F int }\n\n" +
			"var Default *T\n\nfunc Get() *T { return Default }\n"
		depNonNil = "package dep\n\ntype T struct{ F int }\n\n" +
			"var Default *T\n\nfunc Get() *T { return &T{} }\n"
		exported = "package dep\n\nfunc GetForTest() *T { return Default }\n"
		exportedNonNil = "package dep\n\nfunc GetForTest() *T { return &T{} }\n"
	)
	for _, test := range
		[]struct {
			name string
			// inPackage is the in-package test file's name and contents,
			// or empty for none.
			inPackage, inPackageText string
			call string
			session bool
			// edited is the file the edit changes and its new contents.
			edited, editedText string
		}{
			{
				name: "without in-package test",
				call: "dep.Get()",
				edited: "dep.go",
				editedText: depNonNil,
			},
			{
				name: "with in-package test",
				inPackage: "internal_test.go",
				inPackageText: "package dep\n",
				call: "dep.Get()",
				edited: "dep.go",
				editedText: depNonNil,
			},
			{
				name: "with in-package test in a session",
				inPackage: "internal_test.go",
				inPackageText: "package dep\n",
				call: "dep.Get()",
				session: true,
				edited: "dep.go",
				editedText: depNonNil,
			},
			{
				name: "declared in export_test.go",
				inPackage: "export_test.go",
				inPackageText: exported,
				call: "dep.GetForTest()",
				edited: "export_test.go",
				editedText: exportedNonNil,
			},
			{
				name: "declared in export_test.go in a session",
				inPackage: "export_test.go",
				inPackageText: exported,
				call: "dep.GetForTest()",
				session: true,
				edited: "export_test.go",
				editedText: exportedNonNil,
			},
		} {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()

				root := t.TempDir()
				external := filepath.Join(root, "dep", "x_test.go")
				files := map[string]string{
					"go.mod": "module example.com/m\n\ngo 1.26.0\n",
					"dep/dep.go": dep,
					"dep/x_test.go": "package dep_test\n\n" +
						"import (\n\t\"testing\"\n\n\t\"example.com/m/dep\"\n)\n\n" +
						"func TestX(t *testing.T) {\n\t_ = " +
						test.call +
						".F\n}\n",
				}
				if test.inPackage != "" {
					files["dep/" + test.inPackage] = test.inPackageText
				}
				for name, content := range files {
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
				registry, err := rules.NewRegistry(rules.NewNilFlowRule())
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
								rules.PresetNursery,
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
									diagnostic.RuleID,
							)
						}
					}
					slices.Sort(reported)
					return reported
				}
				want := []string{"x_test.go nil-flow"}
				if got := run(nil, "./dep", nil); !slices.Equal(got, want) {
					t.Fatalf("./dep diagnostics = %q, want %q", got, want)
				}
				var session *analysis.PackageSession
				if test.session {
					session = analysis.NewPackageSession()
				}
				for range 2 {
					got := run(session, "file=" + external, nil)
					if !slices.Equal(got, want) {
						t.Fatalf(
							"file= diagnostics = %q, want %q",
							got,
							want,
						)
					}
				}
				edited := map[string][]byte{
					filepath.Join(
						root,
						"dep",
						test.edited,
					): []byte(test.editedText),
				}
				if got := run(nil, "./dep", edited); len(got) != 0 {
					t.Fatalf(
						"./dep diagnostics after the edit = %q, want none",
						got,
					)
				}
				if got := run(nil, "file=" + external, edited); len(got) != 0 {
					t.Fatalf(
						"cold file= diagnostics after the edit = %q, want none",
						got,
					)
				}
				if got := run(session, "file=" + external, edited); len(got) != 0 {
					t.Fatalf(
						"file= diagnostics after the edit = %q, want none",
						got,
					)
				}
			},
		)
	}
}
