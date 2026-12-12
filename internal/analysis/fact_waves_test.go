package analysis

import (
	"errors"
	"fmt"
	"go/types"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/tools/go/packages"

	"github.com/faustbrian/glippy/internal/source"
)

func TestPackageFactScheduleIsDependencyFirstAndUnique(t *testing.T) {
	t.Parallel()

	common := completeFactPackage("example.com/common")
	left := completeFactPackage("example.com/left", common)
	right := completeFactPackage("example.com/right", common)
	unsafePackage := completeFactPackage("unsafe")
	cgoPackage := completeFactPackage("C")
	root := completeFactPackage("example.com/root", right, left, unsafePackage, cgoPackage)

	dependencies, roots, err := packageFactSchedule(
		[]*packages.Package{
			{ID: "example.com/root.test", Types: root},
			{ID: "example.com/root", Types: root},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{
		"example.com/common",
		"example.com/left",
		"example.com/right",
		"unsafe",
	};
		!reflect.DeepEqual(dependencies, want) {
		t.Fatalf("dependency schedule = %q, want %q", dependencies, want)
	}
	if want := []string{"example.com/root", "example.com/root.test"};
		!reflect.DeepEqual(roots, want) {
		t.Fatalf("root schedule = %q, want %q", roots, want)
	}
}

func TestPackageFactScheduleRejectsImportCycles(t *testing.T) {
	t.Parallel()

	left := types.NewPackage("example.com/left", "left")
	right := types.NewPackage("example.com/right", "right")
	left.SetImports([]*types.Package{right})
	right.SetImports([]*types.Package{left})
	left.MarkComplete()
	right.MarkComplete()
	_, _, err := packageFactSchedule([]*packages.Package{{ID: "example.com/left", Types: left}})
	if err == nil || !strings.Contains(err.Error(), "import cycle") {
		t.Fatalf("packageFactSchedule() error = %v, want import-cycle refusal", err)
	}
}

func TestPackageFactWavesAreBoundedAndOrdered(t *testing.T) {
	t.Parallel()

	dependencies := make([]string, packageFactWaveSize * 2 + 1)
	for index := range dependencies {
		dependencies[index] = fmt.Sprintf("example.com/dependency/%03d", index)
	}
	waves := packageFactWaves(dependencies, nil)
	if len(waves) != 3 ||
		len(waves[0]) != packageFactWaveSize ||
		len(waves[1]) != packageFactWaveSize ||
		len(waves[2]) != 1 {
		t.Fatalf("package fact waves = %#v", waves)
	}
	flattened := make([]string, 0, len(dependencies))
	for _, wave := range waves {
		if len(wave) == 0 || len(wave) > packageFactWaveSize {
			t.Fatalf("package fact wave size = %d", len(wave))
		}
		flattened = append(flattened, wave...)
	}
	if !reflect.DeepEqual(flattened, dependencies) {
		t.Fatalf("flattened package fact waves = %q, want %q", flattened, dependencies)
	}
	waves[0][0] = "mutated"
	if dependencies[0] == "mutated" {
		t.Fatal("packageFactWaves() retained mutable input storage")
	}
}

func completeFactPackage(path string, imports ...*types.Package) *types.Package {
	pkg := types.NewPackage(path, "fixture")
	pkg.SetImports(imports)
	pkg.MarkComplete()
	return pkg
}

func TestPackageSourceSubsetGuardsReloadedFactRoots(t *testing.T) {
	t.Parallel()

	root := loadPackageAnalyzerCacheBytes(t, "/m/root.go", []byte("package root\n"))
	other := loadPackageAnalyzerCacheBytes(t, "/m/other.go", []byte("package root\n"))
	dependency := loadPackageAnalyzerCacheBytes(t, "/m/dep/dep.go", []byte("package dep\n"))
	changed := loadPackageAnalyzerCacheBytes(
		t,
		"/m/root.go",
		[]byte("package root\n\nvar x int\n"),
	)
	sources := func(files ...*source.File) PackageSourceSet {
		set := PackageSourceSet{files: make(map[string]*source.File, len(files))}
		for _, file := range files {
			set.paths = append(set.paths, file.Path())
			set.files[file.Path()] = file
		}
		return set
	}
	retained := sources(other, root, dependency)
	owners := map[string]string{"/m/root.go": "root", "/m/other.go": "root"}

	subset, err := packageSourceSubset(retained, sources(other, root), owners)
	if err != nil {
		t.Fatal(err)
	}
	if err := validateReloadedPackageFactSources(subset, sources(other, root)); err != nil {
		t.Fatalf("matching reload = %v", err)
	}

	_, err = packageSourceSubset(retained, sources(root), owners)
	if err == nil || !strings.Contains(err.Error(), `lack source "/m/other.go"`) {
		t.Fatalf("missing root file error = %v", err)
	}

	_, err = packageSourceSubset(
		retained,
		sources(
			other,
			root,
			loadPackageAnalyzerCacheBytes(t, "/m/new.go", []byte("package root\n")),
		),
		owners,
	)
	if err == nil || !strings.Contains(err.Error(), `"/m/new.go" was not retained`) {
		t.Fatalf("unretained file error = %v", err)
	}

	subset, err = packageSourceSubset(retained, sources(other, changed), owners)
	if err != nil {
		t.Fatal(err)
	}
	err = validateReloadedPackageFactSources(subset, sources(other, changed))
	if err == nil || !strings.Contains(err.Error(), `"/m/root.go" changed`) {
		t.Fatalf("changed digest error = %v", err)
	}
}

func TestPackageFactWavesAreBoundedBySourceBytes(t *testing.T) {
	t.Parallel()

	dependencies := []string{"a", "b", "c", "huge", "d"}
	sizes := map[string]int64{
		"a": packageFactWaveBytes / 2,
		"b": packageFactWaveBytes / 2,
		"c": 1,
		"huge": packageFactWaveBytes * 2,
		"d": 1,
	}
	want := [][]string{{"a", "b"}, {"c"}, {"huge"}, {"d"}}
	if got := packageFactWaves(dependencies, sizes); !reflect.DeepEqual(got, want) {
		t.Fatalf("package fact waves = %q, want %q", got, want)
	}
}

// TestFactSourceLimitsCountRetainedSourcesOnce covers a wave and a fact
// candidate that read a source the retained set already holds: the limits
// count unique physical sources, so the shared source takes room once.
func TestFactSourceLimitsCountRetainedSourcesOnce(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	rootPath := filepath.Join(directory, "root.go")
	rootInput := []byte("package root\n")
	if err := os.WriteFile(rootPath, rootInput, 0o600); err != nil {
		t.Fatal(err)
	}
	root := loadPackageAnalyzerCacheBytes(t, rootPath, rootInput)
	dependency := loadPackageAnalyzerCacheBytes(t, "/m/dep/dep.go", []byte("package dep\n"))
	retained := PackageSourceSet{
		paths: []string{rootPath},
		files: map[string]*source.File{rootPath: root},
	}
	wave := PackageSourceSet{
		paths: []string{"/m/dep/dep.go", rootPath},
		files: map[string]*source.File{"/m/dep/dep.go": dependency, rootPath: root},
	}
	unique := packageResourceLimits{
		maxSourceFiles: 2,
		maxSourceBytes: root.ByteSize() + dependency.ByteSize(),
	}
	if err := validatePackageFactWaveSources(retained, wave, unique); err != nil {
		t.Fatalf("wave within the unique limits = %v", err)
	}
	below := unique
	below.maxSourceBytes--
	if err := validatePackageFactWaveSources(retained, wave, below); err == nil {
		t.Fatal("wave above the byte limit passed")
	}

	rule := &packageAnalyzerRule{
		dependencyFactFilter: &AnalyzerDependencyFactFilter{
			Identity: "fixture",
			PackageMayExport: func([]AnalyzerDependencyFactSource) (bool, error) {
				return true, nil
			},
		},
	}
	candidate := &packages.Package{
		PkgPath: "example.com/root",
		CompiledGoFiles: []string{rootPath},
	}
	exact := packageResourceLimits{maxSourceFiles: 1, maxSourceBytes: root.ByteSize()}
	if _, _, _, err := rule.inspectDependencyFactCandidate(
		candidate,
		retained,
		retained,
		PackageLoadOptions{},
		exact,
		nil,
	);
		err != nil {
		t.Fatalf("candidate already retained = %v", err)
	}
}

// TestRetainedSourcesAreReservedOnce covers the wave load's collector: a
// retained source read again with the same contents takes no further room
// under limits equal to the unique total, and one read with other contents
// is refused as changed since the earlier load.
func TestRetainedSourcesAreReservedOnce(t *testing.T) {
	t.Parallel()

	rootInput := []byte("package root\n")
	dependencyInput := []byte("package dep\n")
	root := loadPackageAnalyzerCacheBytes(t, "/m/root.go", rootInput)
	retained := PackageSourceSet{
		paths: []string{"/m/root.go"},
		files: map[string]*source.File{"/m/root.go": root},
	}
	collector := newPackageSourceCollector(
		packageResourceLimits{
			maxSourceFiles: 2,
			maxSourceBytes: int64(len(rootInput) + len(dependencyInput)),
		},
		false,
	)
	if err := collector.reserveRetained(retained); err != nil {
		t.Fatal(err)
	}
	if err := collector.admit("/m/root.go", rootInput); err != nil {
		t.Fatalf("retained source read again = %v", err)
	}
	if err := collector.admit("/m/dep/dep.go", dependencyInput); err != nil {
		t.Fatalf("new source within the unique limits = %v", err)
	}
	if err := collector.admit("/m/other.go", []byte("x")); err == nil {
		t.Fatal("source above the unique limits was admitted")
	}
	err := collector.admit("/m/root.go", []byte("package root\n\nvar x int\n"))
	if err == nil || !strings.Contains(err.Error(), "changed since an earlier load") {
		t.Fatalf("changed retained source = %v", err)
	}

	// With room for another file, only the byte limit refuses it.
	bytesOnly := newPackageSourceCollector(
		packageResourceLimits{
			maxSourceFiles: 3,
			maxSourceBytes: int64(len(rootInput) + len(dependencyInput)),
		},
		false,
	)
	if err := bytesOnly.reserveRetained(retained); err != nil {
		t.Fatal(err)
	}
	for path, input := range
		map[string][]byte{"/m/root.go": rootInput, "/m/dep/dep.go": dependencyInput} {
		if err := bytesOnly.admit(path, input); err != nil {
			t.Fatalf("source within the unique limits = %v", err)
		}
	}
	err = bytesOnly.admit("/m/other.go", []byte("x"))
	if limit := packageSourceLimitError("");
		!errors.As(err, &limit) || !strings.Contains(err.Error(), "-byte limit") {
		t.Fatalf("source above the byte limit alone = %v, want a byte-limit refusal", err)
	}
}
