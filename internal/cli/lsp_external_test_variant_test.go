package cli

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/faustbrian/glippy/internal/lsp"
	"github.com/faustbrian/glippy/internal/rulecatalog"
)

// TestLSPExternalTestReadsTheTestVariantsSummaries opens an external test
// whose package may also have an in-package test file, so it imports the
// package's test variant. The editor analyzes the open document alone, and
// must still report the dereference of the package's possibly nil result,
// as a run over the whole package does (DEVELOP-7601). The package without
// an in-package test file is the control.
func TestLSPExternalTestReadsTheTestVariantsSummaries(t *testing.T) {
	t.Parallel()

	for _, test := range
		[]struct {
			name string
			internalTest bool
		}{{"without in-package test", false}, {"with in-package test", true}} {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()

				root := t.TempDir()
				if err := os.Mkdir(filepath.Join(root, "dep"), 0o700); err != nil {
					t.Fatal(err)
				}
				writeChangedCLIFile(
					t,
					filepath.Join(root, "go.mod"),
					"module example.com/m\n\ngo 1.26.0\n",
				)
				writeChangedCLIFile(
					t,
					filepath.Join(root, ".glippy.toml"),
					"version = 1\n[lint]\npresets = []\n[lint.rules]\nnil-flow = \"warn\"\n",
				)
				writeChangedCLIFile(
					t,
					filepath.Join(root, "dep", "dep.go"),
					"package dep\n\ntype T struct{ F int }\n\n" +
						"var Default *T\n\nfunc Get() *T { return Default }\n",
				)
				if test.internalTest {
					writeChangedCLIFile(
						t,
						filepath.Join(root, "dep", "internal_test.go"),
						"package dep\n",
					)
				}
				path := filepath.Join(root, "dep", "x_test.go")
				text := "package dep_test\n\n" +
					"import (\n\t\"testing\"\n\n\t\"example.com/m/dep\"\n)\n\n" +
					"func TestX(t *testing.T) {\n\t_ = dep.Get().F\n}\n"
				writeChangedCLIFile(t, path, text)
				registry, err := rulecatalog.NewRegistry()
				if err != nil {
					t.Fatal(err)
				}
				backend := &lspBackend{registry: registry}
				document := lsp.Document{
					URI: "file://" + filepath.ToSlash(path),
					Path: path,
					Version: 1,
					Text: []byte(text),
				}
				result, err := backend.AnalyzeWorkspace(
					context.Background(),
					[]lsp.Document{document},
				)
				if err != nil {
					t.Fatal(err)
				}
				if len(result) != 1 || result[0].Err != nil {
					t.Fatalf("external-test analysis = %#v", result)
				}
				if diagnostics := result[0].Analysis.Diagnostics;
					len(diagnostics) != 1 || diagnostics[0].Code != "nil-flow" {
					t.Fatalf(
						"external-test diagnostics = %#v, want one nil-flow",
						diagnostics,
					)
				}
			},
		)
	}
}
