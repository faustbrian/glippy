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

var ErrAddressed = errors.New("addressed")

var ErrResetInTests = errors.New("reset in tests")
`,
		"dep/dep_internal_test.go": `package dep

func init() { ErrResetInTests = nil }
`,
		"dep/dep_test.go": `package dep_test

import (
	"errors"
	"testing"

	"example.com/m/dep"
)

func fail(ok bool) error {
	if ok {
		return nil
	}
	return dep.ErrSentinel
}

func TestResetInTests(t *testing.T) {
	err := fail(true)
	if !errors.Is(err, dep.ErrResetInTests) {
		return
	}
	_ = err.Error() /* reset in tests */
}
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

func Addressed(ok bool) int {
	err := fail(ok)
	if !errors.Is(err, dep.ErrAddressed) {
		return 0
	}
	return len(err.Error()) /* addressed */
}

func Take(err error) bool { return errors.As(err, &dep.ErrAddressed) }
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
	// Only user as a root solves dep through the effect layer; every
	// package as a root, with tests, solves dep and its test variants in the
	// rule tier, which records dep's variables before user is solved.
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
			"return len(err.Error()) /* addressed */",
			"return len(err.Error()) /* overwritten */",
		}
		if patterns[0] == "./..." {
			want = append([]string{"_ = err.Error() /* reset in tests */"}, want...)
		}
		if !slices.Equal(reported, want) {
			t.Fatalf("%v: diagnostics on %q, want %q", patterns, reported, want)
		}
	}
}
