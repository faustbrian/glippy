package policyrules

import (
	"path/filepath"
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"

	"github.com/faustbrian/glippy/internal/policy"
)

// TestImportBoundaryPolicyReproducesUpstreamFindings expresses the upstream
// analyzer test's options as [lint.policy] and runs the copied fixtures
// through newImportBoundary, so the packages, backend-clients, layers, and
// contexts mapping must yield exactly the upstream diagnostics.
func TestImportBoundaryPolicyReproducesUpstreamFindings(t *testing.T) {
	t.Parallel()

	classified := func(pattern, layer, context string) policy.PackagePolicy {
		return policy.PackagePolicy{Pattern: pattern, Layer: layer, Context: context}
	}
	analyzer, err := newImportBoundary(
		policy.Policy{
			BackendClients: []policy.BackendClientPolicy{
				{
					Package: "arch/backend/...",
					AllowedPackages: []string{"arch/adapter/..."},
				},
			},
			Packages: []policy.PackagePolicy{
				classified("arch/aliasuse/...", "application", "orders"),
				classified("arch/application/...", "application", "orders"),
				classified("arch/catalog/...", "domain", "catalog"),
				classified("arch/contextonly/...", "", "orders"),
				{
					Pattern: "arch/domain/...",
					Context: "orders",
					DenyImports: []string{"arch/infra/..."},
					AllowImports: []string{"arch/infra/approved"},
				},
				classified("arch/infra/...", "infrastructure", "orders"),
				classified("arch/layeronly/...", "application", ""),
				classified("arch/shared/...", "shared", "shared"),
			},
			Layers: []policy.DirectionPolicy{
				{Name: "application", MayImport: []string{"domain", "shared"}},
				{Name: "domain", MayImport: []string{"shared"}},
				{
					Name: "infrastructure",
					MayImport: []string{"application", "domain", "shared"},
				},
				{Name: "shared"},
			},
			Contexts: []policy.DirectionPolicy{
				{Name: "orders", MayImport: []string{"shared"}},
				{Name: "catalog", MayImport: []string{"shared"}},
				{Name: "shared"},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	testdata, err := filepath.Abs(
		filepath.Join(
			"..",
			"policy",
			"upstream",
			"analyzers",
			"importboundary",
			"testdata",
		),
	)
	if err != nil {
		t.Fatal(err)
	}
	analysistest.Run(
		t,
		testdata,
		analyzer,
		"arch/aliasuse",
		"arch/adapter",
		"arch/application",
		"arch/backendconsumer",
		"arch/contextonly",
		"arch/domain",
		"arch/layeronly",
		"arch/shared",
		"arch/unclassified",
	)
}
