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

// TestNilFlowSentinelBesides checks a project contract that declares a
// result non-nil beside a sentinel error (DEVELOP-7123), on a function
// whose returns alone do not show it: a caller that
// continues past `errors.Is(err, ErrRejected)` reads the result without a
// finding, in the declaring package and in another, while one that
// continues past any other error is reported.
func TestNilFlowSentinelBesides(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	state := `package state

import "errors"

var ErrRejected = errors.New("rejected")

var ErrCorrupt = errors.New("corrupt")

type State struct{ N int }

func corrupt() error {
	return ErrCorrupt
}

func Mutate(current *State, cost int) (*State, error) {
	if current == nil {
		return nil, corrupt()
	}
	if cost > current.N {
		return current, ErrRejected
	}
	current.N -= cost
	return current, nil
}

func Take(current *State) (*State, error) {
	if current == nil {
		return nil, ErrCorrupt
	}
	if current.N == 0 {
		return current, ErrRejected
	}
	return current, nil
}

func Peek(current *State) (*State, error) {
	if current == nil {
		return nil, ErrCorrupt
	}
	if current.N == 0 {
		return current, ErrRejected
	}
	return current, nil
}

func Spend(current *State, cost int) (int, error) {
	next, err := Mutate(current, cost)
	if err != nil {
		if !errors.Is(err, ErrRejected) {
			return 0, err
		}
	}
	return next.N, nil
}
`
	user := `package user

import (
	"errors"

	"example.com/m/state"
)

func Remaining(current *state.State) int {
	next, err := state.Mutate(current, 1)
	if err != nil && !errors.Is(err, state.ErrRejected) {
		return 0
	}
	return next.N
}

func Taken(current *state.State) int {
	next, err := state.Take(current)
	if err != nil && !errors.Is(err, state.ErrRejected) {
		return 0
	}
	return next.N
}

func Peeked(current *state.State) int {
	next, err := state.Peek(current)
	if err != nil && !errors.Is(err, state.ErrRejected) {
		return 0
	}
	return next.N
}

func CarelessPeek(current *state.State) int {
	next, err := state.Peek(current)
	if err != nil && !errors.Is(err, state.ErrCorrupt) {
		return 0
	}
	return next.N /* careless peek */
}

func Careless(current *state.State) int {
	next, err := state.Mutate(current, 1)
	if err != nil && !errors.Is(err, state.ErrCorrupt) {
		return 0
	}
	return next.N /* careless */
}
`
	files := map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.26.0\n",
		"state/state.go": state,
		"user/user.go": user,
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
	contractSet, err := contracts.ParseFiles(
		[]contracts.File{
			{
				Path: "contracts.toml",
				Bytes: []byte(
					`version = 1

[[functions]]
symbol = "example.com/m/state.Mutate"
non-nil-beside = [{ result = 0, error = 1, sentinel = "example.com/m/state.ErrRejected" }]

[[functions]]
symbol = "example.com/m/state.Take"
non-nil-beside = [{ result = 0, error = 1, sentinel = "example.com/m/state.ErrRejected" }]
`,
				),
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(rules.NewNilFlowRule())
	if err != nil {
		t.Fatal(err)
	}
	for _, patterns := range [][]string{{"./..."}, {"./user"}} {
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
				Contracts: contractSet,
			},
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
			"return next.N /* careless */",
			"return next.N /* careless peek */",
		}
		if !slices.Equal(reported, want) {
			t.Errorf("%v: diagnostics on %q, want %q", patterns, reported, want)
		}
	}
}
