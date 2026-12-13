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

// TestNilFlowTestElementWritesStayInTests checks that a _test.go file
// storing nil into a production collection variable's elements changes
// only what the test variant reads (DEVELOP-7378): production code of the
// package and a non-test importer read the ordinary package, where the
// elements are not nil, while the test that runs after the store is
// reported.
func TestNilFlowTestElementWritesStayInTests(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	files := map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.26.0\n",
		"dep/dep.go": `package dep

type T struct{ F int }

var Items = []*T{{}}

func First() int { return Items[0].F }
`,
		"dep/dep_internal_test.go": `package dep

import "testing"

func init() { Items[0] = nil }

func TestFirst(t *testing.T) {
	_ = Items[0].F /* test */
}
`,
		"user/user.go": `package user

import "example.com/m/dep"

func Use() int { return dep.First() + dep.Items[0].F }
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
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{rules.PresetNursery, rules.PresetSuspicious},
		},
		analysis.PackageLoadOptions{Dir: root, Patterns: []string{"./..."}, Tests: true},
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
	want := []string{"_ = Items[0].F /* test */"}
	if !slices.Equal(reported, want) {
		t.Fatalf("diagnostics on %q, want %q", reported, want)
	}
}
