package analysis

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/mod/modfile"
	"golang.org/x/tools/go/packages"

	"github.com/faustbrian/glippy/internal/config"
	"github.com/faustbrian/glippy/internal/policy"
	"github.com/faustbrian/glippy/internal/policy/modulefile"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

func TestMainModuleFilesListsEachMainGoModOnce(t *testing.T) {
	t.Parallel()

	owned := func(module *packages.Module) ownedPackageSource {
		return ownedPackageSource{package_: &packages.Package{Module: module}}
	}
	paths := mainModuleFiles(
		[]ownedPackageSource{
			owned(&packages.Module{Main: true, GoMod: "/work/b/go.mod"}),
			owned(nil),
			owned(&packages.Module{GoMod: "/cache/dependency/go.mod"}),
			owned(&packages.Module{Main: true}),
			owned(&packages.Module{Main: true, GoMod: "/work/a/go.mod"}),
			owned(&packages.Module{Main: true, GoMod: "/work/b/go.mod"}),
		},
	)
	if !slices.Equal(paths, []string{"/work/a/go.mod", "/work/b/go.mod"}) {
		t.Fatalf("mainModuleFiles() = %v", paths)
	}
}

func TestLoadModuleFileKeepsEveryCommentPosition(t *testing.T) {
	t.Parallel()

	contents := "//glippy:ignore-file a\nmodule example.com/m //glippy:ignore-line b\n\n" +
		"require ( //glippy:ignore-line c\n" +
		"\t//glippy:ignore d\n" +
		"\texample.com/x v1.0.0 //glippy:ignore-line e\n" +
		"\n" +
		"\texample.com/y v1.0.0\n" +
		"\n" +
		"\t//glippy:ignore-end f\n" +
		") //glippy:ignore-line g\n\n" +
		"replace (\n\texample.com/x => ./x\n\n\texample.com/y => ./y\n)\n\n" +
		"//glippy:ignore-end h\n"
	path := filepath.Join(t.TempDir(), "go.mod")
	loaded, err := loadModuleFile(path, map[string][]byte{path: []byte(contents)})
	if err != nil {
		t.Fatal(err)
	}
	var raw []string
	for _, directive := range loaded.source.Directives() {
		raw = append(raw, directive.Raw)
		if contents[directive.Range.Start:directive.Range.End] != directive.Raw {
			t.Fatalf("directive %q range %v", directive.Raw, directive.Range)
		}
	}
	want := []string{
		"//glippy:ignore-file a",
		"//glippy:ignore-line b",
		"//glippy:ignore-line c",
		"//glippy:ignore d",
		"//glippy:ignore-line e",
		"//glippy:ignore-end f",
		"//glippy:ignore-line g",
		"//glippy:ignore-end h",
	}
	if !slices.Equal(raw, want) || loaded.syntax.Module.Mod.Path != "example.com/m" {
		t.Fatalf("directives = %q, want %q", raw, want)
	}
}

func TestLoadModuleFileRejectsUnusableFiles(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	path := filepath.Join(root, "go.mod")
	oversized := append([]byte("module example.com/m\n"), make([]byte, source.MaxFileSize)...)
	for index := 21; index < len(oversized); index++ {
		oversized[index] = '\n'
	}
	for _, test := range
		[]struct {
			name string
			path string
			overlay map[string][]byte
			want string
		}{
			{
				"relative",
				"go.mod",
				nil,
				`go.mod path "go.mod" is not normalized absolute`,
			},
			{"missing", path, nil, "read go.mod: "},
			{
				"invalid",
				path,
				map[string][]byte{path: []byte("bogus\n")},
				"parse go.mod: ",
			},
			{
				"oversized",
				path,
				map[string][]byte{path: oversized},
				"load go.mod " + `"` + path + `": `,
			},
		} {
		_, err := loadModuleFile(test.path, test.overlay)
		if err == nil || !strings.HasPrefix(err.Error(), test.want) {
			t.Fatalf(
				"%s: loadModuleFile() error = %v, want %q",
				test.name,
				err,
				test.want,
			)
		}
	}
}

func internalModuleFileRegistry(t *testing.T, check modulefile.Check) *rules.Registry {
	t.Helper()
	rule, err := AdaptModuleFileRule(
		func(policy.Policy) (modulefile.Check, error) {
			return check, nil
		},
		rules.Metadata{
			ID: "architecture/require-line",
			Summary: "reports requirements",
			Documentation: "Reports requirements.",
			DefaultSeverity: rules.SeverityWarn,
			Presets: []rules.Preset{rules.PresetPolicy},
			MinimumGoVersion: "1.22",
			Requirement: rules.RequireTypes,
			NodeInterests: []rules.NodeKind{rules.NodeFile},
			Categories: []rules.Category{rules.CategoryMaintainability},
			Examples: []rules.Example{
				{Incorrect: "require a v1.0.0", Correct: "require b v1.0.0"},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(rule)
	if err != nil {
		t.Fatal(err)
	}
	return registry
}

func TestAppendModuleFileResultsReportsFailures(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	path := filepath.Join(root, "go.mod")
	if err := os.WriteFile(path, []byte("module example.com/m\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	quiet := func(*modfile.File) ([]modulefile.Finding, error) {
		return nil, nil
	}
	selection := []rules.Selection{
		{
			ID: "architecture/require-line",
			Severity: rules.SeverityWarn,
			Requirement: rules.RequireTypes,
		},
	}
	stale, err := source.LoadModuleFile(path, []byte("module example.com/old\n"), nil)
	if err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	for _, test := range
		[]struct {
			name string
			ctx context.Context
			check modulefile.Check
			options RunOptions
			sources PackageSourceSet
			paths []string
			want string
		}{
			{
				name: "canceled",
				ctx: canceled,
				check: quiet,
				paths: []string{path},
				want: context.Canceled.Error(),
			},
			{
				name: "unreadable",
				ctx: context.Background(),
				check: quiet,
				paths: []string{filepath.Join(root, "missing", "go.mod")},
				want: "read go.mod: ",
			},
			{
				name: "check",
				ctx: context.Background(),
				check: func(*modfile.File) ([]modulefile.Finding, error) {
					return nil, errors.New("broken")
				},
				paths: []string{path},
				want: "architecture/require-line: check " + path + ": broken",
			},
			{
				name: "path policy",
				ctx: context.Background(),
				check: quiet,
				options: RunOptions{
					PathOverrides: []config.LintOverride{
						{Paths: []string{"go.mod"}},
					},
				},
				paths: []string{path},
				want: "resolve go.mod policy: path-scoped lint policy requires a project root",
			},
			{
				name: "rule policy",
				ctx: context.Background(),
				check: quiet,
				options: RunOptions{Only: []string{"unknown"}},
				paths: []string{path},
				want: "resolve go.mod policy: ",
			},
			{
				name: "sources",
				ctx: context.Background(),
				check: quiet,
				sources: PackageSourceSet{
					paths: []string{path},
					files: map[string]*source.File{path: stale},
				},
				paths: []string{path},
				want: "package source sets contain incompatible versions of",
			},
		} {
		result := PackageResult{Sources: test.sources}
		options := test.options
		options.Presets = []rules.Preset{}
		err := appendModuleFileResults(
			test.ctx,
			&result,
			internalModuleFileRegistry(t, test.check),
			options,
			selection,
			test.paths,
			nil,
		)
		if err == nil || !strings.HasPrefix(err.Error(), test.want) {
			t.Fatalf(
				"%s: appendModuleFileResults() error = %v, want %q",
				test.name,
				err,
				test.want,
			)
		}
	}
}
