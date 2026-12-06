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
	"errors"
	"io/ioutil"
	"net/http"
	"os"
	"path"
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
	http.ServeFile(w, r, r.URL.Query().Get("static"))
	http.ServeFile(w, r, r.URL.Path)
	for _, upload := range r.Form["upload"] {
		_ = ioutil.WriteFile(filepath.Join(base, upload), nil, 0o600)
	}
	_ = os.Chown(r.PathValue("owned"), 0, 0)
}

func register(mux *http.ServeMux) {
	mux.HandleFunc("/raw", func(w http.ResponseWriter, request *http.Request) {
		file, _ := os.Open(request.Header.Get("X-File"))
		_ = file
	})
}

func absoluteOnly(r *http.Request) error {
	name := r.FormValue("name")
	if filepath.IsAbs(name) {
		return errors.New("absolute")
	}
	_, err := os.ReadFile(filepath.Join(base, name))
	return err
}

func uncleanedPrefix(r *http.Request) error {
	name := base + "/" + r.FormValue("name")
	if !strings.HasPrefix(name, base) {
		return errors.New("outside")
	}
	_, err := os.ReadFile(name)
	return err
}

func extract(archive *zip.Reader, target string) {
	for _, entry := range archive.File {
		if strings.Contains(entry.Name, "__MACOSX") {
			continue
		}
		destination := filepath.Join(target, entry.Name)
		_ = os.MkdirAll(filepath.Dir(destination), 0o750)
		_, _ = os.Create(destination)
	}
}

func untar(header *tar.Header, target string) {
	_ = os.Symlink(header.Linkname, filepath.Join(target, "link"))
}

func symlinkUnguarded(header *tar.Header, path string) error {
	resolved := filepath.Clean(filepath.Join(filepath.Dir(path), header.Linkname))
	if strings.HasPrefix(resolved, "..") {
		return errors.New("escapes")
	}
	return os.Symlink(header.Linkname, path)
}

func cleanUnderBase(r *http.Request) {
	_, _ = os.Open(filepath.Clean("/srv/files/" + r.FormValue("c")))
}

func bareRootedClean(r *http.Request) {
	_, _ = os.Open(path.Clean("/" + r.FormValue("d")))
}

func dotPrefixOnly(r *http.Request) {
	dots := r.FormValue("x")
	if strings.HasPrefix(dots, "..") {
		return
	}
	_, _ = os.Open(filepath.Join(base, dots))
}

func relOnly(r *http.Request) {
	full := filepath.Join(base, r.FormValue("r"))
	if _, err := filepath.Rel(base, full); err != nil {
		return
	}
	_, _ = os.Open(full)
}

func backslashClean(r *http.Request) {
	_, _ = os.ReadFile(filepath.Join("/srv/files", filepath.Clean(` +
		"`\\`" +
		`+r.URL.Query().Get("f"))))
}

func absoluteDots(r *http.Request) {
	full, _ := filepath.Abs(filepath.Join("/srv/files", r.FormValue("f")))
	if strings.HasPrefix(full, "..") {
		return
	}
	_, _ = os.ReadFile(full)
}

func relSlash(r *http.Request) {
	full := filepath.Join(base, r.FormValue("s"))
	rel, err := filepath.Rel(base, full)
	if err != nil || strings.HasPrefix(rel, "/") {
		return
	}
	_, _ = os.ReadFile(full)
}

func symlinkDots(header *tar.Header, path string) error {
	if filepath.IsAbs(header.Linkname) {
		return errors.New("absolute")
	}
	target := filepath.Clean(filepath.Join("/srv/extract", header.Linkname))
	if strings.HasPrefix(target, ".."+string(filepath.Separator)) {
		return errors.New("escapes")
	}
	return os.Symlink(header.Linkname, path)
}

func cleanedElsewhere(r *http.Request) {
	cleaned := path.Clean("/" + r.FormValue("e"))
	_, _ = os.ReadFile(filepath.Join(base, cleaned))
	_, _ = os.ReadFile(cleaned)
}
`
	result := runSecurityRule(t, "path-traversal", map[string]string{"sample.go": input})
	want := []struct {
		key, text string
	}{
		{"request-path", "filepath.Join(base, r.URL.Query().Get(\"file\"))"},
		{"request-path", "base + \"/\" + cleaned"},
		{"request-path", "r.URL.Query().Get(\"static\")"},
		{"request-path", "r.URL.Path"},
		{"request-path", "filepath.Join(base, upload)"},
		{"request-path", "r.PathValue(\"owned\")"},
		{"request-path", "request.Header.Get(\"X-File\")"},
		{"request-path", "filepath.Join(base, name)"},
		{"request-path", "name"},
		{"archive-path", "filepath.Dir(destination)"},
		{"archive-path", "destination"},
		{"archive-path", "header.Linkname"},
		{"archive-path", "header.Linkname"},
		{"request-path", "filepath.Clean(\"/srv/files/\" + r.FormValue(\"c\"))"},
		{"request-path", "path.Clean(\"/\" + r.FormValue(\"d\"))"},
		{"request-path", "filepath.Join(base, dots)"},
		{"request-path", "full"},
		{
			"request-path",
			"filepath.Join(\"/srv/files\", filepath.Clean(`\\`+r.URL.Query().Get(\"f\")))",
		},
		{"request-path", "full"},
		{"request-path", "full"},
		{"archive-path", "header.Linkname"},
		{"request-path", "cleaned"},
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		for _, diagnostic := range diagnostics {
			t.Logf(
				"%s %q",
				diagnostic.MessageKey,
				input[diagnostic.Range.Start:diagnostic.Range.End],
			)
		}
		t.Fatalf("path-traversal diagnostics = %d, want %d", len(diagnostics), len(want))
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
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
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

func relative(r *http.Request) error {
	full := filepath.Join(base, r.FormValue("name"))
	rel, err := filepath.Rel(base, full)
	if err != nil || strings.HasPrefix(rel, "..") {
		return errors.New("outside")
	}
	_, err = os.ReadFile(full)
	return err
}

func dotted(r *http.Request) error {
	name := r.FormValue("name")
	if strings.Contains(name, "..") {
		return errors.New("dots")
	}
	_, err := os.ReadFile(filepath.Join(base, name))
	return err
}

func baseOnly(r *http.Request) {
	_, _ = os.Open(filepath.Join(base, filepath.Base(r.URL.Path)))
}

func reassigned(r *http.Request) {
	name := r.FormValue("name")
	name = filepath.Base(name)
	_, _ = os.Open(filepath.Join(base, name))
}

func rootedClean(r *http.Request) {
	name := r.FormValue("name")
	_, _ = os.Open(filepath.Join(base, filepath.FromSlash(path.Clean("/"+name))))
}

func served(w http.ResponseWriter, r *http.Request) {
	http.ServeFile(w, r, fmt.Sprintf("%s/%s", base, r.PathValue("path")))
	http.ServeFile(w, r, filepath.Join(base, r.URL.Path))
}

func upload(r *http.Request) error {
	_, header, err := r.FormFile("upload")
	if err != nil {
		return err
	}
	_, err = os.Create(filepath.Join(base, header.Filename))
	return err
}

func parts(r *http.Request) error {
	reader, err := r.MultipartReader()
	if err != nil {
		return err
	}
	part, err := reader.NextPart()
	if err != nil {
		return err
	}
	_, err = os.Create(filepath.Join(base, part.FileName()))
	return err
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
		_, _ = os.Create(filepath.Join(target, entry.Name))
	}
	return nil
}

func listing(archive *zip.Reader) []string {
	names := make([]string, 0)
	for _, entry := range archive.File {
		names = append(names, entry.Name)
	}
	return names
}

func symlinkChecked(header *tar.Header, path string) error {
	if filepath.IsAbs(header.Linkname) {
		return errors.New("absolute")
	}
	target := filepath.Clean(filepath.Join(filepath.Dir(path), header.Linkname))
	if target == ".." || strings.HasPrefix(target, ".."+string(filepath.Separator)) {
		return errors.New("escapes")
	}
	return os.Symlink(header.Linkname, path)
}

func tarChecked(reader *tar.Reader, target string) error {
	header, err := reader.Next()
	if err != nil {
		return err
	}
	if !filepath.IsLocal(header.Name) {
		return errors.New("unsafe entry")
	}
	file, err := os.Create(filepath.Join(target, header.Name))
	if err != nil {
		return err
	}
	_, err = io.Copy(file, reader)
	return err
}

func numbered(r *http.Request) {
	count, _ := strconv.Atoi(r.FormValue("n"))
	enabled := r.FormValue("on") == "1"
	_, _ = os.Open(fmt.Sprintf("/srv/files/%d-%t.txt", count, enabled))
	for index := range r.URL.Query()["f"] {
		_, _ = os.Open(fmt.Sprintf("/srv/files/%d", index))
	}
	for offset := range r.FormValue("s") {
		_, _ = os.Open(fmt.Sprintf("/srv/files/%d", offset))
	}
}

func validPath(r *http.Request) error {
	name := r.FormValue("name")
	if !fs.ValidPath(name) {
		return errors.New("invalid")
	}
	_, err := os.ReadFile(filepath.Join(base, name))
	return err
}

func singleElement(r *http.Request) error {
	name := r.FormValue("name")
	if filepath.Base(name) != name {
		return errors.New("nested")
	}
	_, err := os.ReadFile(filepath.Join(base, name))
	return err
}

func relativeBase(header *tar.Header, dir string) error {
	target := filepath.Join(dir, header.Name)
	if strings.HasPrefix(target, "..") {
		return errors.New("escapes")
	}
	_, err := os.Create(target)
	return err
}

func convertedBase(header *tar.Header, raw []byte) error {
	target := filepath.Join(string(raw), header.Name)
	if strings.HasPrefix(target, "..") {
		return errors.New("escapes")
	}
	_, err := os.Create(target)
	return err
}

func reassignedParameter(w http.ResponseWriter, r *http.Request, name string) {
	if name == "" {
		name = r.FormValue("name")
		http.Error(w, "missing "+name, http.StatusBadRequest)
		return
	}
	_, _ = os.ReadFile(filepath.Join(base, name))
}

func reassignedLiteralParameter(r *http.Request) {
	load := func(name string) {
		name = r.FormValue("name")
		_, _ = os.ReadFile(filepath.Join(base, name))
	}
	load("")
}

func cleanedLocal(r *http.Request) {
	cleaned := path.Clean("/" + r.FormValue("f"))
	_, _ = os.ReadFile(filepath.Join("/srv/files", cleaned))
}

func switchAllowlist(r *http.Request) {
	name := r.URL.Query().Get("report")
	switch name {
	case "daily":
		name = "daily.csv"
	default:
		name = "weekly.csv"
	}
	_, _ = os.ReadFile(filepath.Join("/srv/reports", name))
}

func ifAllowlist(r *http.Request) {
	name := r.URL.Query().Get("report")
	if name == "daily" {
		name = "daily.csv"
	} else {
		name = "weekly.csv"
	}
	_, _ = os.ReadFile(filepath.Join("/srv/reports", name))
}

func reassignedTwice(r *http.Request) {
	trimmed := r.FormValue("t")
	trimmed = strings.TrimSpace(trimmed)
	_, _ = os.Open(trimmed)
}

func brokenOut(r *http.Request) {
	name := "index.html"
	for _, c := range r.URL.Query()["f"] {
		if c != "" {
			name = c
			break
		}
	}
	_, _ = os.ReadFile(filepath.Join("/srv/files", name))
}

func closureAssigned(r *http.Request) {
	name := "index.html"
	load := func() error {
		name = r.FormValue("f")
		return nil
	}
	_ = load()
	_, _ = os.ReadFile(filepath.Join("/srv/files", name))
}

func earlyReturn(w http.ResponseWriter, r *http.Request) {
	name := "index.html"
	if r.FormValue("raw") != "" {
		name = r.FormValue("raw")
		_, _ = w.Write([]byte(name))
		return
	}
	_, _ = os.Open(filepath.Join(base, name))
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

func TestPathTraversalFlowReportsReassignedPaths(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

const base = "/srv/files"

func selfTrimmed(r *http.Request) {
	trimmed := r.FormValue("t")
	trimmed = strings.TrimSpace(trimmed)
	_, _ = os.Open(trimmed)
}

func selfJoined(r *http.Request) {
	joined := r.FormValue("j")
	joined = filepath.Join(base, joined)
	_, _ = os.Open(joined)
}

func selfPrefixTrimmed(r *http.Request) {
	unprefixed := r.FormValue("p")
	unprefixed = strings.TrimPrefix(unprefixed, "/")
	_, _ = os.Open(unprefixed)
}

func branchAssigned(r *http.Request) {
	branch := "index.html"
	if r.FormValue("b") != "" {
		branch = r.FormValue("b")
	}
	_, _ = os.Open(filepath.Join(base, branch))
}

func brokenOut(r *http.Request) {
	name := "index.html"
	for _, c := range r.URL.Query()["f"] {
		if c != "" {
			name = c
			break
		}
	}
	_, _ = os.ReadFile(filepath.Join(base, name))
}

func closureAssigned(r *http.Request) {
	name := "index.html"
	load := func() error {
		name = r.FormValue("f")
		return nil
	}
	_ = load()
	_, _ = os.ReadFile(filepath.Join(base, name))
}

func received(r *http.Request, done chan struct{}) {
	name := "index.html"
	if r.FormValue("q") != "" {
		name = r.FormValue("q")
		<-done
	}
	_, _ = os.Open(filepath.Join(base, name))
}

func jumped(r *http.Request) {
	name := "index.html"
	if r.FormValue("g") != "" {
		name = r.FormValue("g")
		goto open
	}
open:
	_, _ = os.Open(filepath.Join(base, name))
}

func switchBreak(r *http.Request, mode int) {
	name := "index.html"
	switch mode {
	case 1:
		if r.FormValue("s") != "" {
			name = r.FormValue("s")
			break
		}
	}
	_, _ = os.Open(filepath.Join(base, name))
}

func caseReturned(w http.ResponseWriter, r *http.Request) {
	name := "index.html"
	switch r.Method {
	case http.MethodPost:
		name = r.FormValue("f")
		_, _ = w.Write([]byte(name))
		return
	}
	_, _ = os.ReadFile(filepath.Join(base, name))
}

func switchAllowlist(r *http.Request) {
	name := r.URL.Query().Get("report")
	switch name {
	case "daily":
		name = "daily.csv"
	default:
		name = "weekly.csv"
	}
	_, _ = os.ReadFile(filepath.Join(base, name))
}

func backslashTrimmed(r *http.Request) {
	name := r.FormValue("f")
	name = strings.TrimSpace(name)
	_, _ = os.ReadFile(filepath.Join(base, filepath.Clean(` +
		"`\\`" +
		`+name)))
}

func parameterFallback(r *http.Request, name string) {
	if name == "" {
		name = r.FormValue("name")
	}
	_, _ = os.ReadFile(filepath.Join(base, name))
}

func absoluteDots(r *http.Request) {
	full := filepath.Join(base, r.FormValue("f"))
	full, _ = filepath.Abs(full)
	if strings.HasPrefix(full, "..") {
		return
	}
	_, _ = os.ReadFile(full)
}
`
	result := runSecurityRule(t, "path-traversal-flow", map[string]string{"sample.go": input})
	want := []string{
		"trimmed",
		"joined",
		"unprefixed",
		"filepath.Join(base, branch)",
		"filepath.Join(base, name)",
		"filepath.Join(base, name)",
		"filepath.Join(base, name)",
		"filepath.Join(base, name)",
		"filepath.Join(base, name)",
		"filepath.Join(base, name)",
		"filepath.Join(base, name)",
		"filepath.Join(base, filepath.Clean(`\\`+name))",
		"filepath.Join(base, name)",
		"full",
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		for _, diagnostic := range diagnostics {
			t.Logf("%q", input[diagnostic.Range.Start:diagnostic.Range.End])
		}
		t.Fatalf(
			"path-traversal-flow diagnostics = %d, want %d",
			len(diagnostics),
			len(want),
		)
	}
	for index, diagnostic := range diagnostics {
		got := input[diagnostic.Range.Start:diagnostic.Range.End]
		if diagnostic.MessageKey != "request-path" || got != want[index] {
			t.Fatalf(
				"path-traversal-flow diagnostic %d = %s %q",
				index,
				diagnostic.MessageKey,
				got,
			)
		}
	}
}

func TestPathTraversalFlowIgnoresBlockedAndSinglePaths(t *testing.T) {
	t.Parallel()

	result := runSecurityRule(
		t,
		"path-traversal-flow",
		map[string]string{
			"sample.go": `package sample

import (
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const base = "/srv/files"

func direct(r *http.Request) {
	_, _ = os.Open(r.FormValue("x"))
}

func earlyReturn(w http.ResponseWriter, r *http.Request) {
	name := "index.html"
	if r.FormValue("raw") != "" {
		name = r.FormValue("raw")
		_, _ = w.Write([]byte(name))
		return
	}
	_, _ = os.Open(filepath.Join(base, name))
}

func panicked(r *http.Request) {
	name := "index.html"
	if r.FormValue("p") != "" {
		name = r.FormValue("p")
		panic(name)
	}
	_, _ = os.Open(filepath.Join(base, name))
}

func continued(r *http.Request, names []string) {
	for _, n := range names {
		name := n
		if r.FormValue("c") != "" {
			name = r.FormValue("c")
			continue
		}
		_, _ = os.Open(filepath.Join(base, name))
	}
}

func labeled(r *http.Request, names []string) {
outer:
	for _, n := range names {
		name := n
		for range 2 {
			if r.FormValue("l") != "" {
				name = r.FormValue("l")
				break outer
			}
		}
		_, _ = os.Open(filepath.Join(base, name))
	}
}

func earlyParameter(w http.ResponseWriter, r *http.Request, name string) {
	if name == "" {
		name = r.FormValue("name")
		http.Error(w, "missing "+name, http.StatusBadRequest)
		return
	}
	_, _ = os.ReadFile(filepath.Join(base, name))
}

func reassignedBase(r *http.Request) {
	name := r.FormValue("name")
	name = filepath.Base(name)
	_, _ = os.Open(filepath.Join(base, name))
}

func servedIndex(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Path
	if strings.HasSuffix(name, "/") {
		name = path.Join("/srv/www", name, "index.html")
	}
	http.ServeFile(w, r, name)
}
`,
		},
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf(
				"path-traversal-flow near misses in %s = %#v",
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
		len(metadata.KnownLimitations) != 7 {
		t.Fatalf("path-traversal metadata = %#v, found = %v", metadata, found)
	}
	flow, found := registry.Metadata("path-traversal-flow")
	if !found ||
		!reflect.DeepEqual(flow.Presets, []rules.Preset{rules.PresetRestriction}) ||
		!reflect.DeepEqual(flow.NodeInterests, []rules.NodeKind{rules.NodeFuncDecl}) ||
		len(flow.KnownLimitations) != 8 {
		t.Fatalf("path-traversal-flow metadata = %#v, found = %v", flow, found)
	}
	for _, rule := range
		[]rules.Rule{rules.NewPathTraversalRule(), rules.NewPathTraversalFlowRule()} {
		typed, ok := rule.(rules.TypesRule)
		if !ok {
			t.Fatalf("%s is not a types rule", rule.Metadata().ID)
		}
		if _, err := typed.RunTypes(nil, nil); err == nil {
			t.Fatalf("%s accepted a missing context", rule.Metadata().ID)
		}
	}
}
