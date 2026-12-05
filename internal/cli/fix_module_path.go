package cli

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"golang.org/x/mod/modfile"

	"github.com/faustbrian/glippy/internal/analysis"
)

// fixModulePath returns the module path the fix engine uses to tell standard
// library imports from the module's own: the one the loaded package
// recorded, or, for a file analyzed without packages, the module path in the
// nearest go.mod above it. It returns an empty string when neither is known,
// so that no import counts as a certain standard library import.
func fixModulePath(result analysis.Result, path string) string {
	if result.ModulePath != "" {
		return result.ModulePath
	}
	if path == "" {
		return ""
	}
	directory := filepath.Dir(path)
	for {
		content, err := os.ReadFile(filepath.Join(directory, "go.mod"))
		if err == nil {
			return modfile.ModulePath(content)
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return ""
		}
		parent := filepath.Dir(directory)
		if parent == directory {
			return ""
		}
		directory = parent
	}
}
