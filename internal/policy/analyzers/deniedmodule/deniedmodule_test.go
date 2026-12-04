package deniedmodule_test

import (
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"

	"github.com/faustbrian/glippy/internal/policy"
	"github.com/faustbrian/glippy/internal/policy/analyzers/deniedmodule"
)

func TestAnalyzerReportsImportsThatBringInDeniedModules(t *testing.T) {
	t.Parallel()

	analyzer, err := deniedmodule.New(
		[]policy.DeniedModulePolicy{
			{
				Module: "legacy.example/errors",
				Reason: " use the standard errors package ",
			},
			{Module: "unused.example/module", Reason: "never imported"},
			{Module: "other.example/m/v2", Reason: "retired"},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	analysistest.Run(
		t,
		analysistest.TestData(),
		analyzer,
		"example.com/app/service",
		"vendor.example/clean",
	)
}

// TestAnalyzerReportsTransitiveDeniedModules covers transitive entries: an
// import whose dependencies reach a denied module is reported with the
// shortest chain, once per module it reaches, including from a package of
// another denied module; a direct import is reported once as before; and
// neither a prefix-sharing module, the next major version, nor a module
// whose entry is not transitive is reported.
func TestAnalyzerReportsTransitiveDeniedModules(t *testing.T) {
	t.Parallel()

	analyzer, err := deniedmodule.New(
		[]policy.DeniedModulePolicy{
			{
				Module: "legacy.example/errors",
				Reason: "use the standard errors package",
				Transitive: true,
			},
			{Module: "other.example/m/v2", Reason: "retired"},
			{Module: "retired.example/log", Reason: "use log/slog", Transitive: true},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	analysistest.Run(t, analysistest.TestData(), analyzer, "example.com/app/transitive")
}

func TestAnalyzerWithoutPolicyReportsNothing(t *testing.T) {
	t.Parallel()

	analyzer, err := deniedmodule.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	analysistest.Run(t, analysistest.TestData(), analyzer, "vendor.example/client")
}

func TestNewRejectsInvalidPolicy(t *testing.T) {
	t.Parallel()

	valid := policy.DeniedModulePolicy{Module: "example.com/a", Reason: "reason"}
	for _, test := range
		[]struct {
			entry policy.DeniedModulePolicy
			want string
		}{
			{
				policy.DeniedModulePolicy{Module: ".", Reason: "r"},
				"must be a module path",
			},
			{
				policy.DeniedModulePolicy{Module: "../x", Reason: "r"},
				"must be a module path",
			},
			{
				policy.DeniedModulePolicy{
					Module: "github.com/pkg/errors@v0.9.1",
					Reason: "r",
				},
				"must be a module path",
			},
			{policy.DeniedModulePolicy{Reason: "r"}, `module "" must be a module path`},
			{
				policy.DeniedModulePolicy{Module: "example.com/b/", Reason: "r"},
				"must be a module path",
			},
			{
				policy.DeniedModulePolicy{Module: "/example.com/b", Reason: "r"},
				"must be a module path",
			},
			{
				policy.DeniedModulePolicy{Module: "example.com/b/...", Reason: "r"},
				"must be a module path",
			},
			{
				policy.DeniedModulePolicy{Module: "example.com/*", Reason: "r"},
				"must be a module path",
			},
			{
				policy.DeniedModulePolicy{Module: " example.com/b", Reason: "r"},
				"must be a module path",
			},
			{
				policy.DeniedModulePolicy{Module: `example.com\b`, Reason: "r"},
				"must be a module path",
			},
			{
				policy.DeniedModulePolicy{Module: "example.com/b", Reason: " "},
				"reason is required",
			},
			{
				policy.DeniedModulePolicy{Module: "example.com/a/sub", Reason: "r"},
				`module "example.com/a/sub" overlaps denied module "example.com/a"`,
			},
			{
				policy.DeniedModulePolicy{Module: "example.com", Reason: "r"},
				`module "example.com" overlaps denied module "example.com/a"`,
			},
			{
				policy.DeniedModulePolicy{Module: "example.com/a", Reason: "r"},
				"overlaps denied module",
			},
		} {
		_, err := deniedmodule.New([]policy.DeniedModulePolicy{valid, test.entry})
		if err == nil ||
			!strings.HasPrefix(err.Error(), "denied-modules entry 1: ") ||
			!strings.Contains(err.Error(), test.want) {
			t.Fatalf("New(%#v) error = %v, want %q", test.entry, err, test.want)
		}
	}
	if _, err := deniedmodule.New(
		[]policy.DeniedModulePolicy{valid, {Module: "example.com/ab", Reason: "r"}},
	);
		err != nil {
		t.Fatalf("New(sibling prefix) = %v", err)
	}
	if _, err := deniedmodule.New(
		[]policy.DeniedModulePolicy{valid, {Module: "example.com/a/v2", Reason: "r"}},
	);
		err != nil {
		t.Fatalf("New(next major version) = %v", err)
	}
	if _, err := deniedmodule.New(make([]policy.DeniedModulePolicy, 1025));
		err == nil || err.Error() != "denied-modules accepts at most 1024 entries" {
		t.Fatalf("New(1025 entries) error = %v", err)
	}
}

func TestRuleMetadataIsValid(t *testing.T) {
	t.Parallel()

	if err := deniedmodule.Rule.Validate(); err != nil {
		t.Fatal(err)
	}
}
