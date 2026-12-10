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

// TestNilFlowTrustsDependencySentinels checks that another package's
// exported error sentinel counts as non-nil through its facts, so a true
// errors.Is against it proves the error non-nil, unless this package
// writes the sentinel.
func TestNilFlowTrustsDependencySentinels(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	files := map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.26.0\n",
		"dep/dep.go": `package dep

import "errors"

var ErrSentinel = errors.New("sentinel")

var ErrOverwritten = errors.New("overwritten")
`,
		"user/user.go": `package user

import (
	"errors"

	"example.com/m/dep"
)

func fail(ok bool) error {
	if ok {
		return nil
	}
	return dep.ErrSentinel
}

func Trusted(ok bool) int {
	err := fail(ok)
	if !errors.Is(err, dep.ErrSentinel) {
		return 0
	}
	return len(err.Error()) /* trusted */
}

func Overwritten(ok bool) int {
	err := fail(ok)
	if !errors.Is(err, dep.ErrOverwritten) {
		return 0
	}
	return len(err.Error()) /* overwritten */
}

func Reset() { dep.ErrOverwritten = nil }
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
		analysis.PackageLoadOptions{Dir: root, Patterns: []string{"./user"}},
	)
	if err != nil {
		t.Fatal(err)
	}
	var reported []string
	source := files["user/user.go"]
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			line := strings.Count(source[:diagnostic.Range.Start], "\n")
			reported = append(
				reported,
				strings.TrimSpace(strings.Split(source, "\n")[line]),
			)
		}
	}
	want := []string{"return len(err.Error()) /* overwritten */"}
	if !slices.Equal(reported, want) {
		t.Fatalf("diagnostics on %q, want %q", reported, want)
	}
}
