package policyrules_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/policy/upstream/analyzers/goroutinefanout"
	"golang.org/x/tools/go/analysis/analysistest"
)

// The fan-out policy recommends a bounded spawn per item, not a fixed worker
// pool, and points at static-worker-pool for pools it cannot report itself.
func TestGoroutineFanoutRecommendsBoundedSpawnPerItem(t *testing.T) {
	t.Parallel()

	metadata, found := registry(t).Metadata("lifecycle/unbounded-goroutine-fanout")
	if !found {
		t.Fatal("lifecycle/unbounded-goroutine-fanout is not registered")
	}
	for _, want := range
		[]string{
			"Start one goroutine per item under a bound, with errgroup.Group and SetLimit or " +
				"a buffered-channel semaphore, or complete each iteration synchronously.",
			"enable static-worker-pool",
		} {
		if !strings.Contains(metadata.Documentation, want) {
			t.Fatalf("documentation = %q, want %q", metadata.Documentation, want)
		}
	}
	if strings.Contains(metadata.Documentation, "Use a fixed worker pool") {
		t.Fatalf(
			"documentation still recommends a fixed worker pool: %q",
			metadata.Documentation,
		)
	}
	if len(metadata.Examples) != 1 ||
		metadata.Examples[0].Title != "Bound a spawn per item with a semaphore" ||
		strings.Contains(metadata.Examples[0].Correct, "worker(") {
		t.Fatalf("examples = %#v", metadata.Examples)
	}

	// The documented correct example passes the analyzer and the incorrect
	// one is reported.
	root := t.TempDir()
	source := "package fanout\n\nfunc process(int) {}\n\n" +
		"func incorrect(items []int) {\n" +
		strings.ReplaceAll(
			indent(metadata.Examples[0].Incorrect),
			"go process(item)",
			"go process(item) // want `goroutine launch is repeated without a proven limit of 8`",
		) +
		"\n}\n\nfunc correct(items []int) {\n" +
		indent(metadata.Examples[0].Correct) +
		"\n}\n"
	source = strings.ReplaceAll(source, "request.Items", "items")
	directory := filepath.Join(root, "src", "fanout")
	if err := os.MkdirAll(directory, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "fanout.go"), []byte(source), 0o600);
		err != nil {
		t.Fatal(err)
	}
	analyzer, err := goroutinefanout.New(
		goroutinefanout.Options{
			Policies: []goroutinefanout.Policy{{Package: "fanout", MaxStatic: 8}},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	analysistest.Run(t, root, analyzer, "fanout")
}

func indent(code string) string {
	return "\t" + strings.ReplaceAll(code, "\n", "\n\t")
}
