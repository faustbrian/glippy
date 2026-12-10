package analysis

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestExportFileDigestTrustsOnlyBuildCacheNames covers export data: a file
// named like a build cache output is identified by its name, which is a
// digest of its contents, and any other file is read.
func TestExportFileDigestTrustsOnlyBuildCacheNames(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	name := "ab" + strings.Repeat("0", 62) + "-d"
	cached := filepath.Join(root, "ab", name)
	// The output is never read, so it need not exist.
	first, err := exportFileDigest(cached)
	if err != nil {
		t.Fatal(err)
	}
	other, err := exportFileDigest(
		filepath.Join(root, "ab", "ab" + strings.Repeat("1", 62) + "-d"),
	)
	if err != nil || other == first {
		t.Fatalf("another cache output = %v, %v; want a different digest", other, err)
	}
	for _, path := range
		[]string{
			filepath.Join(root, "cd", name),
			filepath.Join(root, "ab", "ab" + strings.Repeat("0", 61) + "-d"),
			filepath.Join(root, "export.a"),
		} {
		if _, err := exportFileDigest(path); err == nil {
			t.Errorf(
				"exportFileDigest(%s) trusted the name of a file that is not a cache output",
				path,
			)
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("export"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := exportFileDigest(path); err != nil {
			t.Errorf("exportFileDigest(%s) did not read the file: %v", path, err)
		}
	}
	if _, err := exportFileDigest("ab/" + name); err == nil {
		t.Error("exportFileDigest trusted a relative path")
	}
}
