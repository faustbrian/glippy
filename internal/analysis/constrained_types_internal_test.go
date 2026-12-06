package analysis

import (
	"os"
	"path/filepath"
	"testing"
)

func TestConstrainedTypeNamesReadsExcludedFiles(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	files := map[string]string{
		"plan9.go": "//go:build plan9\n\npackage p\n\ntype Plan9 struct{}\n\nfunc helper() {}\n\nvar value = 1\n",
		"broken.go": "//go:build plan9\n\npackage p\n\ntype Broken struct{\n",
		"plan9_test.go": "//go:build plan9\n\npackage p\n\ntype Fake struct{}\n",
		"generate.go": "//go:build ignore\n\npackage main\n\ntype Generated struct{}\n",
	}
	paths := make([]string, 0, len(files))
	for name, content := range files {
		path := filepath.Join(root, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
	}
	names := constrainedTypeNames("p", append(paths, filepath.Join(root, "missing.go")))
	if len(names) != 1 || !names["Plan9"] {
		t.Fatalf("constrainedTypeNames() = %v", names)
	}
}
