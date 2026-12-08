package analysis

import (
	"context"
	"errors"
	"os"
	"fmt"
	"go/ast"
	"go/token"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/source"
	"golang.org/x/tools/go/packages"
)

func TestPackageGraphMetadataLoadModeExcludesTypedRepresentations(t *testing.T) {
	t.Parallel()

	required := packages.NeedName |
		packages.NeedFiles |
		packages.NeedCompiledGoFiles |
		packages.NeedImports |
		packages.NeedDeps |
		packages.NeedForTest |
		packages.NeedModule
	if packageGraphMetadataLoadMode != required {
		t.Fatalf("metadata load mode = %v, want %v", packageGraphMetadataLoadMode, required)
	}
	forbidden := packages.NeedExportFile |
		packages.NeedSyntax |
		packages.NeedTypes |
		packages.NeedTypesSizes |
		packages.NeedTypesInfo
	if packageGraphMetadataLoadMode & forbidden != 0 {
		t.Fatalf(
			"metadata load mode requests typed representations: %v",
			packageGraphMetadataLoadMode,
		)
	}
}

func TestPackageSourceCollectorOrdersMultipleFatalSourceFailures(t *testing.T) {
	root := t.TempDir()
	aPath := filepath.Join(root, "a.go")
	zPath := filepath.Join(root, "z.go")
	collector := newPackageSourceCollector(defaultPackageResourceLimits(), false)
	collector.add(zPath, nil, fmt.Errorf("z overflow: %w", source.ErrTooLarge))
	collector.add(aPath, nil, fmt.Errorf("a overflow: %w", source.ErrTooLarge))

	result, err := collector.result(false)
	if len(result.Paths()) != 0 || !errors.Is(err, source.ErrTooLarge) {
		t.Fatalf(
			"result() returned paths=%q, error=%v, want ErrTooLarge",
			result.Paths(),
			err,
		)
	}
	want := "package parser did not capture source " +
		fmt.Sprintf("%q: a overflow", aPath) +
		": Go source is too large\npackage parser did not capture source " +
		fmt.Sprintf("%q: z overflow", zPath) +
		": Go source is too large"
	if err.Error() != want {
		t.Fatalf("result() error = %q, want %q", err, want)
	}
}

// TestPackageSourceCollectorCapturesRepeatedParseOnce characterizes the
// collector: a repeated parse of one path keeps its first capture.
func TestPackageSourceCollectorCapturesRepeatedParseOnce(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "source.go")
	input := []byte("package project\n\nvar value = 1\n")
	collector := newPackageSourceCollector(defaultPackageResourceLimits(), false)
	fileSet := token.NewFileSet()
	for range 2 {
		syntax, err := collector.parseFile(fileSet, path, input)
		if err != nil || syntax == nil || syntax.Name.Name != "project" {
			t.Fatalf("parseFile() = %v, %v, want the parsed package", syntax, err)
		}
	}
	first, found := collector.files[path]
	if !found || len(collector.files) != 1 {
		t.Fatalf(
			"collector captured %d sources, want one for %q",
			len(collector.files),
			path,
		)
	}
	result, err := collector.result(false)
	if err != nil {
		t.Fatal(err)
	}
	retained, found := result.Lookup(path)
	if !found || retained != first || !retained.CanFormat() {
		t.Fatalf(
			"result() retained %p (found %t), want the first capture %p",
			retained,
			found,
			first,
		)
	}
}

func TestPackageSourceCollectorDefersCleanFilesAndSkipsCapturedPaths(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	collector := newPackageSourceCollector(defaultPackageResourceLimits(), false)
	var eager, deferred []string
	collector.load = func(path string, input []byte) (*source.File, error) {
		eager = append(eager, filepath.Base(path))
		return source.Load(path, input)
	}
	collector.loadParsed = func(
		path string,
		input []byte,
		parsed *ast.File,
	) (*source.File, error) {
		deferred = append(deferred, filepath.Base(path))
		return source.LoadParsed(path, input, parsed)
	}
	fileSet := token.NewFileSet()
	inputs := []struct {
		name string
		input string
	}{
		{"clean.go", "package project\n"},
		{"clean.go", "package project\n"},
		{"broken.go", "package project\nfunc broken( {\n"},
	}
	for _, file := range inputs {
		_, _ = collector.parseFile(
			fileSet,
			filepath.Join(directory, file.name),
			[]byte(file.input),
		)
	}
	if !slices.Equal(deferred, []string{"clean.go"}) ||
		!slices.Equal(eager, []string{"broken.go"}) {
		t.Fatalf(
			"deferred loads %q and eager loads %q, want [clean.go] and [broken.go]",
			deferred,
			eager,
		)
	}
}

func TestPackageSourceCollectorRejectsOversizedFileBeforeParsing(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "source.go")
	input := []byte("package project\n" + strings.Repeat(" ", int(source.MaxFileSize)))
	collector := newPackageSourceCollector(defaultPackageResourceLimits(), false)
	fileSet := token.NewFileSet()
	base := fileSet.Base()
	syntax, err := collector.parseFile(fileSet, path, input)
	if syntax != nil || err == nil || !strings.Contains(err.Error(), "Go source exceeds") {
		t.Fatalf("parseFile() = %v, %v, want the size error and no syntax", syntax, err)
	}
	if fileSet.Base() != base {
		t.Fatal("parseFile() parsed an oversized file before rejecting it")
	}
	if _, err := collector.result(false); !errors.Is(err, source.ErrTooLarge) {
		t.Fatalf("result() error = %v, want ErrTooLarge", err)
	}
}

func TestPackageSourceCollectorKeepsParseErrorsAsProblems(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "source.go")
	collector := newPackageSourceCollector(defaultPackageResourceLimits(), false)
	syntax, err := collector.parseFile(
		token.NewFileSet(),
		path,
		[]byte("package project\nfunc broken( {\n"),
	)
	if err == nil || syntax == nil {
		t.Fatalf(
			"parseFile() = %v, %v, want the partial syntax and its parse error",
			syntax,
			err,
		)
	}
	result, err := collector.result(false)
	if err != nil {
		t.Fatal(err)
	}
	problems := result.Problems()
	if len(problems) != 1 || problems[0].Path != path {
		t.Fatalf("result() problems = %#v, want one problem for %q", problems, path)
	}
}

func TestPackageSourceSetTargetsAndMergesProblems(t *testing.T) {
	t.Parallel()

	file, err := source.Load("/project/source.go", []byte("package project\n"))
	if err != nil {
		t.Fatal(err)
	}
	base := PackageSourceSet{
		paths: []string{file.Path()},
		files: map[string]*source.File{file.Path(): file},
		problems: []PackageSourceProblem{
			{Path: file.Path(), Digest: file.Digest(), Message: "source problem"},
		},
	}
	darwin, err := base.WithProblemTargets([]string{"darwin/arm64"})
	if err != nil {
		t.Fatal(err)
	}
	linux, err := base.WithProblemTargets([]string{"linux/amd64"})
	if err != nil {
		t.Fatal(err)
	}
	merged, err := MergePackageSourceSets(darwin, linux)
	if err != nil {
		t.Fatal(err)
	}
	problems := merged.Problems()
	if len(problems) != 1 ||
		!slices.Equal(problems[0].Targets, []string{"darwin/arm64", "linux/amd64"}) {
		t.Fatalf("MergePackageSourceSets() problems = %#v", problems)
	}
	problems[0].Targets[0] = "mutated"
	if got := merged.Problems()[0].Targets[0]; got != "darwin/arm64" {
		t.Fatalf("PackageSourceSet.Problems() leaked target mutation: %q", got)
	}
}

func TestMergePackageSourceSetsRetainsFormatterCapableDuplicate(t *testing.T) {
	t.Parallel()

	input := []byte("package project\n")
	full, err := source.Load("/project/source.go", input)
	if err != nil {
		t.Fatal(err)
	}
	compact, err := source.CaptureParsedBytes("/project/source.go", input)
	if err != nil {
		t.Fatal(err)
	}
	compactSet := PackageSourceSet{
		paths: []string{compact.Path()},
		files: map[string]*source.File{compact.Path(): compact},
	}
	fullSet := PackageSourceSet{
		paths: []string{full.Path()},
		files: map[string]*source.File{full.Path(): full},
	}
	for _, sets := range [][]PackageSourceSet{{compactSet, fullSet}, {fullSet, compactSet}} {
		merged, err := MergePackageSourceSets(sets...)
		if err != nil {
			t.Fatal(err)
		}
		retained, found := merged.Lookup(full.Path())
		if !found || !retained.CanFormat() {
			t.Fatalf(
				"MergePackageSourceSets() retained formatter capability = %t, found = %t",
				found && retained.CanFormat(),
				found,
			)
		}
	}
}

func TestPackageLoadEnvironmentDisablesEveryOrdinaryModuleNetworkRoute(t *testing.T) {
	t.Parallel()

	environment := packageLoadEnvironment(
		PackageLoadOptions{
			Env: []string{
				"GOPROXY=https://proxy.invalid",
				"GONOPROXY=*",
				"GOPRIVATE=*",
				"GOSUMDB=sum.golang.org",
				"GOTOOLCHAIN=auto",
				"GOVCS=*:all",
			},
		},
	)
	values := make(map[string]string, len(environment))
	for _, entry := range environment {
		name, value, found := strings.Cut(entry, "=")
		if found {
			values[name] = value
		}
	}
	want := map[string]string{
		"GOPACKAGESDRIVER": "off",
		"GOPROXY": "off",
		"GONOPROXY": "none",
		"GOSUMDB": "off",
		"GOTOOLCHAIN": "local",
		"GOVCS": "off",
	}
	for name, value := range want {
		if values[name] != value {
			t.Errorf(
				"packageLoadEnvironment() %s = %q, want %q",
				name,
				values[name],
				value,
			)
		}
	}
}

func TestPackageBuildFlagsAreReadOnlyAndCanonical(t *testing.T) {
	t.Parallel()

	flags, err := packageBuildFlags(PackageLoadOptions{BuildTags: []string{"z", "a", "a"}})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(flags, []string{"-mod=readonly", "-tags=a,z"}) {
		t.Fatalf("packageBuildFlags() = %q", flags)
	}

	flags, err = packageBuildFlags(PackageLoadOptions{ModuleMode: ModuleVendor})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(flags, []string{"-mod=vendor"}) {
		t.Fatalf("packageBuildFlags(vendor) = %q", flags)
	}

	for _, options := range
		[]PackageLoadOptions{
			{ModuleMode: ModuleMode("mod")},
			{BuildTags: []string{"two tags"}},
			{BuildTags: []string{""}},
		} {
		if _, err := packageBuildFlags(options); err == nil {
			t.Fatalf("packageBuildFlags() accepted %#v", options)
		}
	}
}

func TestLoadPackageImportGraphIncludesEveryImport(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	for name, contents := range
		map[string]string{
			"go.mod": "module example.com/project\n\ngo 1.26.0\n",
			"dep/dep.go": "package dep\n\nimport \"strings\"\n\n" +
				"//go:noinline\nfunc Value() string { return strings.ToUpper(\"x\") }\n",
			"root/root.go": "package root\n\nimport \"example.com/project/dep\"\n\n" +
				"func Value() string { return dep.Value() }\n",
			"root/root_test.go": "package root\n\nimport \"testing\"\n\n" +
				"func TestValue(*testing.T) {}\n",
		} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	imports, err := loadPackageImportGraph(
		context.Background(),
		PackageLoadOptions{Dir: root, Patterns: []string{"./root"}, Tests: true},
	)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(
		imports["example.com/project/root"],
		[]string{"example.com/project/dep"},
	) ||
		!slices.Equal(imports["example.com/project/dep"], []string{"strings"}) {
		t.Fatalf("imports = %v", imports)
	}
	if _, found := imports["testing"]; found {
		t.Fatalf("imports include test-only dependency testing: %v", imports)
	}
}

func TestLoadPackageImportGraphReturnsLoadErrors(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := loadPackageImportGraph(
		ctx,
		PackageLoadOptions{Dir: t.TempDir(), Patterns: []string{"./..."}},
	);
		!errors.Is(err, context.Canceled) {
		t.Fatalf("canceled load error = %v", err)
	}
	if _, err := loadPackageImportGraph(
		context.Background(),
		PackageLoadOptions{
			Dir: t.TempDir(),
			Patterns: []string{"./..."},
			ModuleMode: "bogus",
		},
	);
		err == nil || !strings.Contains(err.Error(), "unsupported package module mode") {
		t.Fatalf("invalid request error = %v", err)
	}
	if _, err := loadPackageImportGraph(
		context.Background(),
		PackageLoadOptions{
			Dir: filepath.Join(t.TempDir(), "missing"),
			Patterns: []string{"./..."},
		},
	);
		err == nil || !strings.Contains(err.Error(), "load Go package import graph") {
		t.Fatalf("missing directory error = %v", err)
	}
	if _, err := loadPackageImportGraph(
		context.Background(),
		PackageLoadOptions{Dir: t.TempDir(), Patterns: []string{"strings"}, MaxPackages: 1},
	);
		err == nil ||
			!strings.Contains(err.Error(), "package graph exceeds 1-package limit") {
		t.Fatalf("limit error = %v", err)
	}
}

func TestPackageGraphRootsSelectPackagesWithoutTests(t *testing.T) {
	t.Parallel()

	roots := packageGraphRoots(
		[]*packages.Package{
			{PkgPath: "example.com/p", GoFiles: []string{"/m/p/b.go", "/m/p/a.go"}},
			{
				PkgPath: "example.com/p",
				GoFiles: []string{"/m/p/a.go", "/m/p/a_test.go"},
			},
			{
				PkgPath: "command-line-arguments",
				GoFiles: []string{"/m/scripts/release.go"},
			},
			{PkgPath: "example.com/broken"},
		},
	)
	want := []string{"/m/p", "file=/m/scripts/release.go"}
	if !slices.Equal(roots, want) {
		t.Fatalf("packageGraphRoots() = %q, want %q", roots, want)
	}
}
