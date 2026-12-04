package importgraph_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/analysistest"

	"github.com/faustbrian/glippy/internal/policy/importgraph"
)

func TestChainFindsTheShortestFirstChain(t *testing.T) {
	t.Parallel()

	graph := importgraph.NewGraph(
		map[string][]string{
			"a": {"c", "b", "b"},
			"b": {"denied/x"},
			"c": {"d", "denied/y"},
			"d": {"denied/z"},
			"cycle": {"cycle"},
		},
	)
	denied := func(path string) bool {
		return strings.HasPrefix(path, "denied/")
	}
	for _, test := range
		[]struct {
			start string
			want []string
		}{
			{"a", []string{"a", "b", "denied/x"}},
			{"c", []string{"c", "denied/y"}},
			{"denied/x", []string{"denied/x"}},
			{"cycle", nil},
			{"unknown", nil},
		} {
		chain, err := graph.Chain(test.start, denied)
		if err != nil || !slices.Equal(chain, test.want) {
			t.Fatalf("Chain(%q) = %q, %v; want %q", test.start, chain, err, test.want)
		}
	}
}

func TestLoadRunsOnceAndReturnsItsError(t *testing.T) {
	t.Parallel()

	loads := 0
	unavailable := errors.New("unavailable")
	graph := importgraph.Load(
		func() (map[string][]string, error) {
			loads++
			return nil, unavailable
		},
	)
	for range 2 {
		if _, err := graph.Chain(
			"a",
			func(string) bool {
				return true
			},
		);
			!errors.Is(err, unavailable) {
			t.Fatalf("Chain() error = %v", err)
		}
	}
	if loads != 1 {
		t.Fatalf("loads = %d, want 1", loads)
	}
}

// TestAnalyzerWalksSourceTypedImports covers the analyzer's own result under
// analysistest, which type-checks dependencies from source.
func TestAnalyzerWalksSourceTypedImports(t *testing.T) {
	t.Parallel()

	graphAnalyzer := importgraph.New()
	if graphAnalyzer.ResultType != importgraph.ResultType {
		t.Fatalf("ResultType = %v", graphAnalyzer.ResultType)
	}
	var chain []string
	checker := &analysis.Analyzer{
		Name: "checker",
		Doc: "checker reads the import graph.",
		Requires: []*analysis.Analyzer{graphAnalyzer},
		Run: func(pass *analysis.Pass) (any, error) {
			var err error
			chain, err = pass.ResultOf[graphAnalyzer].(*importgraph.Graph).Chain(
				pass.Pkg.Path(),
				func(path string) bool {
					return path == "example.com/leaf"
				},
			)
			return nil, err
		},
	}
	analysistest.Run(t, analysistest.TestData(), checker, "example.com/root")
	want := []string{"example.com/root", "example.com/middle", "example.com/leaf"}
	if !slices.Equal(chain, want) {
		t.Fatalf("chain = %q, want %q", chain, want)
	}
}
