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
// exported error sentinel counts as non-nil through its facts: a method
// that returns it for a nil receiver proves the receiver non-nil when its
// error is nil, so a caller that checks the error demands nothing, unless
// this package writes the sentinel or takes its address. A test file of the
// sentinel's package that resets it changes only what that package's test
// variant exports to its external test package, not what production code
// or a non-test importer reads (DEVELOP-7174).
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

type D struct{ f int }

func (d *D) check() error {
	if d == nil {
		return ErrResetInTests
	}
	return nil
}

func load(d *D) int {
	if err := d.check(); err != nil {
		return 0
	}
	return d.f
}

// Run reads the sentinel the tests reset in production code, which sees
// the ordinary package's state, where it is non-nil.
func Run() int { return load(nil) }
`,
		"dep/dep_internal_test.go": `package dep

func init() { ErrResetInTests = nil }
`,
		"dep/dep_test.go": `package dep_test

import (
	"testing"

	"example.com/m/dep"
)

type R struct{ f int }

func (r *R) check() error {
	if r == nil {
		return dep.ErrResetInTests
	}
	return nil
}

func use(r *R) int {
	if err := r.check(); err != nil {
		return 0
	}
	return r.f
}

func TestResetInTests(t *testing.T) {
	_ = use(nil) /* reset in tests */
}

// An external test's write into the sentinel runs only in the test binary.
func TestWriteInTests(t *testing.T) {
	dep.ErrResetInTests = nil
}
`,
		"user/user_internal_test.go": `package user

import "example.com/m/dep"

// A test of user that writes another package's sentinel runs only in
// user's test binary, so production code keeps trusting it.
func init() { dep.ErrSentinel = nil }
`,
		"user/user.go": `package user

import (
	"errors"

	"example.com/m/dep"
)

type R struct{ f int }

func (r *R) trusted() error {
	if r == nil {
		return dep.ErrSentinel
	}
	return nil
}

func (r *R) overwritten() error {
	if r == nil {
		return dep.ErrOverwritten
	}
	return nil
}

func (r *R) resetInTests() error {
	if r == nil {
		return dep.ErrResetInTests
	}
	return nil
}

func resetInTests(r *R) int {
	if err := r.resetInTests(); err != nil {
		return 0
	}
	return r.f
}

func (r *R) addressed() error {
	if r == nil {
		return dep.ErrAddressed
	}
	return nil
}

func trusted(r *R) int {
	if err := r.trusted(); err != nil {
		return 0
	}
	return r.f
}

func overwritten(r *R) int {
	if err := r.overwritten(); err != nil {
		return 0
	}
	return r.f
}

func addressed(r *R) int {
	if err := r.addressed(); err != nil {
		return 0
	}
	return r.f
}

func Use() int {
	return trusted(nil) +
		resetInTests(nil) +
		overwritten(nil) /* overwritten */ +
		addressed(nil) /* addressed */
}

func Reset() { dep.ErrOverwritten = nil }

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
			"addressed(nil) /* addressed */",
			"overwritten(nil) /* overwritten */ +",
		}
		if patterns[0] == "./..." {
			want = append([]string{"_ = use(nil) /* reset in tests */"}, want...)
		}
		if !slices.Equal(reported, want) {
			t.Fatalf("%v: diagnostics on %q, want %q", patterns, reported, want)
		}
	}
}
