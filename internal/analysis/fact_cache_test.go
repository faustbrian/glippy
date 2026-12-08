package analysis

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPackageFactClosureUnchangedSeesEditsAnywhereInTheClosure(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	leaf := filepath.Join(directory, "leaf.go")
	importer := filepath.Join(directory, "importer.go")
	sum := filepath.Join(directory, "go.sum")
	for _, path := range []string{leaf, importer} {
		if err := os.WriteFile(path, []byte("package p\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	stamp := func(path string) packageFactSourceStamp {
		t.Helper()
		result, err := stampPackageFactSource(path)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	metadata := packageFactMetadata{
		imports: map[string][]string{"example.com/importer": {"example.com/leaf", "C"}},
		stamps: map[string][]packageFactSourceStamp{
			"example.com/leaf": {stamp(leaf)},
			"example.com/importer": {stamp(importer), stamp(directory)},
		},
		moduleStamps: []packageFactSourceStamp{{path: sum, missing: true}},
	}
	if !metadata.closureUnchanged("example.com/importer", map[string]bool{}) {
		t.Fatal("closureUnchanged() = false before any edit")
	}
	// An edit to an import makes its importer's closure stale.
	later := time.Now().Add(time.Minute)
	if err := os.Chtimes(leaf, later, later); err != nil {
		t.Fatal(err)
	}
	if metadata.closureUnchanged("example.com/importer", map[string]bool{}) {
		t.Fatal("closureUnchanged() = true after the import changed")
	}
	metadata.stamps["example.com/leaf"] = []packageFactSourceStamp{stamp(leaf)}
	// A module file that appears during the run changes every closure.
	if err := os.WriteFile(sum, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if metadata.closureUnchanged("example.com/leaf", map[string]bool{}) {
		t.Fatal("closureUnchanged() = true after go.sum appeared")
	}
}

func TestRacyPackageFactStampMarksRecentAndFutureModifications(t *testing.T) {
	t.Parallel()

	listed := time.Now()
	for _, test := range []struct {
		modified time.Time
		missing bool
		want bool
	}{
		{modified: listed.Add(-time.Hour), want: false},
		{modified: listed.Add(-time.Second), want: true},
		{modified: listed.Add(time.Hour), want: true},
		{missing: true, want: false},
	} {
		stamp := packageFactSourceStamp{modified: test.modified, missing: test.missing}
		if got := racyPackageFactStamp(stamp, listed); got != test.want {
			t.Errorf("racyPackageFactStamp(%v, missing=%t) = %t, want %t", test.modified, test.missing, got, test.want)
		}
	}
}
