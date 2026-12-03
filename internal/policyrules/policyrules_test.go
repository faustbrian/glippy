package policyrules_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/policy"
	"github.com/faustbrian/glippy/internal/policyrules"
	"github.com/faustbrian/glippy/internal/rules"
)

func registry(t *testing.T) *rules.Registry {
	t.Helper()
	ported, err := policyrules.Rules()
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(ported...)
	if err != nil {
		t.Fatal(err)
	}
	return registry
}

func TestRulesKeepGoAnalysisIDsAndPolicyMetadata(t *testing.T) {
	t.Parallel()

	registry := registry(t)
	want := []string{
		"context/no-background",
		"context/no-stored-context",
		"http/no-default-client",
		"lifecycle/no-global-goroutine",
		"lifecycle/no-init",
		"lifecycle/no-process-control",
		"security/no-unsafe",
	}
	if got := registry.IDs(); !slices.Equal(got, want) {
		t.Fatalf("IDs() = %v, want %v", got, want)
	}
	for _, id := range want {
		metadata, _ := registry.Metadata(id)
		if !slices.Equal(metadata.Presets, []rules.Preset{rules.PresetPolicy}) ||
			metadata.DefaultSeverity != rules.SeverityWarn ||
			metadata.Requirement != rules.RequireTypes ||
			!metadata.RunOnGenerated ||
			len(metadata.Options) != 0 ||
			!strings.Contains(metadata.Documentation, "[lint.policy]") {
			t.Fatalf("%s metadata = %#v", id, metadata)
		}
	}
	unsafeMetadata, _ := registry.Metadata("security/no-unsafe")
	if unsafeMetadata.Categories[0] != rules.CategorySafety {
		t.Fatalf("security/no-unsafe categories = %v", unsafeMetadata.Categories)
	}
	initMetadata, _ := registry.Metadata("lifecycle/no-init")
	if !strings.Contains(
		initMetadata.Documentation,
		"Configured by [lint.policy] `init-packages`.",
	) {
		t.Fatalf("lifecycle/no-init documentation = %q", initMetadata.Documentation)
	}
}

const policyFixture = `package service

import (
	"context"
	"log"
	"net/http"
	"unsafe"
)

type holder struct{ ctx context.Context }

var started = func() bool { go func() {}(); return true }()

func init() {}

func run() {
	_ = context.Background()
	_ = http.DefaultClient
	_ = unsafe.Sizeof(0)
	log.Fatal("stop")
}
`

// TestPolicyKeysReachTheirAnalyzers runs every ported rule over one fixture,
// first with an empty policy and then with each exempting key set to the
// fixture package, mirroring the go-analysis driver's option mapping.
func TestPolicyKeysReachTheirAnalyzers(t *testing.T) {
	t.Parallel()

	registry := registry(t)
	root := t.TempDir()
	for name, contents := range
		map[string]string{
			"go.mod": "module example.com/service\n\ngo 1.26.0\n",
			"service.go": policyFixture,
		} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(contents), 0o600);
			err != nil {
			t.Fatal(err)
		}
	}
	overrides := make(map[string]rules.Severity)
	for _, id := range registry.IDs() {
		overrides[id] = rules.SeverityWarn
	}
	run := func(configured policy.Policy) []string {
		t.Helper()
		result, err := analysis.RunPackages(
			context.Background(),
			registry,
			analysis.RunOptions{
				Presets: []rules.Preset{},
				Overrides: overrides,
				Policy: configured,
			},
			analysis.PackageLoadOptions{
				Dir: root,
				Patterns: []string{"."},
				ModuleMode: analysis.ModuleReadonly,
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		if len(result.LoadDiagnostics) != 0 || len(result.SourceProblems) != 0 {
			t.Fatalf("RunPackages() problems = %#v", result)
		}
		var reported []string
		for _, file := range result.Files {
			for _, diagnostic := range file.Diagnostics {
				if !strings.HasPrefix(
					diagnostic.Message,
					diagnostic.RuleID + ": ",
				) {
					t.Fatalf(
						"message %q does not carry its rule ID",
						diagnostic.Message,
					)
				}
				reported = append(reported, diagnostic.RuleID)
			}
		}
		slices.Sort(reported)
		return slices.Compact(reported)
	}

	if got := run(policy.Policy{}); !slices.Equal(got, registry.IDs()) {
		t.Fatalf("empty policy rules = %v, want every rule", got)
	}
	everyRule := registry.IDs()
	for _, test := range
		[]struct {
			name string
			exempt policy.Policy
			exempted []string
		}{
			{
				name: "entrypoints",
				exempt: policy.Policy{Entrypoints: []string{"example.com/service"}},
				exempted: []string{
					"context/no-background",
					"lifecycle/no-process-control",
				},
			},
			{
				name: "context-owners",
				exempt: policy.Policy{
					ContextOwners: []string{"example.com/service"},
				},
				exempted: []string{"context/no-stored-context"},
			},
			{
				name: "init-packages",
				exempt: policy.Policy{
					InitPackages: []string{"example.com/service"},
				},
				exempted: []string{"lifecycle/no-init"},
			},
		} {
		want := slices.DeleteFunc(
			slices.Clone(everyRule),
			func(id string) bool {
				return slices.Contains(test.exempted, id)
			},
		)
		if got := run(test.exempt); !slices.Equal(got, want) {
			t.Fatalf(
				"%s exempts %v, want only %v exempted",
				test.name,
				got,
				test.exempted,
			)
		}
	}
}
