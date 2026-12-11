package rulecatalog_test

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

// TestRulesReportTheSameWhetherAnImportIsARoot covers every rule that does
// not read the whole run or its dependencies' syntax: what it reports for a
// package must not depend on whether the local packages it imports are
// type-checked from source, as other roots, or read from export data, as
// dependencies. An importer can use only its imports' exported API, which
// export data holds; the fixture's imported package also declares
// unexported interfaces, enum members and generic transitions that only
// source holds.
func TestRulesReportTheSameWhetherAnImportIsARoot(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	write := func(path, contents string) {
		t.Helper()
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.com/invariance\n\ngo 1.26.0\n")
	write(
		"b/b.go",
		`package b

import (
	"io"
	"os"
	"strings"
)

// flusher is satisfied by writers that buffer.
type flusher interface{ Flush(io.ReadWriter) error }

// getter is satisfied by named values.
type getter interface{ GetName() string }

// pointerSetter is satisfied by values that take a string pointer.
type pointerSetter interface{ SetLabel(*string) }

// Sink drains a writer.
func Sink(value any, writer io.ReadWriter) error {
	if flush, ok := value.(flusher); ok {
		return flush.Flush(writer)
	}
	if named, ok := value.(getter); ok {
		_ = named.GetName()
	}
	if setter, ok := value.(pointerSetter); ok {
		label := "label"
		setter.SetLabel(&label)
	}
	return nil
}

// Color is a color.
type Color int

// The colors.
const (
	Red Color = iota
	Green
	blue
)

// shade is a shade.
type shade int

// The shades.
const (
	Light shade = iota
	dark
)

// Shade returns a shade.
func Shade() shade { return Light }

// Door is a door in state S.
type Door[S any] struct{ name string }

// Closed is a closed door's state.
type Closed struct{}

// Opened is an open door's state.
type Opened struct{}

// NewDoor returns a closed door.
func NewDoor(name string) Door[Closed] { return Door[Closed]{name: name} }

func open(door Door[Closed]) Door[Opened] { return Door[Opened]{name: door.name} }

// Use opens a door.
func Use(door Door[Closed]) Door[Opened] { return open(door) }

// Exit stops the process.
func Exit() { os.Exit(1) }

// Upper upper-cases a value.
func Upper(value string) string { return strings.ToUpper(value) }
`,
	)
	write(
		"a/a.go",
		`package a

import (
	"io"

	"example.com/invariance/b"
)

// Buffer buffers.
type Buffer struct{ label string }

// Flush drains a writer.
func (buffer *Buffer) Flush(writer io.ReadWriter) error {
	_, err := writer.Write(nil)
	return err
}

// GetName returns the name.
func (buffer *Buffer) GetName() string { return buffer.label }

// SetLabel sets the label.
func (buffer *Buffer) SetLabel(label *string) { buffer.label = *label }

// Name names a color.
func Name(color b.Color) string {
	switch color {
	case b.Red:
		return "red"
	case b.Green:
		return "green"
	}
	return ""
}

// Names names the colors.
var Names = map[b.Color]string{b.Red: "red"}

// Describe describes a shade.
func Describe() string {
	switch b.Shade() {
	case b.Light:
		return "light"
	}
	return ""
}

// Walk walks through a door.
func Walk(door *b.Door[b.Closed]) b.Door[b.Opened] {
	copied := *door
	return b.Use(copied)
}

// Check exits on a negative value.
func Check(value int) int {
	if value < 0 {
		b.Exit()
	}
	return len(b.Upper("value")) + value
}
`,
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	overrides := make(map[string]rules.Severity)
	for _, id := range registry.IDs() {
		metadata, _ := registry.Metadata(id)
		if metadata.EffectiveScope() == rules.ScopeRun ||
			metadata.RequiresDependencySyntax {
			continue
		}
		overrides[id] = rules.SeverityWarn
	}
	run := func(pattern string) map[string][]analysis.Result {
		t.Helper()
		result, err := analysis.RunPackages(
			context.Background(),
			registry,
			analysis.RunOptions{
				Presets: []rules.Preset{},
				Overrides: overrides,
				SourceGoVersion: "go1.26",
			},
			analysis.PackageLoadOptions{
				Dir: root,
				Patterns: []string{pattern},
				Tests: true,
				ModuleMode: analysis.ModuleReadonly,
				Env: append(os.Environ(), "CGO_ENABLED=0", "GOENV=off"),
				GOOS: "linux",
				GOARCH: "amd64",
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		byPath := make(map[string][]analysis.Result)
		for _, file := range result.Files {
			if strings.Contains(filepath.ToSlash(file.Path), "/a/") {
				byPath[file.Path] = append(byPath[file.Path], file)
			}
		}
		return byPath
	}
	asRoot := run("./...")
	asDependency := run("./a")
	if len(asRoot) == 0 {
		t.Fatal("the run analyzed none of the importing package's files")
	}
	if !reflect.DeepEqual(asRoot, asDependency) {
		for path, results := range asRoot {
			if !reflect.DeepEqual(results, asDependency[path]) {
				for _, diagnostic := range results[0].Diagnostics {
					t.Logf(
						"with the import as a root: %s %s",
						diagnostic.RuleID,
						diagnostic.Message,
					)
				}
				for _, result := range asDependency[path] {
					for _, diagnostic := range result.Diagnostics {
						t.Logf(
							"with the import as a dependency: %s %s",
							diagnostic.RuleID,
							diagnostic.Message,
						)
					}
				}
			}
		}
		t.Fatal("findings in the importing package depend on whether its import is a root")
	}
}
