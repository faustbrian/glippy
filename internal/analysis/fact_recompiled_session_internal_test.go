package analysis

import (
	"testing"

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
