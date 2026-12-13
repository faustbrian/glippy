package analysis_test

import (
	"context"
	"go/ast"
	"go/types"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rules"
)

// TestRunTypesGivesImportSourcesToRulesThatReadThem runs two rules over a
// module where q imports p and p's external test imports the p [p.test]
// variant: only the rule that declares ReadsImportSource gets p's sources,
// import resolution and type sizes, with the test variant's files, the captured or on-disk text, and an
// overlay's text in place of the disk's.
func TestRunTypesGivesImportSourcesToRulesThatReadThem(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	p := filepath.Join(root, "p", "p.go")
	for path, contents := range
		map[string]string{
			"go.mod": "module example.com/m\n\ngo 1.25.0\n",
			"p/p.go": "package p\n\n// P is on disk.\nconst P = 1\n",
			"p/export_test.go": "package p\n\nconst Exported = P\n",
			"p/p_test.go": "package p_test\n\nimport \"example.com/m/p\"\n\nvar _ = p.Exported\n",
			"q/q.go": "package q\n\nimport \"example.com/m/p\"\n\nvar _ = p.P\n",
		} {
		writeTypesFixture(t, filepath.Join(root, filepath.FromSlash(path)), contents)
	}
	overlaid := "package p\n\n// P is overlaid.\nconst P = 1\n"
	for _, test := range
		[]struct {
			pattern string
			overlay map[string][]byte
			goarch string
			want map[string]string
		}{
			{
				pattern: "./...",
				want: map[string]string{
					"example.com/m/q": "p.go: P is on disk.",
					"example.com/m/p_test [example.com/m/p.test]": "export_test.go p.go: P is on disk.",
				},
			},
			{
				pattern: "./q",
				want: map[string]string{"example.com/m/q": "p.go: P is on disk."},
			},
			{
				pattern: "./q",
				overlay: map[string][]byte{p: []byte(overlaid)},
				want: map[string]string{"example.com/m/q": "p.go: P is overlaid."},
			},
			{
				pattern: "./q",
				goarch: "386",
				want: map[string]string{"example.com/m/q": "p.go: P is on disk."},
			},
		} {
		got := importSourcesSeen(t, root, test.pattern, test.overlay, test.goarch)
		if !reflect.DeepEqual(got, test.want) {
			t.Errorf(
				"%s with overlay %t on %q: sources = %q, want %q",
				test.pattern,
				test.overlay != nil,
				test.goarch,
				got,
				test.want,
			)
		}
	}
}

// importSourcesSeen runs a rule that reads example.com/m/p's sources and one
// that does not, and renders what the reader saw by analyzed package: the
// file names, then p.go's doc comment. A goarch loads for linux on that
// architecture. The reader also requires the analyzed package's import of
// p to resolve to p and the target's int size.
func importSourcesSeen(
	t *testing.T,
	root, pattern string,
	overlay map[string][]byte,
	goarch string,
) map[string]string {
	t.Helper()
	options := analysis.PackageLoadOptions{
		Dir: root,
		Patterns: []string{pattern},
		Requirement: rules.RequireTypes,
		Tests: true,
		Overlay: overlay,
	}
	intSize := types.SizesFor("gc", runtime.GOARCH).Sizeof(types.Typ[types.Int])
	if goarch != "" {
		options.Env = append(os.Environ(), "CGO_ENABLED=0")
		options.GOOS, options.GOARCH, intSize = "linux", goarch, 4
	}
	loaded, err := analysis.LoadPackages(context.Background(), options)
	if err != nil {
		t.Fatal(err)
	}
	var lock sync.Mutex
	seen := make(map[string]string)
	reader := typesMetadata("import-reader", rules.NodeFile)
	reader.ReadsImportSource = true
	readerRule := typesRule{
		metadata: reader,
		run: func(ctx *rules.TypesContext, _ ast.Node) ([]rules.Finding, error) {
			sources, listed, err := ctx.ImportSources("example.com/m/p")
			if err != nil || !listed || ctx.Package().Path() == "example.com/m/p" {
				return nil, err
			}
			want := rules.ImportedPackage{Path: "example.com/m/p", Name: "p"}
			imported, bound := ctx.ResolveImport(
				ctx.Package().Path(),
				"example.com/m/p",
			)
			if !bound ||
				imported != want ||
				ctx.Sizes() == nil ||
				ctx.Sizes().Sizeof(types.Typ[types.Int]) != intSize {
				t.Errorf(
					"%s: ResolveImport = %v, %t, sizes %v, want int size %d",
					ctx.PackageID(),
					imported,
					bound,
					ctx.Sizes(),
					intSize,
				)
			}
			names := make([]string, 0, len(sources))
			comment := ""
			for _, source := range sources {
				names = append(names, filepath.Base(source.Path))
				if filepath.Base(source.Path) == "p.go" {
					comment = string(
						source.Contents[len(
							"package p\n\n// ",
						):len(source.Contents) - len("\nconst P = 1\n")],
					)
				}
			}
			sort.Strings(names)
			lock.Lock()
			defer lock.Unlock()
			seen[ctx.PackageID()] = strings.Join(names, " ") + ": " + comment
			return nil, nil
		},
	}
	other := typesRule{
		metadata: typesMetadata("import-ignorer", rules.NodeFile),
		run: func(ctx *rules.TypesContext, _ ast.Node) ([]rules.Finding, error) {
			_, listed, _ := ctx.ImportSources("example.com/m/p")
			_, bound := ctx.ResolveImport("example.com/m/q", "example.com/m/p")
			if listed || bound || ctx.Sizes() != nil {
				t.Errorf(
					"%s: a rule without ReadsImportSource got import sources or resolution",
					ctx.PackageID(),
				)
			}
			return nil, nil
		},
	}
	registry, err := rules.NewRegistry(readerRule, other)
	if err != nil {
		t.Fatal(err)
	}
	selection, err := registry.ResolveConfigured(rules.PresetCorrectness, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := analysis.RunTypes(context.Background(), loaded, registry, selection);
		err != nil {
		t.Fatal(err)
	}
	return seen
}
