package rulecatalog_test

import (
	"reflect"
	"testing"

	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestPathTraversalReportsRequestAndArchivePaths(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"archive/tar"
	"archive/zip"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

const base = "/srv/files"

func download(w http.ResponseWriter, r *http.Request) {
	data, _ := os.ReadFile(filepath.Join(base, r.URL.Query().Get("file")))
	_, _ = w.Write(data)
	name := r.FormValue("name")
	cleaned := filepath.Clean(strings.TrimSpace(name))
	_ = os.Remove(base + "/" + cleaned)
	http.ServeFile(w, r, fmt.Sprintf("%s/%s", base, r.PathValue("path")))
	for _, upload := range r.Form["upload"] {
		_ = os.WriteFile(filepath.Join(base, upload), nil, 0o600)
	}
}

func register(mux *http.ServeMux) {
	mux.HandleFunc("/raw", func(w http.ResponseWriter, request *http.Request) {
		file, _ := os.Open(request.Header.Get("X-File"))
		_ = file
	})
}

func extract(archive *zip.Reader, target string) {
	for _, entry := range archive.File {
		destination := filepath.Join(target, entry.Name)
		_ = os.MkdirAll(filepath.Dir(destination), 0o750)
		_, _ = os.Create(destination)
	}
}

func untar(header *tar.Header, target string) {
	_ = os.Symlink(header.Linkname, filepath.Join(target, "link"))
}
`
	result := runSecurityRule(t, "path-traversal", map[string]string{"sample.go": input})
	want := []struct {
		key, text string
	}{
		{"request-path", "filepath.Join(base, r.URL.Query().Get(\"file\"))"},
		{"request-path", "base + \"/\" + cleaned"},
		{"request-path", "fmt.Sprintf(\"%s/%s\", base, r.PathValue(\"path\"))"},
		{"request-path", "filepath.Join(base, upload)"},
		{"request-path", "request.Header.Get(\"X-File\")"},
		{"archive-path", "filepath.Dir(destination)"},
		{"archive-path", "destination"},
		{"archive-path", "header.Linkname"},
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("path-traversal diagnostics = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
		got := input[diagnostic.Range.Start:diagnostic.Range.End]
		if diagnostic.MessageKey != want[index].key || got != want[index].text {
			t.Fatalf(
				"path-traversal diagnostic %d = %s %q",
				index,
				diagnostic.MessageKey,
				got,
			)
		}
		wantMessage := "a file path is built from request input without checking that it stays inside its directory"
		wantHelp := "check the name with filepath.IsLocal, or open it through an os.Root"
		if diagnostic.MessageKey == "archive-path" {
			wantMessage = "a file path is built from an archive entry name without checking that it stays inside the extraction directory"
			wantHelp = "reject names that fail filepath.IsLocal, or extract through an os.Root"
		}
		if diagnostic.Message != wantMessage || diagnostic.Help != wantHelp {
			t.Fatalf("path-traversal diagnostic %d = %#v", index, diagnostic)
		}
	}
}

func TestPathTraversalIgnoresCheckedAndTrustedPaths(t *testing.T) {
	t.Parallel()

	result := runSecurityRule(
		t,
		"path-traversal",
		map[string]string{
			"sample.go": `package sample

import (
	"archive/tar"
	"archive/zip"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

const base = "/srv/files"

func local(w http.ResponseWriter, r *http.Request) {
	name := r.FormValue("name")
	if !filepath.IsLocal(name) {
		http.Error(w, "bad name", http.StatusBadRequest)
		return
	}
	_, _ = os.ReadFile(filepath.Join(base, name))
}

func prefixed(r *http.Request) error {
	full := filepath.Join(base, r.FormValue("name"))
	if !strings.HasPrefix(full, base+string(filepath.Separator)) {
		return errors.New("outside")
	}
	_, err := os.ReadFile(full)
	return err
}

func baseOnly(r *http.Request) {
	_, _ = os.Open(filepath.Join(base, filepath.Base(r.URL.Path)))
}

func rooted(r *http.Request) {
	root, _ := os.OpenRoot(base)
	_, _ = root.Open(r.FormValue("name"))
}

func trusted(r *http.Request, configured string) {
	_ = r.Context()
	_, _ = os.ReadFile(configured)
	_, _ = os.ReadFile(filepath.Join(base, r.Method))
}

func client() {
	request, _ := http.NewRequest(http.MethodGet, "https://example.com/file", nil)
	_, _ = os.Create(filepath.Join(base, request.URL.Path))
}

func checkedArchive(archive *zip.Reader, target string) error {
	for _, entry := range archive.File {
		if !filepath.IsLocal(entry.Name) {
			return errors.New("unsafe entry")
		}
	}
	return nil
}

func symlinkChecked(header *tar.Header, path string) error {
	target := filepath.Clean(filepath.Join(filepath.Dir(path), header.Linkname))
	if target == ".." || strings.HasPrefix(target, ".."+string(filepath.Separator)) {
		return errors.New("escapes")
	}
	return os.Symlink(header.Linkname, path)
}

func absoluteChecked(header *tar.Header, target string) error {
	if !filepath.IsLocal(header.Name) {
		return errors.New("unsafe entry")
	}
	_, err := os.Create(filepath.Join(target, header.Name))
	return err
}

func listing(archive *zip.Reader) []string {
	names := make([]string, 0)
	for _, entry := range archive.File {
		names = append(names, entry.Name)
	}
	return names
}
`,
			"sample_test.go": `package sample

import (
	"net/http"
	"os"
	"testing"
)

func serve(r *http.Request) { _, _ = os.Open(r.FormValue("name")) }

func TestServe(t *testing.T) {}
`,
		},
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf(
				"path-traversal near misses in %s = %#v",
				file.Path,
				file.Diagnostics,
			)
		}
	}
}

func TestPathTraversalMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	metadata, found := registry.Metadata("path-traversal")
	if !found ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetSuspicious}) ||
		!reflect.DeepEqual(metadata.NodeInterests, []rules.NodeKind{rules.NodeFuncDecl}) ||
		len(metadata.KnownLimitations) != 6 {
		t.Fatalf("path-traversal metadata = %#v, found = %v", metadata, found)
	}
	typed, ok := rules.NewPathTraversalRule().(rules.TypesRule)
	if !ok {
		t.Fatal("path-traversal is not a types rule")
	}
	if _, err := typed.RunTypes(nil, nil); err == nil {
		t.Fatal("path-traversal accepted a missing context")
	}
}
