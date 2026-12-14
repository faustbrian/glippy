package analysis

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
	"golang.org/x/tools/go/packages"
)

// TestPackageSessionEntryCountsSharedVariantImportsOnce retains a package
// with an in-package and an external test, whose variants import the same
// packages. The entry accounts each retained package once, as the roots
// and the distinct package IDs their imports reach, so counting every
// variant's imports separately would account more (DEVELOP-7465).
func TestPackageSessionEntryCountsSharedVariantImportsOnce(t *testing.T) {
	t.Parallel()

	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range
		map[string]string{
			"go.mod": "module example.com/m\n\ngo 1.26.0\n",
			"dep/dep.go": "package dep\n\ntype T struct{ F int }\n",
			"dep/dep_test.go": "package dep\n\nimport \"testing\"\n\n" +
				"func TestInternal(t *testing.T) {}\n",
			"dep/x_test.go": "package dep_test\n\nimport (\n\t\"testing\"\n\n" +
				"\t\"example.com/m/dep\"\n)\n\n" +
				"func TestExternal(t *testing.T) { _ = dep.T{} }\n",
		} {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	options := PackageLoadOptions{
		Dir: root,
		Patterns: []string{"./dep"},
		Requirement: rules.RequireTypes,
		Tests: true,
		ModuleMode: ModuleReadonly,
	}
	session := NewPackageSession()
	loaded, err := session.load(context.Background(), "1.26", options)
	if err != nil {
		t.Fatal(err)
	}
	key, err := packageSessionIdentity("1.26", options)
	if err != nil {
		t.Fatal(err)
	}
	entry, retained := session.entries[key]
	if !retained {
		t.Fatal("package session entry was not retained")
	}
	if len(entry.variants) != 3 {
		t.Fatalf("retained %d variants, want 3", len(entry.variants))
	}
	// The distinct packages the roots' imports reach, and how many a
	// separate walk from each root would count.
	reached := make(map[string]struct{})
	perRoot := 0
	for _, pkg := range loaded.Packages {
		own := make(map[string]struct{})
		stack := make([]*packages.Package, 0, len(pkg.Imports))
		for _, imported := range pkg.Imports {
			stack = append(stack, imported)
		}
		for len(stack) > 0 {
			imported := stack[len(stack) - 1]
			stack = stack[:len(stack) - 1]
			if _, seen := own[imported.ID]; seen {
				continue
			}
			own[imported.ID] = struct{}{}
			reached[imported.ID] = struct{}{}
			for _, next := range imported.Imports {
				stack = append(stack, next)
			}
		}
		perRoot += len(own)
	}
	if perRoot <= len(reached) {
		t.Fatalf(
			"the variants share no imports (%d per root, %d distinct)",
			perRoot,
			len(reached),
		)
	}
	var sourceBytes int64
	for path := range entry.rootFiles {
		file, found := loaded.Sources.Lookup(path)
		if !found {
			t.Fatalf("root file %q is not among the loaded sources", path)
		}
		sourceBytes += file.ByteSize() * packageSessionSourceFactor
	}
	packageCount := int64(len(entry.variants) + len(reached))
	want := sourceBytes +
		packageCount * packageSessionPackageWeight +
		packageSessionFileSetBytes(entry.variants, entry.rootFiles)
	if entry.accountedBytes != want {
		t.Fatalf(
			"accounted bytes = %d, want %d for %d retained packages",
			entry.accountedBytes,
			want,
			packageCount,
		)
	}
}
