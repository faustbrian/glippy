package config_test

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/config"
	"github.com/faustbrian/glippy/internal/policy"
)

func TestParseDecodesEveryLintPolicyKey(t *testing.T) {
	t.Parallel()

	input, err := os.ReadFile(filepath.Join("testdata", "policy-complete.toml"))
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := config.Parse("policy-complete.toml", input, config.ParseOptions{})
	if err != nil {
		t.Fatal(err)
	}
	one := 1
	three := 3
	want := policy.Policy{
		Packages: []policy.PackagePolicy{
			{
				Pattern: "example.com/service/domain/...",
				Layer: "domain",
				Context: "orders",
				AllowImports: []string{
					"example.com/service/infrastructure/approved",
				},
				DenyImports: []string{"example.com/service/infrastructure/..."},
			},
			{
				Pattern: "example.com/service/internal/repository",
				BlockingFunctions: []string{"Repository.Load"},
			},
		},
		Entrypoints: []string{"example.com/service/cmd/service"},
		InitPackages: []string{"example.com/service/internal/runtimeinit"},
		ContextOwners: []string{"example.com/service/internal/requeststate"},
		HTTPTimeoutExceptions: []string{"example.com/service/internal/streaming"},
		Constructors: []policy.ConstructorPolicy{
			{
				Package: "example.com/service/internal/worker",
				Symbols: []string{"New", "Builder.Build"},
			},
		},
		ResourceConstructors: []policy.ResourceConstructorPolicy{
			{
				Package: "example.com/service/internal/pool",
				Symbol: "Open",
				CleanupResult: 1,
				AllowedPackages: []string{"example.com/service/internal/pool"},
			},
		},
		Transactions: []policy.TransactionPolicy{
			{
				Package: "database/sql",
				Symbol: "DB.BeginTx",
				Result: 0,
				RollbackMethod: "Rollback",
			},
		},
		LockSensitiveCalls: []policy.LockSensitiveCallPolicy{
			{
				Package: "example.com/service/internal/callbacks",
				Symbol: "Notify",
				AllowedPackages: []string{"example.com/service/internal/callbacks"},
			},
		},
		SensitiveTypes: []policy.NamedTypePolicy{
			{Package: "example.com/security", Name: "Token"},
		},
		SensitiveSinks: []policy.SensitiveSinkPolicy{
			{
				Package: "log/slog",
				Symbol: "Logger.Log",
				Arguments: []int{2},
				VariadicFrom: &three,
				AllowedPackages: []string{"example.com/service/internal/audit"},
			},
		},
		ForbiddenAPIs: []policy.ForbiddenAPIPolicy{
			{
				Package: "example.com/legacy/backend",
				Symbol: "NewClient",
				Replacement: "example.com/service/internal/adapter.NewClient",
				AllowedPackages: []string{"example.com/service/internal/adapter"},
			},
		},
		BackendClients: []policy.BackendClientPolicy{
			{
				Package: "database/sql",
				AllowedPackages: []string{
					"example.com/service/internal/adapter/sql/...",
				},
			},
		},
		MutableGlobals: []policy.MutableGlobalPolicy{
			{Package: "example.com/service/internal/..."},
		},
		InterfaceProviderPackages: []string{"example.com/service/internal/providers/..."},
		IdempotentMutationPackages: []string{
			"example.com/service/internal/adapter/jsonrpc/...",
		},
		OutboxRelayPackages: []string{"example.com/service/internal/outboxrelay"},
		TypedIdentifierPackages: []string{"example.com/service/internal/domain/..."},
		TypedIdentifierAllowedPackages: []string{
			"example.com/service/internal/domain/wire",
		},
		InterfaceNames: []policy.InterfaceNamePolicy{
			{
				Package: "example.com/service/internal/ports/...",
				RequiredSuffix: "Port",
				AllowedNames: []string{"Compatibility"},
			},
			{
				Package: "example.com/service/internal/handlers/...",
				RequiredPrefix: "Handle",
			},
		},
		MetricLabelTypes: []policy.NamedTypePolicy{
			{Package: "example.com/service/internal/model", Name: "UserID"},
		},
		MetricLabelSinks: []policy.MetricLabelSinkPolicy{
			{
				Package: "example.com/service/internal/metrics",
				Symbol: "Counter.Label",
				Arguments: []int{0},
			},
		},
		MetricLabelNameTypes: []policy.NamedTypePolicy{
			{Package: "example.com/service/internal/request", Name: "MetricName"},
		},
		MetricLabelNameSinks: []policy.MetricLabelSinkPolicy{
			{
				Package: "example.com/service/internal/metrics",
				Symbol: "Counter.LabelName",
				Arguments: []int{0},
			},
		},
		BackendErrorBoundaries: []string{"example.com/service/api/..."},
		BackendErrorSources: []policy.BackendErrorFlowPolicy{
			{Package: "example.com/backend", Symbol: "Client.Load", Result: 1},
		},
		BackendErrorPassthroughs: []policy.BackendErrorPassthroughPolicy{
			{Package: "fmt", Symbol: "Errorf", Result: 0, VariadicFrom: &one},
		},
		GoroutineFanout: []policy.GoroutineFanoutPolicy{
			{Package: "example.com/service/internal/worker/...", MaxStatic: 8},
		},
		Layers: []policy.DirectionPolicy{
			{Name: "domain", MayImport: []string{"shared"}},
			{Name: "infrastructure", MayImport: []string{"domain", "shared"}},
			{Name: "shared"},
		},
		Contexts: []policy.DirectionPolicy{
			{Name: "orders", MayImport: []string{"shared"}},
			{Name: "shared"},
		},
	}
	if !reflect.DeepEqual(parsed.Lint.Policy, want) {
		t.Fatalf("Lint.Policy =\n%#v\nwant\n%#v", parsed.Lint.Policy, want)
	}
}

func TestParseRejectsInvalidLintPolicy(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		policy string
		want string
	}{
		{
			name: "unknown top-level key",
			policy: "[lint.policy]\nentry-points = [\"example.com/cmd\"]\n",
			want: "entry-points",
		},
		{
			name: "unknown nested key",
			policy: "[[lint.policy.transactions]]\npackage = \"database/sql\"\nsymbol = \"DB.Begin\"\n" +
				"result = 0\nrollback_method = \"Rollback\"\n",
			want: "rollback_method",
		},
		{
			name: "go-analysis snake case key",
			policy: "[lint.policy]\ninit_packages = [\"example.com/runtime\"]\n",
			want: "init_packages",
		},
		{
			name: "wrong value type",
			policy: "[lint.policy]\nentrypoints = \"example.com/cmd\"\n",
			want: "policy.toml:3:15: cannot decode TOML string into struct field policy.Policy.Entrypoints",
		},
		{
			name: "reserved adapter roots",
			policy: "[lint.policy]\nadapter-roots = [\"example.com/adapter\"]\n",
			want: "lint.policy: adapter-roots are unsupported without a typed backend client policy",
		},
		{
			name: "allow without deny",
			policy: "[[lint.policy.packages]]\npattern = \"example.com/domain/...\"\nlayer = \"domain\"\n" +
				"allow-imports = [\"example.com/infra/approved\"]\n",
			want: `lint.policy: package policy "example.com/domain/..." allows imports without a deny policy`,
		},
		{
			name: "empty reserved adapter roots",
			policy: "[lint.policy]\nadapter-roots = []\n",
			want: "lint.policy: adapter-roots are unsupported without a typed backend client policy",
		},
		{
			name: "allow without deny or classification",
			policy: "[[lint.policy.packages]]\npattern = \"example.com/domain/...\"\n" +
				"allow-imports = [\"example.com/infra/approved\"]\n",
			want: `lint.policy: package policy "example.com/domain/..." allows imports without a deny policy`,
		},
		{
			name: "no enforceable package policy",
			policy: "[[lint.policy.packages]]\npattern = \"example.com/domain/...\"\n",
			want: `lint.policy: package policy "example.com/domain/..." has no enforceable policy`,
		},
		{
			name: "go-analysis exceptions are not ported",
			policy: "[[lint.policy.exceptions]]\nrule = \"security/no-unsafe\"\n",
			want: "policy.toml:2:3: missing table",
		},
		{
			name: "go-analysis generated policy is not ported",
			policy: "[lint.policy.generated]\nexclude = true\n",
			want: "policy.toml:2:2: missing table",
		},
	}
	for _, test := range tests {
		test := test
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()
				_, err := config.Parse(
					"policy.toml",
					[]byte("version = 1\n" + test.policy),
					config.ParseOptions{},
				)
				if err == nil || !strings.Contains(err.Error(), test.want) {
					t.Fatalf("Parse() error = %v, want %q", err, test.want)
				}
			},
		)
	}
}

func TestLintPolicyEntersIdentityOnlyWhenConfigured(t *testing.T) {
	t.Parallel()

	parse := func(input string) config.Config {
		t.Helper()
		parsed, err := config.Parse(
			"policy.toml",
			[]byte("version = 1\n" + input),
			config.ParseOptions{},
		)
		if err != nil {
			t.Fatal(err)
		}
		return parsed
	}
	withoutTable := parse("")
	emptyTable := parse("[lint.policy]\n")
	emptyLists := parse("[lint.policy]\nentrypoints = []\ncontext-owners = []\n")
	configured := parse("[lint.policy]\nentrypoints = [\"example.com/cmd/a\"]\n")
	changed := parse("[lint.policy]\nentrypoints = [\"example.com/cmd/b\"]\n")

	if !bytes.Equal(withoutTable.CanonicalBytes(), emptyTable.CanonicalBytes()) {
		t.Fatal("an empty [lint.policy] table changed configuration identity")
	}
	if !bytes.Equal(withoutTable.CanonicalBytes(), emptyLists.CanonicalBytes()) {
		t.Fatal("a [lint.policy] table of empty lists changed configuration identity")
	}
	if !bytes.Equal(withoutTable.CanonicalBytes(), config.Defaults().CanonicalBytes()) {
		t.Fatal("an unconfigured policy changed the default configuration identity")
	}
	if bytes.Equal(withoutTable.CanonicalBytes(), configured.CanonicalBytes()) {
		t.Fatal("a configured policy did not enter configuration identity")
	}
	if bytes.Equal(configured.CanonicalBytes(), changed.CanonicalBytes()) {
		t.Fatal("a policy value change did not change configuration identity")
	}
}
