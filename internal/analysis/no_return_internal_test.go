package analysis

import (
	"context"
	"go/types"
	"os"
	"path/filepath"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

// TestNoReturnAnswersDoNotDependOnWhatIsAskedFirst checks that a call
// cycle resolves the same whichever function is asked about first. T
// exits, Y calls X and then T, and X calls Y: none of them returns.
func TestNoReturnAnswersDoNotDependOnWhatIsAskedFirst(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	for path, contents := range
		map[string]string{
			"go.mod": "module example.com/m\n\ngo 1.26.0\n",
			"b/b.go": "package b\n\nimport \"os\"\n\nfunc T() { Y(); os.Exit(1) }\n\nfunc Y() { X(); T() }\n\nfunc X() { Y(); println(\"after\") }\n",
		} {
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	loaded, err := LoadPackages(
		context.Background(),
		PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			Requirement: rules.RequireControlFlow,
			Env: append(os.Environ(), "CGO_ENABLED=0", "GOENV=off"),
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	scope := loaded.Packages[0].Types.Scope()
	function := func(name string) *types.Func {
		return scope.Lookup(name).(*types.Func)
	}
	for _, first := range []string{"T", "Y", "X"} {
		analysis := newNoReturnAnalysis(context.Background(), loaded.Packages, nil)
		analysis.noReturn(function(first))
		for _, name := range []string{"T", "Y", "X"} {
			if !analysis.noReturn(function(name)) {
				t.Errorf("asking about %s first, %s returns", first, name)
			}
		}
	}
}
