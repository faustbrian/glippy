package analysis_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rules"
)

// TestPackageSessionSolvesSummariesAfterRootGlobalWrites edits a root
// during a session so that it sets a dependency's exported variable, as
// main sets a default. Another dependency's summary that returns the
// variable must then read it as Unknown, as a cold run of the same tree
// does, so the dereference of its result no longer reports
// (DEVELOP-7387). A variable no package sets still reports through its
// summary, so the session keeps solving the summaries. The edit runs once
// on the root alone and once with a dependency edited too, which solves
// the reloaded dependencies again in the session. Restoring the root
// afterwards removes the write, and both dereferences report again.
func TestPackageSessionSolvesSummariesAfterRootGlobalWrites(t *testing.T) {
	t.Parallel()

	const (
		header = "package main\n\nimport (\n\t\"example.com/m/dep\"\n\t\"example.com/m/user\"\n)\n\n"
		user = "package user\n\nimport \"example.com/m/dep\"\n\n" +
			"func Get() *dep.T { return dep.Default }\n\n" +
			"func Other() *dep.T { return dep.Unset }\n"
		original = header +
			"var _ dep.T\n\nfunc main() {\n\t_ = user.Get().F\n\t_ = user.Other().F\n}\n"
		edited = header +
			"func main() {\n\tdep.Default = &dep.T{}\n\t_ = user.Get().F\n\t_ = user.Other().F\n}\n"
	)
	for _, test := range
		[]struct {
			name string
			user string
		}{{"root only", user}, {"root and dependency", user + "\n// Edited.\n"}} {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()

				root := t.TempDir()
				mainPath := filepath.Join(root, "cmd", "app", "main.go")
				userPath := filepath.Join(root, "user", "user.go")
				for name, content := range
					map[string]string{
						"go.mod": "module example.com/m\n\ngo 1.26.0\n",
						"dep/dep.go": "package dep\n\ntype T struct{ F int }\n\n" +
							"var Default *T\n\nvar Unset *T\n",
						"user/user.go": user,
						"cmd/app/main.go": original,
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
				registry, err := rules.NewRegistry(rules.NewNilFlowRule())
				if err != nil {
					t.Fatal(err)
				}
				run := func(
					session *analysis.PackageSession,
					overlay map[string][]byte,
				) []string {
					t.Helper()
					result, err := analysis.RunPackages(
						context.Background(),
						registry,
						analysis.RunOptions{
							Presets: []rules.Preset{
								rules.PresetNursery,
								rules.PresetSuspicious,
							},
							SourceGoVersion: "go1.26",
							PackageSession: session,
						},
						analysis.PackageLoadOptions{
							Dir: root,
							Patterns: []string{"file=" + mainPath},
							Tests: true,
							ModuleMode: analysis.ModuleReadonly,
							Overlay: overlay,
						},
					)
					if err != nil {
						t.Fatal(err)
					}
					content := string(overlay[mainPath])
					reported := make([]string, 0)
					for _, file := range result.Files {
						for _, diagnostic := range file.Diagnostics {
							line := strings.Count(
								content[:diagnostic.Range.Start],
								"\n",
							)
							reported = append(
								reported,
								strings.TrimSpace(
									strings.Split(
										content,
										"\n",
									)[line],
								),
							)
						}
					}
					slices.Sort(reported)
					return reported
				}
				session := analysis.NewPackageSession()
				before := run(
					session,
					map[string][]byte{mainPath: []byte(original)},
				)
				if want := []string{"_ = user.Get().F", "_ = user.Other().F"};
					!slices.Equal(before, want) {
					t.Fatalf(
						"before the edit, session diagnostics on %q, want %q",
						before,
						want,
					)
				}
				overlay := map[string][]byte{
					mainPath: []byte(edited),
					userPath: []byte(test.user),
				}
				after := run(session, overlay)
				if statistics := session.Statistics();
					statistics.IncrementalLoads != 1 {
					t.Fatalf(
						"session statistics = %#v, want an incremental reload",
						statistics,
					)
				}
				if want := []string{"_ = user.Other().F"};
					!slices.Equal(after, want) {
					t.Errorf(
						"after the edit, session diagnostics on %q, want %q",
						after,
						want,
					)
				}
				if cold := run(nil, overlay); !slices.Equal(after, cold) {
					t.Errorf(
						"session diagnostics on %q, cold run on %q, want equal",
						after,
						cold,
					)
				}
				// Restoring the original root removes the write, so the
				// summary may be nil again.
				restored := map[string][]byte{
					mainPath: []byte(original),
					userPath: []byte(user),
				}
				again := run(session, restored)
				if statistics := session.Statistics();
					statistics.IncrementalLoads != 2 {
					t.Fatalf(
						"session statistics = %#v, want two incremental reloads",
						statistics,
					)
				}
				if !slices.Equal(again, before) {
					t.Errorf(
						"after the restore, session diagnostics on %q, want %q",
						again,
						before,
					)
				}
				if cold := run(nil, restored); !slices.Equal(again, cold) {
					t.Errorf(
						"restored session diagnostics on %q, cold run on %q, want equal",
						again,
						cold,
					)
				}
			},
		)
	}
}
