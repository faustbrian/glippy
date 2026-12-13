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

// An editor reload re-checks the package with a new file set while the
// imported enum package stays retained from the first load, so the
// members' declaration lines must still resolve against the file set
// that holds the imported package's files, or the missing members are
// listed in another order than a CLI run lists them (DEVELOP-7418).
func TestPackageSessionReloadOrdersImportedEnumMembersAsTheCLI(t *testing.T) {
	t.Parallel()

	use := "package use\n\nimport \"example.com/enumsession/color\"\n\nfunc Name(c color.Color) string {\n\tswitch c {\n\tcase color.Black:\n\t\treturn \"black\"\n\t}\n\treturn \"\"\n}\n\nvar names = map[color.Color]string{color.Black: \"black\"}\n"
	// The members are declared out of value order. Resolved against the
	// reloaded file set, a short enum file's positions land in the
	// edited file, where Blue and Green share a line, and a long one's
	// fall past it, where every member has no line. An enum the package
	// reaches only through another package is retained the same way.
	cases := map[string]map[string]string{
		"positions inside the reloaded file": {
			"color/color.go": enumSessionColor,
			"use/use.go": use,
		},
		"positions past the reloaded file": {
			"color/color.go": "// " +
				strings.Repeat("padding ", 200) +
				"\n" +
				enumSessionColor,
			"use/use.go": use,
		},
		"enum reached through another package": {
			"color/color.go": enumSessionColor,
			"mid/mid.go": "package mid\n\nimport \"example.com/enumsession/color\"\n\nconst Black = color.Black\n\nfunc Get() color.Color { return 0 }\n",
			"use/use.go": "package use\n\nimport \"example.com/enumsession/mid\"\n\nfunc Name() string {\n\tswitch mid.Get() {\n\tcase mid.Black:\n\t\treturn \"black\"\n\t}\n\treturn \"\"\n}\n",
		},
	}
	for name, files := range cases {
		t.Run(
			name,
			func(t *testing.T) {
				t.Parallel()
				cli, reloaded := enumSessionMessages(t, files)
				if len(cli) == 0 {
					t.Fatal("CLI run reported no missing members")
				}
				for _, message := range cli {
					if !strings.HasSuffix(
						message,
						": color.Red, color.Blue, color.Green",
					) {
						t.Fatalf(
							"CLI message %q does not list the members in declaration order",
							message,
						)
					}
				}
				if !slices.Equal(reloaded, cli) {
					t.Fatalf(
						"reloaded diagnostics = %q, want the CLI's %q",
						reloaded,
						cli,
					)
				}
			},
		)
	}
}

const enumSessionColor = "package color\n\ntype Color int\n\nconst (\n\tRed Color = 3\n\tBlue Color = 2\n\tGreen Color = 1\n\tBlack Color = 0\n)\n"

// enumSessionMessages returns the diagnostics of a CLI run of the edited
// use package of a module with the given files, and those of an editor
// session that loaded the package before the edit and reloads it.
func enumSessionMessages(t *testing.T, files map[string]string) ([]string, []string) {
	t.Helper()
	root := t.TempDir()
	use := filepath.Join(root, "use", "use.go")
	files["go.mod"] = "module example.com/enumsession\n\ngo 1.26.0\n"
	for name, content := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	registry, err := rules.NewRegistry(
		rules.NewMissingEnumSwitchCaseRule(),
		rules.NewMissingEnumMapKeyRule(),
	)
	if err != nil {
		t.Fatal(err)
	}
	run := func(session *analysis.PackageSession, content string) []string {
		t.Helper()
		result, err := analysis.RunPackages(
			context.Background(),
			registry,
			analysis.RunOptions{
				Presets: []rules.Preset{},
				Overrides: map[string]rules.Severity{
					"missing-enum-switch-case": rules.SeverityWarn,
					"missing-enum-map-key": rules.SeverityWarn,
				},
				SourceGoVersion: "go1.26",
				PackageSession: session,
			},
			analysis.PackageLoadOptions{
				Dir: root,
				Patterns: []string{"file=" + use},
				ModuleMode: analysis.ModuleReadonly,
				Overlay: map[string][]byte{use: []byte(content)},
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		messages := make([]string, 0)
		for _, file := range result.Files {
			for _, diagnostic := range file.Diagnostics {
				messages = append(messages, diagnostic.Message)
			}
		}
		slices.Sort(messages)
		return messages
	}
	original := files["use/use.go"]
	edited := strings.Replace(original, "package use\n", "package use\n\n// Edited.\n", 1)
	cli := run(nil, edited)
	session := analysis.NewPackageSession()
	run(session, original)
	reloaded := run(session, edited)
	if statistics := session.Statistics(); statistics.IncrementalLoads != 1 {
		t.Fatalf("session statistics = %#v, want one incremental reload", statistics)
	}
	return cli, reloaded
}
