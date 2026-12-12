package rules_test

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

// TestNilFlowReadsDependencyNilGlobals checks that another package's
// exported variable that may be nil after its package's initialization
// carries that state into a dependent package (DEVELOP-7150): a variable
// its package never sets, or sets to nil in initialization, reports where a
// dependent dereferences it, while one set outside initialization, as by a
// setter or main, stays Unknown and does not.
func TestNilFlowReadsDependencyNilGlobals(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	files := map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.26.0\n",
		"dep/dep.go": `package dep

type T struct{ F int }

var Unset *T

var InitNil *T = nil

var Configured *T

func Configure() { Configured = &T{} }

var Ready = &T{}
`,
		"user/user.go": `package user

import "example.com/m/dep"

func Use() int {
	return dep.Unset.F /* unset */ +
		dep.InitNil.F /* init nil */ +
		dep.Configured.F +
		dep.Ready.F
}
`,
	}
	for name, content := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	registry, err := rules.NewRegistry(rules.NewNilFlowRule())
	if err != nil {
		t.Fatal(err)
	}
	for _, patterns := range [][]string{{"./user"}, {"./..."}} {
		result, err := analysis.RunPackages(
			context.Background(),
			registry,
			analysis.RunOptions{
				Presets: []rules.Preset{
					rules.PresetNursery,
					rules.PresetSuspicious,
				},
			},
			analysis.PackageLoadOptions{Dir: root, Patterns: patterns, Tests: true},
		)
		if err != nil {
			t.Fatal(err)
		}
		var reported []string
		for _, file := range result.Files {
			source := files[strings.TrimPrefix(
				filepath.ToSlash(file.Path),
				filepath.ToSlash(root) + "/",
			)]
			for _, diagnostic := range file.Diagnostics {
				line := strings.Count(source[:diagnostic.Range.Start], "\n")
				reported = append(
					reported,
					strings.TrimSpace(strings.Split(source, "\n")[line]),
				)
			}
		}
		slices.Sort(reported)
		want := []string{
			"dep.InitNil.F /* init nil */ +",
			"return dep.Unset.F /* unset */ +",
		}
		if !slices.Equal(reported, want) {
			t.Fatalf("%v: diagnostics on %q, want %q", patterns, reported, want)
		}
	}
}
