package analysis

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
	"golang.org/x/tools/go/packages"
)

// TestMissesRecompiledDependency checks the graphs a package session must
// load in full: a test root that reaches an ordinary importer of the
// package under test, when that package has an internal test variant.
func TestMissesRecompiledDependency(t *testing.T) {
	t.Parallel()

	graph := func(recompiled, variant bool) []*packages.Package {
		p := &packages.Package{ID: "p", PkgPath: "p"}
		under := p
		if variant {
			under = &packages.Package{ID: "p [p.test]", PkgPath: "p", ForTest: "p"}
		}
		helper := &packages.Package{
			ID: "helper",
			PkgPath: "helper",
			Imports: map[string]*packages.Package{"p": p},
		}
		if recompiled {
			helper = &packages.Package{
				ID: "helper [p.test]",
				PkgPath: "helper",
				ForTest: "p",
				Imports: map[string]*packages.Package{"p": under},
			}
		}
		external := &packages.Package{
			ID: "p_test [p.test]",
			PkgPath: "p_test",
			ForTest: "p",
			Imports: map[string]*packages.Package{"p": under, "helper": helper},
		}
		return []*packages.Package{p, under, external}
	}
	for _, test := range
		[]struct {
			name string
			recompiled, variant bool
			want bool
		}{
			{
				name: "a full load recompiles helper",
				recompiled: true,
				variant: true,
				want: false,
			},
			{
				name: "a session left helper ordinary",
				recompiled: false,
				variant: true,
				want: true,
			},
			{
				name: "p has no internal test variant",
				recompiled: false,
				variant: false,
				want: false,
			},
		} {
		if got := missesRecompiledDependency(graph(test.recompiled, test.variant));
			got != test.want {
			t.Errorf(
				"%s: missesRecompiledDependency = %t, want %t",
				test.name,
				got,
				test.want,
			)
		}
	}
}

// TestPackageSessionLoadsInFullForANewRecompiledImport adds an import of
// helper, which imports p, to p's external test. A full load recompiles
// helper for p's test when p has internal test files; an import the
// session resolves without tests would not, so the session loads in full.
// Without internal test files nothing is recompiled, but the resolved
// helper still holds its own copy of p, which the reload of p does not
// replace, so the session loads in full there too (DEVELOP-7472).
func TestPackageSessionLoadsInFullForANewRecompiledImport(t *testing.T) {
	t.Parallel()

	for _, internalTest := range []bool{true, false} {
		root := t.TempDir()
		for _, directory := range []string{"p", "helper"} {
			if err := os.MkdirAll(filepath.Join(root, directory), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		writePackageSessionFixture(
			t,
			filepath.Join(root, "go.mod"),
			"module example.com/order\n\ngo 1.26.0\n",
		)
		writePackageSessionFixture(
			t,
			filepath.Join(root, "p", "p.go"),
			"package p\n\nconst P = 1\n",
		)
		if internalTest {
			writePackageSessionFixture(
				t,
				filepath.Join(root, "p", "p_internal_test.go"),
				"package p\n\nconst T = 1\n",
			)
		}
		writePackageSessionFixture(
			t,
			filepath.Join(root, "helper", "helper.go"),
			"package helper\n\nimport \"example.com/order/p\"\n\nconst H = p.P\n",
		)
		external := filepath.Join(root, "p", "p_test.go")
		writePackageSessionFixture(
			t,
			external,
			"package p_test\n\nimport \"example.com/order/p\"\n\nvar _ = p.P\n",
		)
		session := NewPackageSession()
		options := PackageLoadOptions{
			Dir: filepath.Join(root, "p"),
			Patterns: []string{"."},
			Requirement: rules.RequireTypes,
			Tests: true,
			ModuleMode: ModuleReadonly,
		}
		if _, err := session.load(context.Background(), "1.26", options); err != nil {
			t.Fatal(err)
		}
		options.Overlay = map[string][]byte{
			external: []byte(
				"package p_test\n\nimport (\n\t\"example.com/order/helper\"\n\t\"example.com/order/p\"\n)\n\nvar _ = p.P + helper.H\n",
			),
		}
		loaded, err := session.load(context.Background(), "1.26", options)
		if err != nil {
			t.Fatal(err)
		}
		if missesRecompiledDependency(loaded.Packages) {
			t.Errorf(
				"internal test %t: the session's graph left helper ordinary",
				internalTest,
			)
		}
		if _, _, err := packageGraphPaths(loaded.Packages); err != nil {
			t.Errorf("internal test %t: %v", internalTest, err)
		}
		if statistics := session.Statistics(); statistics.FullLoads != 2 {
			t.Errorf(
				"internal test %t: session statistics = %#v, want 2 full loads",
				internalTest,
				statistics,
			)
		}
	}
}
