package rules_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rules"
)

// TestNilnessIgnoresModeledNoReturn pins divergence N16 on the real zap
// import path: the zap model's Fatal never returns, which nil-flow honors,
// but nilness reads only the no-return effects of project contracts and
// code, so it still reports a dereference of a value proven nil after it.
// DEVELOP-7069 closes the gap; this test then flips.
func TestNilnessIgnoresModeledNoReturn(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	stub, err := os.ReadFile(
		filepath.Join("..", "nilability", "models", "testdata", "stubs", "zap", "zap.go"),
	)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"go.mod": "module example.com/app\n\ngo 1.26.0\n\nrequire go.uber.org/zap v1.27.0\n\nreplace go.uber.org/zap => ./zap\n",
		"zap/go.mod": "module go.uber.org/zap\n\ngo 1.26.0\n",
		"zap/zap.go": string(stub),
		"app.go": `package app

import "go.uber.org/zap"

func use(logger *zap.Logger) int {
	var nilable *int
	logger.Fatal("stop")
	return *nilable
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
	ruleset := []rules.Rule{rules.NewNilFlowRule()}
	for _, rule := range rules.DefaultRules() {
		if rule.Metadata().ID == "nilness" {
			ruleset = append(ruleset, rule)
		}
	}
	registry, err := rules.NewRegistry(ruleset...)
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{rules.PresetNursery, rules.PresetSuspicious},
		},
		analysis.PackageLoadOptions{Dir: root, Patterns: []string{"."}},
	)
	if err != nil {
		t.Fatal(err)
	}
	var reported []string
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			reported = append(reported, diagnostic.RuleID)
		}
	}
	if !slices.Equal(reported, []string{"nilness"}) {
		t.Fatalf("diagnostics from %v, want only nilness after the modeled Fatal", reported)
	}
}
