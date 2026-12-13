package analysis

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

// TestPackageSessionDependencyEditRebuildsFactsAsAColdLoad edits a
// dependency without adding an import. The session rebuilds its effect
// facts, which must equal a cold load's:
//
//   - d.Die calls log.Fatal, which only d imports, so its noreturn comes
//     from the model bound in d's own layer;
//   - w writes d.Default, a package variable of another package;
//   - r has an internal test, a test variant of its own;
//   - the layers' digest and the layers whose nilability they solved.
func TestPackageSessionDependencyEditRebuildsFactsAsAColdLoad(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeDependencyEditFixture(t, root)
	dependency := filepath.Join(root, "d", "d.go")
	options := PackageLoadOptions{
		Dir: root,
		Patterns: []string{"file=" + filepath.Join(root, "r", "r.go")},
		Requirement: rules.RequireControlFlow,
		Tests: true,
		LoadEffectFacts: true,
		LoadNilabilityFacts: true,
		ModuleMode: ModuleReadonly,
	}
	// An editor sends the open document as an overlay, which makes the
	// load parse every dependency from source, so the session can keep
	// the mutable dependencies' sources.
	consumer := filepath.Join(root, "r", "r.go")
	text, err := os.ReadFile(consumer)
	if err != nil {
		t.Fatal(err)
	}
	options.Overlay = map[string][]byte{consumer: text}
	session := NewPackageSession()
	if _, err := session.load(context.Background(), "1.26", options); err != nil {
		t.Fatal(err)
	}
	writePackageSessionFixture(
		t,
		dependency,
		"package d\n\nimport \"log\"\n\nvar Default = new(int)\n\n// Die stops.\nfunc Die() { log.Fatal(\"die\") }\n",
	)
	rebuilt, err := session.load(context.Background(), "1.26", options)
	if err != nil {
		t.Fatal(err)
	}
	if statistics := session.Statistics(); statistics.IncrementalLoads != 1 {
		t.Fatalf("session statistics = %#v, want an incremental rebuild", statistics)
	}
	cold, err := LoadPackages(context.Background(), options)
	if err != nil {
		t.Fatal(err)
	}
	got, want := rebuilt.effectFacts, cold.effectFacts
	if !maps.Equal(got.noReturns, want.noReturns) {
		t.Errorf("noreturns = %v, a cold load's %v", got.noReturns, want.noReturns)
	}
	if !maps.Equal(got.foreignWrittenGlobals, want.foreignWrittenGlobals) ||
		len(want.foreignWrittenGlobals) == 0 {
		t.Errorf(
			"foreign writes = %v, a cold load's %v",
			got.foreignWrittenGlobals,
			want.foreignWrittenGlobals,
		)
	}
	if got.layers != want.layers {
		t.Errorf("layers digest differs from a cold load's")
	}
	if !maps.Equal(got.layerNilability, want.layerNilability) {
		t.Errorf(
			"layer nilability = %v, a cold load's %v",
			got.layerNilability,
			want.layerNilability,
		)
	}
	tested := func(facts *nativeEffectFacts) []string {
		var result []string
		for variant, under := range facts.testVariants {
			result = append(result, variant.Path() + " for " + under)
		}
		slices.Sort(result)
		return result
	}
	if !slices.Equal(tested(got), tested(want)) || len(tested(want)) == 0 {
		t.Errorf("test variants = %q, a cold load's %q", tested(got), tested(want))
	}
	if !slices.ContainsFunc(
		slices.Collect(maps.Keys(want.noReturns)),
		func(identity string) bool {
			return strings.Contains(identity, "m/d.Die(")
		},
	) {
		t.Errorf("a cold load's noreturns %v omit d.Die", want.noReturns)
	}
}

func writeDependencyEditFixture(t *testing.T, root string) {
	for _, directory := range []string{"r", "d", "w"} {
		if err := os.MkdirAll(filepath.Join(root, directory), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writePackageSessionFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/m\n\ngo 1.26.0\n",
	)
	dependency := filepath.Join(root, "d", "d.go")
	writePackageSessionFixture(
		t,
		dependency,
		"package d\n\nimport \"log\"\n\nvar Default = new(int)\n\nfunc Die() { log.Fatal(\"die\") }\n",
	)
	writePackageSessionFixture(
		t,
		filepath.Join(root, "w", "w.go"),
		"package w\n\nimport \"example.com/m/d\"\n\nfunc init() { d.Default = nil }\n",
	)
	writePackageSessionFixture(
		t,
		filepath.Join(root, "r", "r.go"),
		"package r\n\nimport (\n\t\"example.com/m/d\"\n\t_ \"example.com/m/w\"\n)\n\n" +
			"func Use() int {\n\tif d.Default == nil {\n\t\td.Die()\n\t}\n\treturn *d.Default\n}\n",
	)
	writePackageSessionFixture(
		t,
		filepath.Join(root, "r", "r_internal_test.go"),
		"package r\n\nfunc helper() int { return Use() }\n",
	)
}
