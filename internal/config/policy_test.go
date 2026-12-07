package config_test

import (
	"bytes"
	"errors"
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
	parsed, err := config.Parse(
		"policy-complete.toml",
		input,
		config.ParseOptions{KnownRules: []string{"lifecycle/no-init"}},
	)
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
		ForbiddenTypes: []policy.ForbiddenTypePolicy{
			{
				Packages: []string{"example.com/service/{package}/model"},
				Types: []string{"sync.Mutex", "sync.RWMutex"},
				Reason: "models are plain values",
			},
		},
		DeniedModules: []policy.DeniedModulePolicy{
			{
				Module: "github.com/pkg/errors",
				Reason: "use the standard errors package",
				Transitive: true,
			},
		},
		RequiredModules: []policy.RequiredModulePolicy{
			{
				Module: "github.com/faustbrian/go-telemetry",
				Reason: "shared observability",
			},
		},
		PackageLayouts: []policy.PackageLayoutPolicy{
			{
				Pattern: "example.com/service/{package}",
				RequiredFiles: []string{"{package}.go"},
				OptionalFiles: []string{"doc.go"},
				RequiredSubpackages: []string{"model"},
				Subpackages: []string{"storage"},
				Closed: true,
				Contents: []policy.PackageLayoutContentPolicy{
					{
						Files: "{package}.go",
						Require: []string{"// Package {package}"},
						Deny: []string{"database/sql"},
					},
				},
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
		ClassifiedAdapterPackages: []string{
			"example.com/service/internal/adapter/carrier/...",
		},
		IdempotentConsumerPackages: []string{
			"example.com/service/internal/adapter/queue/...",
		},
		IdempotentMutationPackages: []string{
			"example.com/service/internal/adapter/jsonrpc/...",
		},
		OutboxRelayPackages: []string{"example.com/service/internal/outboxrelay"},
		TypedIdentifierPackages: []string{"example.com/service/internal/domain/..."},
		TypedIdentifierAllowedPackages: []string{
			"example.com/service/internal/domain/wire",
		},
		ConstructorOnlyTypes: []string{"example.com/money.Amount"},
		ConstructorOnlyPackages: []string{"example.com/service/internal/domain/..."},
		ConstructorOnlyAllowedPackages: []string{
			"example.com/service/internal/adapter/wire/...",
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
		Promotions: map[string]policy.Promotion{
			"lifecycle/no-init": {
				Version: "1.0.0",
				Evidence: "zero findings across the owned corpus",
			},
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
	promotionRules := config.ParseOptions{KnownRules: []string{"lifecycle/no-init"}}
	promoted := func(evidence string) config.Config {
		t.Helper()
		parsed, err := config.Parse(
			"policy.toml",
			[]byte(
				"version = 1\n[lint.rules]\n\"lifecycle/no-init\" = \"error\"\n" +
					"[lint.policy.promotions.\"lifecycle/no-init\"]\nversion = \"1.0.0\"\n" +
					"evidence = \"" +
					evidence +
					"\"\n",
			),
			promotionRules,
		)
		if err != nil {
			t.Fatal(err)
		}
		return parsed
	}
	if bytes.Equal(promoted("first").CanonicalBytes(), promoted("second").CanonicalBytes()) {
		t.Fatal("promotion evidence did not enter configuration identity")
	}
	if promoted("first").Lint.Policy.IsZero() {
		t.Fatal("a policy with only promotion records is IsZero")
	}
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

func TestParseRequiresPromotionRecordsForExactlyBlockingPolicyRules(t *testing.T) {
	t.Parallel()

	known := config.ParseOptions{
		KnownRules: []string{
			"context/no-background",
			"lifecycle/no-init",
			"nil-error-wrap",
		},
	}
	promotion := "[lint.policy.promotions.\"lifecycle/no-init\"]\n" +
		"version = \"1.0.0\"\nevidence = \"zero findings across the corpus\"\n"
	parsed, err := config.Parse(
		"policy.toml",
		[]byte(
			"version = 1\n[lint.rules]\n\"lifecycle/no-init\" = \"error\"\n" +
				"\"context/no-background\" = \"warn\"\nnil-error-wrap = \"error\"\n" +
				promotion,
		),
		known,
	)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]policy.Promotion{
		"lifecycle/no-init": {
			Version: "1.0.0",
			Evidence: "zero findings across the corpus",
		},
	}
	if !reflect.DeepEqual(parsed.Lint.Policy.Promotions, want) {
		t.Fatalf("Promotions = %#v", parsed.Lint.Policy.Promotions)
	}

	tests := []struct {
		name string
		input string
		want string
	}{
		{
			name: "blocking policy rule without record",
			input: "[lint.rules]\n\"lifecycle/no-init\" = \"error\"\n",
			want: `policy rule "lifecycle/no-init" is set to error and requires a [lint.policy.promotions] record`,
		},
		{
			name: "record for advisory rule",
			input: "[lint.rules]\n\"lifecycle/no-init\" = \"warn\"\n" + promotion,
			want: `promotion for "lifecycle/no-init" requires lint.rules to set it to error`,
		},
		{
			name: "record for unconfigured rule",
			input: promotion,
			want: `promotion for "lifecycle/no-init" requires lint.rules to set it to error`,
		},
		{
			name: "record for unknown rule",
			input: "[lint.policy.promotions.\"lifecycle/no-inti\"]\nversion = \"1.0.0\"\n" +
				"evidence = \"reviewed\"\n",
			want: `unknown lint rule "lifecycle/no-inti" in lint.policy.promotions`,
		},
		{
			name: "record for native rule",
			input: "[lint.rules]\nnil-error-wrap = \"error\"\n" +
				"[lint.policy.promotions.nil-error-wrap]\nversion = \"1.0.0\"\nevidence = \"reviewed\"\n",
			want: `promotion for "nil-error-wrap" names a rule outside the policy group`,
		},
		{
			name: "non-semantic version",
			input: "[lint.rules]\n\"lifecycle/no-init\" = \"error\"\n" +
				"[lint.policy.promotions.\"lifecycle/no-init\"]\nversion = \"v1.0\"\nevidence = \"reviewed\"\n",
			want: `lint.policy: promotion for "lifecycle/no-init" requires a semantic version`,
		},
		{
			name: "blank evidence",
			input: "[lint.rules]\n\"lifecycle/no-init\" = \"error\"\n" +
				"[lint.policy.promotions.\"lifecycle/no-init\"]\nversion = \"1.0.0\"\nevidence = \" \"\n",
			want: `lint.policy: promotion for "lifecycle/no-init" requires non-empty evidence`,
		},
		{
			name: "unknown promotion field",
			input: "[lint.policy.promotions.\"lifecycle/no-init\"]\nversion = \"1.0.0\"\n" +
				"evidence = \"reviewed\"\nstatus = \"blocking\"\n",
			want: "status",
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
					[]byte("version = 1\n" + test.input),
					known,
				)
				if err == nil || !strings.Contains(err.Error(), test.want) {
					t.Fatalf("Parse() error = %v, want %q", err, test.want)
				}
			},
		)
	}

	escalated, err := config.Parse(
		"policy.toml",
		[]byte(
			"version = 1\n[lint]\nwarnings-as-errors = true\n" +
				"[lint.rules]\n\"context/no-background\" = \"warn\"\n",
		),
		known,
	)
	if err != nil || len(escalated.Lint.Policy.Promotions) != 0 {
		t.Fatalf(
			"warning escalation promotion requirement = %#v, %v",
			escalated.Lint.Policy,
			err,
		)
	}

	overridden, err := config.Parse(
		"policy.toml",
		[]byte(
			"version = 1\n[[lint.overrides]]\npaths = [\"cmd/**\"]\n" +
				"[lint.overrides.rules]\n\"lifecycle/no-init\" = \"error\"\n",
		),
		known,
	)
	if err != nil || len(overridden.Lint.Policy.Promotions) != 0 {
		t.Fatalf(
			"path override promotion requirement = %#v, %v",
			overridden.Lint.Policy,
			err,
		)
	}
}

func TestParseRunsRegisteredPolicyValidation(t *testing.T) {
	t.Parallel()

	var validated policy.Policy
	options := config.ParseOptions{
		ValidatePolicy: func(configured policy.Policy) error {
			validated = configured
			if len(configured.Entrypoints) > 1 {
				return errors.New(
					"lint.policy: context/no-background: duplicate entrypoint",
				)
			}
			return nil
		},
	}
	_, err := config.Parse(
		"policy.toml",
		[]byte(
			"version = 1\n[lint.policy]\nentrypoints = [\"example.com/a\", \"example.com/a\"]\n",
		),
		options,
	)
	if err == nil ||
		err.Error() !=
			"policy.toml: lint.policy: context/no-background: duplicate entrypoint" {
		t.Fatalf("Parse() error = %v", err)
	}
	parsed, err := config.Parse(
		"policy.toml",
		[]byte("version = 1\n[lint.policy]\nentrypoints = [\"example.com/a\"]\n"),
		options,
	)
	if err != nil ||
		!reflect.DeepEqual(validated.Entrypoints, []string{"example.com/a"}) ||
		!reflect.DeepEqual(parsed.Lint.Policy.Entrypoints, validated.Entrypoints) {
		t.Fatalf("Parse() = %#v, %v; validated %#v", parsed.Lint.Policy, err, validated)
	}
}
