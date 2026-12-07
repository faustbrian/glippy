package policyrules_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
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
		"api/backend-error-boundary",
		"api/forbidden-call",
		"api/interface-naming",
		"api/interface-placement",
		"architecture/forbidden-type-in-package",
		"architecture/import-boundary",
		"architecture/module-dependency-deny",
		"architecture/module-require",
		"architecture/module-require-deny",
		"architecture/package-layout",
		"context/blocking-api-context",
		"context/no-background",
		"context/no-stored-context",
		"domain/constructor-only",
		"domain/typed-identifier",
		"http/client-timeout",
		"http/no-default-client",
		"lifecycle/cleanup-ownership",
		"lifecycle/lock-across-call",
		"lifecycle/no-constructor-goroutine",
		"lifecycle/no-global-goroutine",
		"lifecycle/no-init",
		"lifecycle/no-process-control",
		"lifecycle/transaction-rollback",
		"lifecycle/unbounded-goroutine-fanout",
		"messaging/outbox-only",
		"money/no-float-amount",
		"observability/dynamic-label-name",
		"observability/high-cardinality-label",
		"resilience/classified-adapter-error",
		"resilience/idempotent-consumer",
		"resilience/idempotent-mutation",
		"safety/no-mutable-global",
		"security/no-unsafe",
		"security/sensitive-sink",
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
	// Overlap text is its own paragraph only for rules that declare one.
	if strings.Contains(initMetadata.Documentation, "\n\n\n") {
		t.Fatalf("lifecycle/no-init documentation has an empty overlap paragraph")
	}
	for id, want := range
		map[string]string{
			"domain/typed-identifier": "`typed-identifier-packages` and `typed-identifier-allowed-packages`.",
			"architecture/import-boundary": "`packages`, `backend-clients`, `layers` and `contexts`.",
		} {
		metadata, _ := registry.Metadata(id)
		if !strings.Contains(
			metadata.Documentation,
			"Configured by [lint.policy] " + want,
		) {
			t.Fatalf(
				"%s documentation = %q, want keys %s",
				id,
				metadata.Documentation,
				want,
			)
		}
	}
	backgroundMetadata, _ := registry.Metadata("context/no-background")
	if !strings.Contains(backgroundMetadata.Documentation, "\n\nThe restriction rules") {
		t.Fatalf(
			"context/no-background documentation = %q",
			backgroundMetadata.Documentation,
		)
	}
}

const policyFixture = `package service

import (
	"context"
	"fmt"

	kafka "github.com/faustbrian/go-kafka/v2"
	money "github.com/faustbrian/go-money/v3"
	"log"
	"net/http"
	"strconv"
	"sync"
	"unsafe"
)

type Token string

func publish(producer *kafka.Producer) error { return producer.Publish(context.Background(), "event") }

func consume(consumer *kafka.Consumer) error {
	return consumer.Run(context.Background(), func(context.Context, string) error { return nil })
}

type Client interface{ Call() }

var clients = map[string]int{}

func Load(id string) error { return nil }

func Refuse() error { return &refusal{} }

type refusal struct{}

func (*refusal) Error() string { return "refused" }

func Legacy() {}

func callLegacy() { Legacy() }

func Open() (int, func(), error) { return 0, func() {}, nil }

func useOpen() { _, _, _ = Open() }

var mutex sync.Mutex

func Notify() {}

func locked() {
	mutex.Lock()
	Notify()
	mutex.Unlock()
}

func Fetch() error { return nil }

func LoadAll() error { return fmt.Errorf("load: %w", Fetch()) }

type Tx struct{}

func (Tx) Rollback() error { return nil }

func (Tx) Commit() error { return nil }

func Begin() (Tx, error) { return Tx{}, nil }

func commit() error {
	tx, err := Begin()
	if err != nil {
		return err
	}
	return tx.Commit()
}

type UserID string

func routes(mux *http.ServeMux) {
	mux.HandleFunc("POST /orders", func(http.ResponseWriter, *http.Request) {})
}

func fan() {
	for range 8 {
		go func() {}()
	}
}

func charge(value float64) { _, _ = money.Parse(strconv.FormatFloat(value, 'f', 2, 64)) }

func unbuilt() money.Amount { return money.Amount{} }

func Label(value string) {}

func LabelName(name string) {}

func record(id UserID) {
	Label(string(id))
	LabelName(string(id))
}

func New() *holder {
	go func() {}()
	return &holder{}
}

var client = &http.Client{}

type holder struct{ ctx context.Context }

var started = func() bool { go func() {}(); return true }()

func init() {}

func run() {
	_ = context.Background()
	_ = http.DefaultClient
	_ = unsafe.Sizeof(0)
	fmt.Println(Token("secret"))
	log.Fatal("stop")
}
`

// TestPolicyKeysReachTheirAnalyzers runs every ported rule over one fixture,
// first with a base policy and then with each exempting key set to the
// fixture package, mirroring the go-analysis driver's option mapping.
func TestPolicyKeysReachTheirAnalyzers(t *testing.T) {
	t.Parallel()

	registry := registry(t)
	root := t.TempDir()
	for name, contents := range
		map[string]string{
			"go.mod": "module example.com/service\n\ngo 1.26.0\n\n" +
				"require github.com/faustbrian/go-kafka/v2 v2.0.0\n\n" +
				"require github.com/faustbrian/go-money/v3 v3.0.0\n\n" +
				"replace github.com/faustbrian/go-kafka/v2 => ./kafka\n\n" +
				"replace github.com/faustbrian/go-money/v3 => ./money\n",
			"money/go.mod": "module github.com/faustbrian/go-money/v3\n\ngo 1.26.0\n",
			"money/money.go": "package money\n\nfunc Parse(string) (int, error) { return 0, nil }\n\n" +
				"type Amount struct{ cents int64 }\n",
			"service.go": policyFixture,
			"kafka/go.mod": "module github.com/faustbrian/go-kafka/v2\n\ngo 1.26.0\n",
			"kafka/kafka.go": "package kafka\n\nimport \"context\"\n\ntype Producer struct{}\n\n" +
				"func (*Producer) Publish(context.Context, string) error { return nil }\n\n" +
				"type HandlerFunc func(context.Context, string) error\n\n" +
				"type Consumer struct{}\n\n" +
				"func (*Consumer) Run(context.Context, HandlerFunc) error { return nil }\n",
		} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o700); err != nil {
			t.Fatal(err)
		}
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

	variadicFromZero := 0
	variadicFromOne := 1
	base := func() policy.Policy {
		return policy.Policy{
			TypedIdentifierPackages: []string{"example.com/..."},
			IdempotentMutationPackages: []string{"example.com/service"},
			IdempotentConsumerPackages: []string{"example.com/service"},
			ClassifiedAdapterPackages: []string{"example.com/service"},
			ConstructorOnlyTypes: []string{"github.com/faustbrian/go-money/v3.Amount"},
			GoroutineFanout: []policy.GoroutineFanoutPolicy{
				{Package: "example.com/service", MaxStatic: 4},
			},
			InterfaceProviderPackages: []string{"example.com/service"},
			BackendErrorBoundaries: []string{"example.com/service"},
			BackendErrorSources: []policy.BackendErrorFlowPolicy{
				{Package: "example.com/service", Symbol: "Fetch", Result: 0},
			},
			BackendErrorPassthroughs: []policy.BackendErrorPassthroughPolicy{
				{
					Package: "fmt",
					Symbol: "Errorf",
					Result: 0,
					VariadicFrom: &variadicFromOne,
				},
			},
			LockSensitiveCalls: []policy.LockSensitiveCallPolicy{
				{Package: "example.com/service", Symbol: "Notify"},
			},
			Transactions: []policy.TransactionPolicy{
				{
					Package: "example.com/service",
					Symbol: "Begin",
					Result: 0,
					RollbackMethod: "Rollback",
				},
			},
			MetricLabelTypes: []policy.NamedTypePolicy{
				{Package: "example.com/service", Name: "UserID"},
			},
			MetricLabelSinks: []policy.MetricLabelSinkPolicy{
				{
					Package: "example.com/service",
					Symbol: "Label",
					Arguments: []int{0},
				},
			},
			MetricLabelNameTypes: []policy.NamedTypePolicy{
				{Package: "example.com/service", Name: "UserID"},
			},
			MetricLabelNameSinks: []policy.MetricLabelSinkPolicy{
				{
					Package: "example.com/service",
					Symbol: "LabelName",
					Arguments: []int{0},
				},
			},
			ResourceConstructors: []policy.ResourceConstructorPolicy{
				{Package: "example.com/service", Symbol: "Open", CleanupResult: 1},
			},
			InterfaceNames: []policy.InterfaceNamePolicy{
				{Package: "example.com/service", RequiredSuffix: "Port"},
			},
			ForbiddenAPIs: []policy.ForbiddenAPIPolicy{
				{
					Package: "example.com/service",
					Symbol: "Legacy",
					Replacement: "example.com/service.Modern",
				},
			},
			MutableGlobals: []policy.MutableGlobalPolicy{
				{Package: "example.com/service"},
			},
			DeniedModules: []policy.DeniedModulePolicy{
				{
					Module: "github.com/faustbrian/go-money/v3",
					Reason: "use the monetary types",
				},
			},
			PackageLayouts: []policy.PackageLayoutPolicy{
				{
					Pattern: "example.com/{package}",
					RequiredFiles: []string{"{package}_layout.go"},
				},
			},
			RequiredModules: []policy.RequiredModulePolicy{
				{
					Module: "github.com/faustbrian/go-telemetry",
					Reason: "shared observability",
				},
			},
			ForbiddenTypes: []policy.ForbiddenTypePolicy{
				{
					Packages: []string{"example.com/*"},
					Types: []string{"sync.Mutex"},
					Reason: "services synchronize through channels",
				},
			},
			Layers: []policy.DirectionPolicy{{Name: "domain"}},
			Packages: []policy.PackagePolicy{
				{
					Pattern: "example.com/service",
					BlockingFunctions: []string{"Load"},
				},
				{Pattern: "example.com/other/...", Layer: "domain"},
				{Pattern: "example.com/service", DenyImports: []string{"net/http"}},
			},
			Constructors: []policy.ConstructorPolicy{
				{Package: "example.com/service", Symbols: []string{"New"}},
			},
			SensitiveTypes: []policy.NamedTypePolicy{
				{Package: "example.com/service", Name: "Token"},
			},
			SensitiveSinks: []policy.SensitiveSinkPolicy{
				{
					Package: "fmt",
					Symbol: "Println",
					VariadicFrom: &variadicFromZero,
				},
			},
		}
	}
	everyRule := registry.IDs()
	if got := run(base()); !slices.Equal(got, everyRule) {
		t.Fatalf("base policy rules = %v, want every rule", got)
	}
	for _, test := range
		[]struct {
			name string
			exempt func(*policy.Policy)
			exempted []string
		}{
			{
				name: "entrypoints",
				exempt: func(p *policy.Policy) {
					p.Entrypoints = []string{"example.com/service"}
				},
				exempted: []string{
					"context/no-background",
					"lifecycle/no-process-control",
				},
			},
			{
				name: "context-owners",
				exempt: func(p *policy.Policy) {
					p.ContextOwners = []string{"example.com/service"}
				},
				exempted: []string{"context/no-stored-context"},
			},
			{
				name: "init-packages",
				exempt: func(p *policy.Policy) {
					p.InitPackages = []string{"example.com/service"}
				},
				exempted: []string{"lifecycle/no-init"},
			},
			{
				name: "http-timeout-exceptions",
				exempt: func(p *policy.Policy) {
					p.HTTPTimeoutExceptions = []string{"example.com/service"}
				},
				exempted: []string{"http/client-timeout"},
			},
			{
				name: "sensitive-sinks allowed-packages",
				exempt: func(p *policy.Policy) {
					p.SensitiveSinks[0].AllowedPackages = []string{
						"example.com/service",
					}
				},
				exempted: []string{"security/sensitive-sink"},
			},
			{
				name: "interface-provider-packages",
				exempt: func(p *policy.Policy) {
					p.InterfaceProviderPackages = nil
				},
				exempted: []string{"api/interface-placement"},
			},
			{
				name: "constructors",
				exempt: func(p *policy.Policy) {
					p.Constructors = nil
				},
				exempted: []string{"lifecycle/no-constructor-goroutine"},
			},
			{
				name: "mutable-globals",
				exempt: func(p *policy.Policy) {
					p.MutableGlobals = nil
				},
				exempted: []string{"safety/no-mutable-global"},
			},
			{
				name: "packages blocking-functions",
				exempt: func(p *policy.Policy) {
					p.Packages = slices.Delete(p.Packages, 0, 1)
				},
				exempted: []string{"context/blocking-api-context"},
			},
			{
				name: "interface-names allowed-names",
				exempt: func(p *policy.Policy) {
					p.InterfaceNames[0].AllowedNames = []string{"Client"}
				},
				exempted: []string{"api/interface-naming"},
			},
			{
				name: "forbidden-apis allowed-packages",
				exempt: func(p *policy.Policy) {
					p.ForbiddenAPIs[0].AllowedPackages = []string{
						"example.com/service",
					}
				},
				exempted: []string{"api/forbidden-call"},
			},
			{
				name: "resource-constructors allowed-packages",
				exempt: func(p *policy.Policy) {
					p.ResourceConstructors[0].AllowedPackages = []string{
						"example.com/service",
					}
				},
				exempted: []string{"lifecycle/cleanup-ownership"},
			},
			{
				name: "metric-label-types",
				exempt: func(p *policy.Policy) {
					p.MetricLabelTypes = nil
				},
				exempted: []string{"observability/high-cardinality-label"},
			},
			{
				name: "metric-label-name-sinks",
				exempt: func(p *policy.Policy) {
					p.MetricLabelNameSinks = nil
				},
				exempted: []string{"observability/dynamic-label-name"},
			},
			{
				name: "transactions",
				exempt: func(p *policy.Policy) {
					p.Transactions = nil
				},
				exempted: []string{"lifecycle/transaction-rollback"},
			},
			{
				name: "lock-sensitive-calls allowed-packages",
				exempt: func(p *policy.Policy) {
					p.LockSensitiveCalls[0].AllowedPackages = []string{
						"example.com/service",
					}
				},
				exempted: []string{"lifecycle/lock-across-call"},
			},
			{
				name: "backend-error-boundaries",
				exempt: func(p *policy.Policy) {
					p.BackendErrorBoundaries = nil
				},
				exempted: []string{"api/backend-error-boundary"},
			},
			{
				name: "backend-error-passthroughs",
				exempt: func(p *policy.Policy) {
					p.BackendErrorPassthroughs = nil
				},
				exempted: []string{"api/backend-error-boundary"},
			},
			{
				name: "packages allow-imports",
				exempt: func(p *policy.Policy) {
					p.Packages[2].AllowImports = []string{"net/http"}
				},
				exempted: []string{"architecture/import-boundary"},
			},
			{
				name: "goroutine-fanout max-static",
				exempt: func(p *policy.Policy) {
					p.GoroutineFanout[0].MaxStatic = 8
				},
				exempted: []string{"lifecycle/unbounded-goroutine-fanout"},
			},
			{
				name: "goroutine-fanout package",
				exempt: func(p *policy.Policy) {
					p.GoroutineFanout[0].Package = "example.com/other/..."
				},
				exempted: []string{"lifecycle/unbounded-goroutine-fanout"},
			},
			{
				name: "idempotent-consumer-packages",
				exempt: func(p *policy.Policy) {
					p.IdempotentConsumerPackages = []string{
						"example.com/other/...",
					}
				},
				exempted: []string{"resilience/idempotent-consumer"},
			},
			{
				name: "classified-adapter-packages",
				exempt: func(p *policy.Policy) {
					p.ClassifiedAdapterPackages = []string{
						"example.com/other/...",
					}
				},
				exempted: []string{"resilience/classified-adapter-error"},
			},
			{
				name: "constructor-only-allowed-packages",
				exempt: func(p *policy.Policy) {
					p.ConstructorOnlyAllowedPackages = []string{
						"example.com/service",
					}
				},
				exempted: []string{"domain/constructor-only"},
			},
			{
				name: "idempotent-mutation-packages",
				exempt: func(p *policy.Policy) {
					p.IdempotentMutationPackages = []string{
						"example.com/other/...",
					}
				},
				exempted: []string{"resilience/idempotent-mutation"},
			},
			{
				name: "typed-identifier-allowed-packages",
				exempt: func(p *policy.Policy) {
					p.TypedIdentifierAllowedPackages = []string{
						"example.com/service",
					}
				},
				exempted: []string{"domain/typed-identifier"},
			},
			{
				name: "outbox-relay-packages",
				exempt: func(p *policy.Policy) {
					p.OutboxRelayPackages = []string{"example.com/service"}
				},
				exempted: []string{"messaging/outbox-only"},
			},
			{
				name: "sensitive-types",
				exempt: func(p *policy.Policy) {
					p.SensitiveTypes = nil
				},
				exempted: []string{"security/sensitive-sink"},
			},
			{
				name: "denied-modules module",
				exempt: func(p *policy.Policy) {
					p.DeniedModules[0].Module = "github.com/faustbrian/go-money/v4"
				},
				exempted: []string{
					"architecture/module-dependency-deny",
					"architecture/module-require-deny",
				},
			},
			{
				name: "required-modules module",
				exempt: func(p *policy.Policy) {
					p.RequiredModules[0].Module = "github.com/faustbrian/go-kafka/v2"
				},
				exempted: []string{"architecture/module-require"},
			},
			{
				name: "package-layouts required-files",
				exempt: func(p *policy.Policy) {
					p.PackageLayouts[0].RequiredFiles = []string{"*.go"}
				},
				exempted: []string{"architecture/package-layout"},
			},
			{
				name: "forbidden-types packages",
				exempt: func(p *policy.Policy) {
					p.ForbiddenTypes[0].Packages = []string{
						"example.com/*/model",
					}
				},
				exempted: []string{"architecture/forbidden-type-in-package"},
			},
		} {
		want := slices.DeleteFunc(
			slices.Clone(everyRule),
			func(id string) bool {
				return slices.Contains(test.exempted, id)
			},
		)
		configured := base()
		test.exempt(&configured)
		if got := run(configured); !slices.Equal(got, want) {
			t.Fatalf(
				"%s exempts %v, want only %v exempted",
				test.name,
				got,
				test.exempted,
			)
		}
	}
}

func TestInvalidPolicyKeysAreConfigurationErrorsNamingTheRule(t *testing.T) {
	t.Parallel()

	validate := analysis.PolicyValidator(registry(t))
	for _, test := range
		[]struct {
			ruleID string
			configured policy.Policy
		}{
			{
				"http/client-timeout",
				policy.Policy{HTTPTimeoutExceptions: []string{"a/*"}},
			},
			{
				"safety/no-mutable-global",
				policy.Policy{
					MutableGlobals: []policy.MutableGlobalPolicy{
						{Package: "a/..."},
						{Package: "a/b"},
					},
				},
			},
			{
				"context/blocking-api-context",
				policy.Policy{
					Packages: []policy.PackagePolicy{
						{
							Pattern: "a",
							BlockingFunctions: []string{"bad symbol"},
						},
					},
				},
			},
			{
				"api/forbidden-call",
				policy.Policy{
					ForbiddenAPIs: []policy.ForbiddenAPIPolicy{
						{Package: "a", Symbol: "F"},
					},
				},
			},
			{
				"architecture/forbidden-type-in-package",
				policy.Policy{
					ForbiddenTypes: []policy.ForbiddenTypePolicy{
						{
							Packages: []string{"a"},
							Types: []string{"sync.Mutex"},
						},
					},
				},
			},
			{
				"architecture/module-dependency-deny",
				policy.Policy{
					DeniedModules: []policy.DeniedModulePolicy{{Module: "a"}},
				},
			},
			{
				"architecture/package-layout",
				policy.Policy{
					PackageLayouts: []policy.PackageLayoutPolicy{
						{Pattern: "a"},
					},
				},
			},
			{
				"architecture/module-require",
				policy.Policy{
					RequiredModules: []policy.RequiredModulePolicy{
						{Module: "a"},
					},
				},
			},
			{
				"api/interface-naming",
				policy.Policy{
					InterfaceNames: []policy.InterfaceNamePolicy{
						{Package: "a"},
					},
				},
			},
			{
				"lifecycle/cleanup-ownership",
				policy.Policy{
					ResourceConstructors: []policy.ResourceConstructorPolicy{
						{Package: "a", Symbol: "Open", CleanupResult: -1},
					},
				},
			},
			{
				"observability/high-cardinality-label",
				policy.Policy{
					MetricLabelSinks: []policy.MetricLabelSinkPolicy{
						{Package: "a", Symbol: "L"},
					},
				},
			},
			{
				"observability/dynamic-label-name",
				policy.Policy{
					MetricLabelNameSinks: []policy.MetricLabelSinkPolicy{
						{Package: "a", Symbol: "L"},
					},
				},
			},
			{
				"lifecycle/transaction-rollback",
				policy.Policy{
					Transactions: []policy.TransactionPolicy{
						{Package: "a", Symbol: "Begin", Result: -1},
					},
				},
			},
			{
				"lifecycle/lock-across-call",
				policy.Policy{
					LockSensitiveCalls: []policy.LockSensitiveCallPolicy{
						{Package: "a"},
					},
				},
			},
			{
				"api/backend-error-boundary",
				policy.Policy{
					BackendErrorSources: []policy.BackendErrorFlowPolicy{
						{Package: "a", Symbol: "F", Result: -1},
					},
				},
			},
			{
				"api/backend-error-boundary",
				policy.Policy{
					BackendErrorPassthroughs: []policy.BackendErrorPassthroughPolicy{
						{Package: "fmt", Symbol: "Errorf"},
					},
				},
			},
			{
				"architecture/import-boundary",
				policy.Policy{
					Layers: []policy.DirectionPolicy{
						{Name: "a", MayImport: []string{"b"}},
						{Name: "b", MayImport: []string{"a"}},
					},
				},
			},
			{
				"architecture/import-boundary",
				policy.Policy{
					Contexts: []policy.DirectionPolicy{{Name: "Bad Name"}},
				},
			},
			{
				"architecture/import-boundary",
				policy.Policy{
					BackendClients: []policy.BackendClientPolicy{
						{Package: "a/*", AllowedPackages: []string{"b"}},
					},
				},
			},
			{
				"lifecycle/unbounded-goroutine-fanout",
				policy.Policy{
					GoroutineFanout: []policy.GoroutineFanoutPolicy{
						{Package: "a", MaxStatic: 2000},
					},
				},
			},
			{
				"resilience/idempotent-consumer",
				policy.Policy{IdempotentConsumerPackages: []string{"a/*"}},
			},
			{
				"resilience/idempotent-mutation",
				policy.Policy{IdempotentMutationPackages: []string{"a/*"}},
			},
			{
				"resilience/classified-adapter-error",
				policy.Policy{ClassifiedAdapterPackages: []string{"a/*"}},
			},
			{
				"domain/constructor-only",
				policy.Policy{ConstructorOnlyTypes: []string{"Amount"}},
			},
			{
				"domain/typed-identifier",
				policy.Policy{
					TypedIdentifierPackages: []string{"a/..."},
					TypedIdentifierAllowedPackages: []string{"b"},
				},
			},
			{
				"messaging/outbox-only",
				policy.Policy{OutboxRelayPackages: []string{"example.com/*"}},
			},
			{
				"api/interface-placement",
				policy.Policy{InterfaceProviderPackages: []string{"a/...", "a/b"}},
			},
			{
				"lifecycle/no-constructor-goroutine",
				policy.Policy{
					Constructors: []policy.ConstructorPolicy{{Package: "a"}},
				},
			},
			{
				"security/sensitive-sink",
				policy.Policy{
					SensitiveSinks: []policy.SensitiveSinkPolicy{
						{Package: "fmt", Symbol: "Println"},
					},
				},
			},
		} {
		err := validate(test.configured)
		var policyError *analysis.PolicyError
		if !errors.As(err, &policyError) || policyError.RuleID != test.ruleID {
			t.Fatalf("PolicyValidator(%s) error = %v", test.ruleID, err)
		}
	}
}

// TestTransitiveDeniedModulesSeeBodyOnlyImports covers a dependency that
// uses a denied module only in the body of a function that is not inlined.
// Export data omits that import, so the finding depends on the import graph
// Glippy loads for the rule.
func TestTransitiveDeniedModulesSeeBodyOnlyImports(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	for name, contents := range
		map[string]string{
			"go.mod": "module example.com/service\n\ngo 1.26.0\n\n" +
				"require legacy.example/errors v1.0.0\n\n" +
				"replace legacy.example/errors => ./legacy\n",
			"legacy/go.mod": "module legacy.example/errors\n\ngo 1.26.0\n",
			"legacy/errors.go": "package errors\n\nfunc New(string) error { return nil }\n",
			"client/client.go": "package client\n\nimport \"legacy.example/errors\"\n\n" +
				"//go:noinline\nfunc Call() { _ = errors.New(\"x\") }\n",
			"service.go": "package service\n\nimport \"example.com/service/client\"\n\n" +
				"func Run() { client.Call() }\n",
			"service_internal_test.go": "package service\n\nimport \"testing\"\n\n" +
				"func TestRun(*testing.T) { Run() }\n",
			"scripts/release.go": "//go:build ignore\n\npackage main\n\n" +
				"import (\n\t\"fmt\"\n\n\t\"example.com/service/client\"\n)\n\n" +
				"func main() { client.Call(); fmt.Println() }\n",
		} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name), []byte(contents), 0o600);
			err != nil {
			t.Fatal(err)
		}
	}
	run := func(transitive bool, patterns ...string) []string {
		t.Helper()
		result, err := analysis.RunPackages(
			context.Background(),
			registry(t),
			analysis.RunOptions{
				Presets: []rules.Preset{},
				Overrides: map[string]rules.Severity{
					"architecture/module-dependency-deny": rules.SeverityWarn,
				},
				Policy: policy.Policy{
					DeniedModules: []policy.DeniedModulePolicy{
						{
							Module: "legacy.example/errors",
							Reason: "use the standard errors package",
							Transitive: transitive,
						},
					},
				},
			},
			analysis.PackageLoadOptions{
				Dir: root,
				Patterns: patterns,
				Tests: true,
				ModuleMode: analysis.ModuleReadonly,
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		var messages []string
		for _, file := range result.Files {
			for _, diagnostic := range file.Diagnostics {
				messages = append(messages, diagnostic.Message)
			}
		}
		return messages
	}
	want := "architecture/module-dependency-deny: example.com/service/client brings in " +
		"denied module legacy.example/errors through example.com/service/client -> " +
		"legacy.example/errors: use the standard errors package"
	if got := run(true, "."); !slices.Equal(got, []string{want}) {
		t.Fatalf("transitive messages = %q, want %q", got, want)
	}
	// A test-file input loads only the augmented test variant, which owns
	// the production file; its transitive finding must not be lost.
	testFile := "file=" + filepath.Join(root, "service_internal_test.go")
	if got := run(true, testFile); !slices.Equal(got, []string{want}) {
		t.Fatalf("test-file input messages = %q, want %q", got, want)
	}
	// A program tagged ignore is built from its named file; a directory
	// pattern selects nothing for it.
	release := "file=" + filepath.Join(root, "scripts", "release.go")
	if got := run(true, release); !slices.Equal(got, []string{want}) {
		t.Fatalf("ignore-tagged program messages = %q, want %q", got, want)
	}
	if got := run(false, "."); len(got) != 0 {
		t.Fatalf("direct-only messages = %q, want none", got)
	}
}

// TestPolicyRulesAnalyzeCgoPackages covers a package with a cgo file. The
// policy analyzers that build SSA from their pass need every compiled file, or
// the package's cgo variables have no SSA member and the analyzer panics.
// Findings in a file that imports C are reported at their positions in that
// file, also after a rewritten C reference on the same line, while findings
// in cgo's own generated code, such as the float Amount field of the Go type
// cgo generates for struct ledger, are not.
func TestPolicyRulesAnalyzeCgoPackages(t *testing.T) {
	t.Parallel()

	compiler, err := exec.Command("go", "env", "CC").Output()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := exec.LookPath(strings.Fields(string(compiler) + " cc")[0]); err != nil {
		t.Skipf("cgo needs a C compiler: %v", err)
	}
	root := t.TempDir()
	for name, contents := range
		map[string]string{
			"go.mod": "module example.com/cg\n\ngo 1.26.0\n\n" +
				"require github.com/faustbrian/go-money/v3 v3.0.0\n\n" +
				"replace github.com/faustbrian/go-money/v3 => ./money\n",
			"money/go.mod": "module github.com/faustbrian/go-money/v3\n\ngo 1.26.0\n",
			"money/money.go": "package money\n\nfunc Parse(string) (int, error) { return 0, nil }\n",
			"svc/a.go": "package svc\n\nimport \"github.com/faustbrian/go-money/v3\"\n\n" +
				"type Invoice struct{ Amount float64 }\n\n" +
				"func Fetch() error { _, err := money.Parse(\"1\"); return err }\n\n" +
				"func Load() error { return Fetch() }\n",
			"svc/c.go": "package svc\n\n/*\nstatic int one(void) { return 1; }\n" +
				"struct ledger { double Amount; };\n*/\n" +
				"import \"C\"\n\nvar Y = C.one()\n\nvar Ledger C.struct_ledger\n\n" +
				"type Refund struct{ Amount float64 }\n\n" +
				"func LoadC() error { _ = C.one(); return Fetch() }\n",
		} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name), []byte(contents), 0o600);
			err != nil {
			t.Fatal(err)
		}
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry(t),
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"api/backend-error-boundary": rules.SeverityWarn,
				"money/no-float-amount": rules.SeverityWarn,
			},
			Policy: policy.Policy{
				BackendErrorBoundaries: []string{"example.com/cg/svc"},
				BackendErrorSources: []policy.BackendErrorFlowPolicy{
					{Package: "example.com/cg/svc", Symbol: "Fetch", Result: 0},
				},
			},
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./svc"},
			ModuleMode: analysis.ModuleReadonly,
			Env: append(os.Environ(), "CGO_ENABLED=1", "GOENV=off"),
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	var reported []string
	for _, file := range result.Files {
		contents, err := os.ReadFile(file.Path)
		if err != nil {
			t.Fatal(err)
		}
		for _, diagnostic := range file.Diagnostics {
			line := 1 + bytes.Count(contents[:diagnostic.Range.Start], []byte("\n"))
			reported = append(
				reported,
				fmt.Sprintf(
					"%s:%d %s %q",
					filepath.Base(file.Path),
					line,
					diagnostic.RuleID,
					contents[diagnostic.Range.Start:diagnostic.Range.End],
				),
			)
		}
	}
	want := []string{
		`a.go:5 money/no-float-amount "Amount"`,
		`a.go:9 api/backend-error-boundary "return Fetch()"`,
		`c.go:13 money/no-float-amount "Amount"`,
		`c.go:15 api/backend-error-boundary "return Fetch()"`,
	}
	if !slices.Equal(reported, want) {
		t.Fatalf("cgo package findings = %q, want %q", reported, want)
	}
}
