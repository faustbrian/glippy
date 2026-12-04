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
			"denied/x": nil,
			"denied/y": nil,
			"denied/z": nil,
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
		} {
		chain, err := graph.Chain(test.start, "denied", denied)
		if err != nil || !slices.Equal(chain, test.want) {
			t.Fatalf("Chain(%q) = %q, %v; want %q", test.start, chain, err, test.want)
		}
	}
}

func TestChainRejectsUnknownStartAndRemembersChains(t *testing.T) {
	t.Parallel()

	graph := importgraph.NewGraph(map[string][]string{"a": {"b"}, "b": nil})
	if _, err := graph.Chain(
		"unknown",
		"b",
		func(string) bool {
			return true
		},
	);
		err == nil || err.Error() != "package unknown is not in the import graph" {
		t.Fatalf("Chain(unknown) error = %v", err)
	}
	calls := 0
	isB := func(path string) bool {
		calls++
		return path == "b"
	}
	for range 2 {
		chain, err := graph.Chain("a", "b", isB)
		if err != nil || !slices.Equal(chain, []string{"a", "b"}) {
			t.Fatalf("Chain(a) = %q, %v", chain, err)
		}
		chain[0] = "changed"
	}
	if calls != 2 {
		t.Fatalf("match calls = %d, want one search", calls)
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
				"example.com/leaf",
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
