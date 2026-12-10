package analysis

import (
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

// TestRestoreSyntaxEntryRejectsEntriesThatDoNotMatchTheDirectory covers kept
// entries that no longer describe the directory's files: each makes the
// directory run its syntax rules again.
func TestRestoreSyntaxEntryRejectsEntriesThatDoNotMatchTheDirectory(t *testing.T) {
	t.Parallel()

	first, err := source.Load("/m/a/a.go", []byte("package a\n"))
	if err != nil {
		t.Fatal(err)
	}
	second, err := source.Load("/m/a/b.go", []byte("package a\n"))
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	files := []*source.File{first, second}
	if _, ok := restoreSyntaxEntry(
		[]byte(
			`{"files":[{"path":"/m/a/a.go","diagnostics":[]},{"path":"/m/a/b.go","diagnostics":[]}]}`,
		),
		files,
		registry,
		nil,
	);
		!ok {
		t.Fatal("an entry matching the directory did not restore")
	}
	for name, encoded := range
		map[string]string{
			"malformed": `{"files":`,
			"missing file": `{"files":[{"path":"/m/a/a.go","diagnostics":[]}]}`,
			"other path": `{"files":[{"path":"/m/a/a.go","diagnostics":[]},{"path":"/m/a/c.go","diagnostics":[]}]}`,
			"no diagnostics list": `{"files":[{"path":"/m/a/a.go"},{"path":"/m/a/b.go","diagnostics":[]}]}`,
			"unselected rule": `{"files":[{"path":"/m/a/a.go","diagnostics":[{"rule":"gone"}]},{"path":"/m/a/b.go","diagnostics":[]}]}`,
		} {
		if _, ok := restoreSyntaxEntry([]byte(encoded), files, registry, nil); ok {
			t.Errorf("%s: entry restored, want it rejected", name)
		}
	}
}
