package rules_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/contracts"
	"github.com/faustbrian/glippy/internal/rules"
)

// TestNilFlowLayerModels checks that a local wrapper around a modeled
// call, whose package only the wrapper's own source imports, gets its
// declared summary whether the wrapper's package is a root or an effect
// layer (DEVELOP-7388): errors.Unwrap may return nil, so the leaf's call on
// the wrapper's result is reported both ways, and a project contract that
// declares it non-nil wins over the model both ways.
func TestNilFlowLayerModels(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	leaf := `package leaf

import "example.com/m/wrap"

func Use(err error) string {
	return wrap.Cause(err).Error() /* unwrapped */
}
`
	files := map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.26.0\n",
		"wrap/wrap.go": `package wrap

import "errors"

// Cause is not inlined, so its export data does not name errors.
//
//go:noinline
func Cause(err error) error {
	return errors.Unwrap(err)
}
`,
		"leaf/leaf.go": leaf,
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
	contractSet, err := contracts.ParseFiles(
		[]contracts.File{
			{
				Path: "contracts.toml",
				Bytes: []byte(
					"version = 1\n[[functions]]\nsymbol = \"errors.Unwrap\"\nnil-results = [{ result = 0, state = \"non-nil\" }]\n",
				),
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range
		[]struct {
			patterns []string
			contracts contracts.Set
			want []string
		}{
			{
				[]string{"./..."},
				contracts.Set{},
				[]string{"return wrap.Cause(err).Error() /* unwrapped */"},
			},
			{
				[]string{"./leaf"},
				contracts.Set{},
				[]string{"return wrap.Cause(err).Error() /* unwrapped */"},
			},
			{[]string{"./..."}, contractSet, nil},
			{[]string{"./leaf"}, contractSet, nil},
		} {
		patterns := test.patterns
		result, err := analysis.RunPackages(
			context.Background(),
			registry,
			analysis.RunOptions{
				Presets: []rules.Preset{
					rules.PresetNursery,
					rules.PresetSuspicious,
				},
			},
			analysis.PackageLoadOptions{
				Dir: root,
				Patterns: patterns,
				Contracts: test.contracts,
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		var reported []string
		for _, file := range result.Files {
			if !strings.HasSuffix(filepath.ToSlash(file.Path), "leaf/leaf.go") {
				continue
			}
			for _, diagnostic := range file.Diagnostics {
				line := strings.Count(leaf[:diagnostic.Range.Start], "\n")
				reported = append(
					reported,
					strings.TrimSpace(strings.Split(leaf, "\n")[line]),
				)
			}
		}
		if !slices.Equal(reported, test.want) {
			t.Errorf(
				"%v, %d contracts: diagnostics on %q, want %q",
				patterns,
				len(test.contracts.CanonicalBytes()),
				reported,
				test.want,
			)
		}
	}
}
