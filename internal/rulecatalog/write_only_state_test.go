package rulecatalog_test

import (
	"context"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestWriteOnlyStateReportsDeadState(t *testing.T) {
	t.Parallel()

	input := `package sample

var lastError error

var counter int

type client struct {
	name    string
	retries int
	cache   map[string]int
	label   string
}

func (c *client) fail(err error) {
	c.retries++
	c.cache["x"] = 1
	lastError = err
	counter += 1
}

func New() *client {
	return &client{name: "x", cache: map[string]int{}, label: "l"}
}

func (c *client) Name() string { return c.name }
`
	got := writeOnlyStateMessages(t, map[string]string{"sample.go": input}, false)
	want := []string{
		"sample.go: field cache is assigned but never read",
		"sample.go: field label is assigned but never read",
		"sample.go: field retries is assigned but never read",
		"sample.go: variable counter is assigned but never read",
		"sample.go: variable lastError is assigned but never read",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("write-only-state diagnostics = %q, want %q", got, want)
	}
}

func TestWriteOnlyStateIgnoresReadState(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"encoding/json"
	"fmt"
	"unsafe"
)

var configured = true

var never int

type key struct{ a, b string }

type event struct{ kind string }

type payload struct{ body string }

type tagged struct {
	value string ` +
		"`json:\"value\"`" +
		`
}

type wire struct{ size int }

type copied struct{ size int }

type raw struct{ word uint64 }

type pointer struct{ target int }

type returned struct{ id int }

type sent struct{ id int }

type listed struct{ id int }

type compared struct{ id int }

type Exported struct{ Field int }

func Run(ch chan any) any {
	_ = configured
	seen := map[key]bool{}
	seen[key{a: "x", b: "y"}] = true
	fmt.Println(event{kind: "x"})
	data, _ := json.Marshal(&payload{body: "b"})
	_ = data
	_ = tagged{value: "v"}
	_ = copied(wire{size: 1})
	_ = unsafe.Pointer(&raw{word: 1})
	p := pointer{target: 1}
	modify(&p.target)
	ch <- sent{id: 1}
	_ = []any{listed{id: 1}}
	_ = compared{id: 1} == compared{}
	_ = Exported{Field: 1}
	return returned{id: 1}
}

func modify(value *int) { *value = 2 }
`
	got := writeOnlyStateMessages(t, map[string]string{"sample.go": input}, false)
	if len(got) != 0 {
		t.Fatalf("write-only-state negative diagnostics = %q", got)
	}
}

func TestWriteOnlyStateCountsTestReadsAndSkipsTestSinks(t *testing.T) {
	t.Parallel()

	got := writeOnlyStateMessages(
		t,
		map[string]string{
			"sample.go": "package sample\n\ntype tracker struct{ hits int }\n\nfunc (t *tracker) hit() { t.hits++ }\n\nfunc Track() { (&tracker{}).hit() }\n",
			"sample_test.go": "package sample\n\nimport \"testing\"\n\nvar sink int\n\nfunc BenchmarkHit(b *testing.B) { sink = 1 }\n\nfunc TestHits(t *testing.T) {\n\ttracker := &tracker{}\n\ttracker.hit()\n\tif tracker.hits != 1 {\n\t\tt.Fatal(\"hits\")\n\t}\n}\n",
		},
		true,
	)
	if len(got) != 0 {
		t.Fatalf("write-only-state test diagnostics = %q", got)
	}
}

func TestWriteOnlyStateReportsExactRange(t *testing.T) {
	t.Parallel()

	input := "package sample\n\nvar flag bool\n\nfunc Set() { flag = true }\n"
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/sample\n\ngo 1.25.0\n")
	writeFixture(t, filepath.Join(root, "sample.go"), input)
	result := runWriteOnlyState(t, root, false)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 1 {
		t.Fatalf("write-only-state range result = %#v", result)
	}
	diagnostic := result.Files[0].Diagnostics[0]
	if input[diagnostic.Range.Start:diagnostic.Range.End] != "flag" ||
		diagnostic.Range.Start != 20 {
		t.Fatalf("write-only-state range = %#v", diagnostic.Range)
	}
}

func TestWriteOnlyStateMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	metadata, found := registry.Metadata("write-only-state")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetRestriction}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireTypes ||
		metadata.RequiresDependencySyntax ||
		len(metadata.NodeInterests) != 0 ||
		!reflect.DeepEqual(
			metadata.Categories,
			[]rules.Category{rules.CategoryMaintainability, rules.CategorySuspicious},
		) ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		len(metadata.Fixes) != 0 {
		t.Fatalf("write-only-state metadata = %#v, found = %v", metadata, found)
	}
}

func TestWriteOnlyStateRejectsMissingContext(t *testing.T) {
	t.Parallel()

	rule := rules.NewWriteOnlyStateRule().(rules.PackageRule)
	if findings, err := rule.RunPackage(nil); err == nil || findings != nil {
		t.Fatalf("RunPackage(nil) = %#v, %v", findings, err)
	}
}

func BenchmarkWriteOnlyStatePackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"write-only-state",
		"package sample\ntype client struct{ retries int }\nfunc (c *client) fail() { c.retries++ }\nfunc Run() { (&client{}).fail() }\n",
	)
}

func writeOnlyStateMessages(t *testing.T, files map[string]string, tests bool) []string {
	t.Helper()
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/sample\n\ngo 1.25.0\n")
	for name, content := range files {
		writeFixture(t, filepath.Join(root, name), content)
	}
	result := runWriteOnlyState(t, root, tests)
	got := make([]string, 0)
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			if diagnostic.RuleID != "write-only-state" ||
				diagnostic.MessageKey != "write-only-state" ||
				len(diagnostic.Fixes) != 0 {
				t.Fatalf("write-only-state diagnostic = %#v", diagnostic)
			}
			got = append(got, filepath.Base(file.Path) + ": " + diagnostic.Message)
		}
	}
	slices.Sort(got)
	return got
}

func runWriteOnlyState(t *testing.T, root string, tests bool) analysis.PackageResult {
	t.Helper()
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
				"write-only-state": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			Tests: tests,
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.LoadDiagnostics) != 0 || len(result.SourceProblems) != 0 {
		t.Fatalf(
			"write-only-state load = diagnostics %#v, source problems %#v",
			result.LoadDiagnostics,
			result.SourceProblems,
		)
	}
	return result
}
