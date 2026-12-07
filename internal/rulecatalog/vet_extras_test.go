package rulecatalog_test

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

// The fixtures follow the upstream golang.org/x/tools testdata for each
// analyzer, so the adapted rules keep its semantics.

func TestDeepEqualErrorsFollowsUpstream(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"io"
	"os"
	"reflect"
)

type myError int

func (myError) Error() string { return "" }

func bad() error { return nil }

type s1 struct {
	s2 *s2
	i int
}

type myError2 error

type s2 struct {
	s1 *s1
	errs []*myError2
}

func hasError() {
	var e error
	var m myError2
	reflect.DeepEqual(bad(), e)
	reflect.DeepEqual(io.EOF, io.EOF)
	reflect.DeepEqual(e, &e)
	reflect.DeepEqual(e, m)
	reflect.DeepEqual(e, s1{})
	reflect.DeepEqual(e, [1]error{})
	reflect.DeepEqual(e, map[error]int{})
	reflect.DeepEqual(e, map[int]error{})
	reflect.DeepEqual(&os.PathError{}, io.EOF)
}

func notHasError() {
	reflect.ValueOf(4)
	reflect.DeepEqual(3, 4)
	reflect.DeepEqual(5, io.EOF)
	reflect.DeepEqual(myError(1), io.EOF)
}
`
	result := runVetExtra(t, "deep-equal-errors", "1.25", input)
	want := []string{
		"reflect.DeepEqual(bad(), e)",
		"reflect.DeepEqual(io.EOF, io.EOF)",
		"reflect.DeepEqual(e, &e)",
		"reflect.DeepEqual(e, m)",
		"reflect.DeepEqual(e, s1{})",
		"reflect.DeepEqual(e, [1]error{})",
		"reflect.DeepEqual(e, map[error]int{})",
		"reflect.DeepEqual(e, map[int]error{})",
		"reflect.DeepEqual(&os.PathError{}, io.EOF)",
	}
	assertVetExtra(t, input, result, want, "avoid using reflect.DeepEqual with errors")
}

func TestDeepEqualErrorsSkipsTestFiles(t *testing.T) {
	t.Parallel()

	input := "package sample\n\nimport (\n\t\"io\"\n\t\"reflect\"\n)\n\nfunc same(err error) bool { return reflect.DeepEqual(err, io.EOF) }\n"
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/sample\n\ngo 1.25\n")
	writeFixture(t, filepath.Join(root, "sample.go"), "package sample\n")
	writeFixture(t, filepath.Join(root, "sample_test.go"), input)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"deep-equal-errors": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			Tests: true,
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("%s diagnostics = %#v", filepath.Base(file.Path), file.Diagnostics)
		}
	}
}

func TestReflectValueCompareFollowsUpstream(t *testing.T) {
	t.Parallel()

	input := `package sample

import "reflect"

func equal() {
	var x, y reflect.Value
	var a, b interface{}
	_ = x == y
	_ = x == a
	_ = a == x
	_ = a == b
	_ = a == reflect.Value{}
	_ = reflect.Value{} == a
	_ = reflect.Value{} == reflect.Value{}
}

func notEqual() {
	var x, y reflect.Value
	var a, b interface{}
	_ = x != y
	_ = a != b
	_ = a != reflect.Value{}
}

func deep() {
	var x, y reflect.Value
	var a, b interface{}
	reflect.DeepEqual(x, y)
	reflect.DeepEqual(a, x)
	reflect.DeepEqual(a, b)
	reflect.DeepEqual(reflect.Value{}, a)
}
`
	result := runVetExtra(t, "reflect-value-compare", "1.25", input)
	got := vetExtraTexts(input, result)
	want := []string{
		"x == y",
		"x == a",
		"a == x",
		"x != y",
		"reflect.DeepEqual(x, y)",
		"reflect.DeepEqual(a, x)",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("reflect-value-compare diagnostics = %q, want %q", got, want)
	}
	messages := make([]string, 0, len(result.Files[0].Diagnostics))
	for _, diagnostic := range result.Files[0].Diagnostics {
		messages = append(messages, diagnostic.Message)
	}
	if messages[0] != "avoid using == with reflect.Value" ||
		messages[3] != "avoid using != with reflect.Value" ||
		messages[4] != "avoid using reflect.DeepEqual with reflect.Value" {
		t.Fatalf("reflect-value-compare messages = %q", messages)
	}
}

func TestInvalidMuxPatternFollowsUpstreamBeforeGo122(t *testing.T) {
	t.Parallel()

	input := `package sample

import "net/http"

func routes() {
	http.HandleFunc("GET /x", nil)
	http.HandleFunc("/{a}/b/", nil)
	mux := http.NewServeMux()
	mux.Handle("example.com/c/{d}", nil)
	mux.HandleFunc("/{x...}", nil)

	http.Handle("/", nil)
	http.HandleFunc("/{/a/}", nil)
	mux.Handle("/{1}", nil)
	mux.Handle("/x{a}", nil)
	http.ParseTime("GET /")
	Handle("GET /", nil)
	HandleFunc("GET /", nil)
	var sm ServeMux
	sm.Handle("example.com/c/{d}", nil)
	sm.HandleFunc("method /{x...}", nil)
}

func Handle(pat string, x any) {}

func HandleFunc(pat string, x any) {}

type ServeMux struct{}

func (*ServeMux) Handle(pat string, x any) {}

func (*ServeMux) HandleFunc(pat string, x any) {}
`
	result := runVetExtra(t, "invalid-mux-pattern", "1.21", input)
	want := []string{`"GET /x"`, `"/{a}/b/"`, `"example.com/c/{d}"`, `"/{x...}"`}
	assertVetExtra(
		t,
		input,
		result,
		want,
		"possible enhanced ServeMux pattern used with Go version before 1.22 (update go.mod file?)",
	)
	// The engine needs one active types rule, so a companion rule runs while
	// invalid-mux-pattern is skipped for a module on Go 1.22 or later.
	newer := runVetExtra(t, "invalid-mux-pattern", "1.25", input, "deep-equal-errors")
	if len(newer.Files[0].Diagnostics) != 0 {
		t.Fatalf("go 1.25 diagnostics = %#v", newer.Files[0].Diagnostics)
	}
}

func TestVetExtraRuleMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range
		[]struct {
			id string
			preset rules.Preset
			maximum string
		}{
			{"deep-equal-errors", rules.PresetCorrectness, ""},
			{"reflect-value-compare", rules.PresetCorrectness, ""},
			{"invalid-mux-pattern", rules.PresetSuspicious, "1.22"},
		} {
		metadata, found := registry.Metadata(test.id)
		if !found ||
			!reflect.DeepEqual(metadata.Presets, []rules.Preset{test.preset}) ||
			metadata.MaximumGoVersion != test.maximum ||
			metadata.Requirement != rules.RequireTypes {
			t.Fatalf("%s metadata = %#v, found = %v", test.id, metadata, found)
		}
	}
}

func runVetExtra(
	t *testing.T,
	ruleID string,
	goVersion string,
	input string,
	companions ...string,
) analysis.PackageResult {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/sample\n\ngo " + goVersion + "\n",
	)
	writeFixture(t, filepath.Join(root, "sample.go"), input)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	overrides := map[string]rules.Severity{ruleID: rules.SeverityWarn}
	for _, companion := range companions {
		overrides[companion] = rules.SeverityWarn
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: overrides,
			SourceGoVersion: "go" + goVersion,
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.LoadDiagnostics) != 0 ||
		len(result.SourceProblems) != 0 ||
		len(result.Files) != 1 {
		t.Fatalf("%s load = %#v", ruleID, result)
	}
	return result
}

func vetExtraTexts(input string, result analysis.PackageResult) []string {
	texts := make([]string, 0, len(result.Files[0].Diagnostics))
	for _, diagnostic := range result.Files[0].Diagnostics {
		texts = append(texts, input[diagnostic.Range.Start:diagnostic.Range.End])
	}
	return texts
}

func assertVetExtra(
	t *testing.T,
	input string,
	result analysis.PackageResult,
	want []string,
	message string,
) {
	t.Helper()
	if got := vetExtraTexts(input, result); !reflect.DeepEqual(got, want) {
		t.Fatalf("diagnostics = %q, want %q", got, want)
	}
	for _, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message != message {
			t.Fatalf("diagnostic = %#v, want message %q", diagnostic, message)
		}
	}
}
