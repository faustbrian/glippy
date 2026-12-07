// Package policy holds the typed organization policy that configures the
// policy rule group (ADR 0023). The fields of the ported rules mirror the
// go-analysis v1 YAML schema field for field, with snake_case keys spelled in
// kebab-case to match the rest of .glippy.toml; native policy rules add fields
// of their own.
package policy

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// semanticVersionPattern is the go-analysis promotion version grammar.
var semanticVersionPattern = regexp.MustCompile(
	`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`,
)

// Policy is the [lint.policy] table. Package values are exact import paths or
// trailing "/..." package trees, except that the native structural fields take
// PackagePattern values. Each rule reads only the fields it owns;
// configuring a field does not enable a rule.
type Policy struct {
	Packages []PackagePolicy `toml:"packages" json:"packages,omitempty"`
	Entrypoints []string `toml:"entrypoints" json:"entrypoints,omitempty"`
	InitPackages []string `toml:"init-packages" json:"init_packages,omitempty"`
	ContextOwners []string `toml:"context-owners" json:"context_owners,omitempty"`
	HTTPTimeoutExceptions []string `toml:"http-timeout-exceptions" json:"http_timeout_exceptions,omitempty"`
	Constructors []ConstructorPolicy `toml:"constructors" json:"constructors,omitempty"`
	ResourceConstructors []ResourceConstructorPolicy `toml:"resource-constructors" json:"resource_constructors,omitempty"`
	Transactions []TransactionPolicy `toml:"transactions" json:"transactions,omitempty"`
	LockSensitiveCalls []LockSensitiveCallPolicy `toml:"lock-sensitive-calls" json:"lock_sensitive_calls,omitempty"`
	SensitiveTypes []NamedTypePolicy `toml:"sensitive-types" json:"sensitive_types,omitempty"`
	SensitiveSinks []SensitiveSinkPolicy `toml:"sensitive-sinks" json:"sensitive_sinks,omitempty"`
	ForbiddenAPIs []ForbiddenAPIPolicy `toml:"forbidden-apis" json:"forbidden_apis,omitempty"`
	ForbiddenTypes []ForbiddenTypePolicy `toml:"forbidden-types" json:"forbidden_types,omitempty"`
	PackageLayouts []PackageLayoutPolicy `toml:"package-layouts" json:"package_layouts,omitempty"`
	DeniedModules []DeniedModulePolicy `toml:"denied-modules" json:"denied_modules,omitempty"`
	RequiredModules []RequiredModulePolicy `toml:"required-modules" json:"required_modules,omitempty"`
	BackendClients []BackendClientPolicy `toml:"backend-clients" json:"backend_clients,omitempty"`
	MutableGlobals []MutableGlobalPolicy `toml:"mutable-globals" json:"mutable_globals,omitempty"`
	InterfaceProviderPackages []string `toml:"interface-provider-packages" json:"interface_provider_packages,omitempty"`
	ClassifiedAdapterPackages []string `toml:"classified-adapter-packages" json:"classified_adapter_packages,omitempty"`
	IdempotentConsumerPackages []string `toml:"idempotent-consumer-packages" json:"idempotent_consumer_packages,omitempty"`
	IdempotentMutationPackages []string `toml:"idempotent-mutation-packages" json:"idempotent_mutation_packages,omitempty"`
	OutboxRelayPackages []string `toml:"outbox-relay-packages" json:"outbox_relay_packages,omitempty"`
	TypedIdentifierPackages []string `toml:"typed-identifier-packages" json:"typed_identifier_packages,omitempty"`
	TypedIdentifierAllowedPackages []string `toml:"typed-identifier-allowed-packages" json:"typed_identifier_allowed_packages,omitempty"`
	// ConstructorOnlyTypes lists governed types as import/path.Name.
	ConstructorOnlyTypes []string `toml:"constructor-only-types" json:"constructor_only_types,omitempty"`
	ConstructorOnlyPackages []string `toml:"constructor-only-packages" json:"constructor_only_packages,omitempty"`
	ConstructorOnlyAllowedPackages []string `toml:"constructor-only-allowed-packages" json:"constructor_only_allowed_packages,omitempty"`
	InterfaceNames []InterfaceNamePolicy `toml:"interface-names" json:"interface_names,omitempty"`
	MetricLabelTypes []NamedTypePolicy `toml:"metric-label-types" json:"metric_label_types,omitempty"`
	MetricLabelSinks []MetricLabelSinkPolicy `toml:"metric-label-sinks" json:"metric_label_sinks,omitempty"`
	MetricLabelNameTypes []NamedTypePolicy `toml:"metric-label-name-types" json:"metric_label_name_types,omitempty"`
	MetricLabelNameSinks []MetricLabelSinkPolicy `toml:"metric-label-name-sinks" json:"metric_label_name_sinks,omitempty"`
	BackendErrorBoundaries []string `toml:"backend-error-boundaries" json:"backend_error_boundaries,omitempty"`
	BackendErrorSources []BackendErrorFlowPolicy `toml:"backend-error-sources" json:"backend_error_sources,omitempty"`
	BackendErrorPassthroughs []BackendErrorPassthroughPolicy `toml:"backend-error-passthroughs" json:"backend_error_passthroughs,omitempty"`
	GoroutineFanout []GoroutineFanoutPolicy `toml:"goroutine-fanout" json:"goroutine_fanout,omitempty"`
	Layers []DirectionPolicy `toml:"layers" json:"layers,omitempty"`
	Contexts []DirectionPolicy `toml:"contexts" json:"contexts,omitempty"`
	// Promotions records the reviewed decision behind every policy rule that
	// lint.rules sets to "error", keyed by rule ID (go-analysis
	// rules.<id>.promotion).
	Promotions map[string]Promotion `toml:"promotions" json:"promotions,omitempty"`
	// AdapterRoots is reserved and always rejected, as in go-analysis:
	// unassociated global roots cannot express which dependency each adapter
	// owns. Use BackendClients instead.
	AdapterRoots []string `toml:"adapter-roots" json:"-"`
}

// Promotion is the evidence for promoting one policy rule from advisory
// (warn) to blocking (error).
type Promotion struct {
	Version string `toml:"version" json:"version"`
	Evidence string `toml:"evidence" json:"evidence"`
}

// PackagePolicy classifies one package tree and declares its import and
// blocking-API policy.
type PackagePolicy struct {
	Pattern string `toml:"pattern" json:"pattern"`
	Layer string `toml:"layer" json:"layer,omitempty"`
	Context string `toml:"context" json:"context,omitempty"`
	AllowImports []string `toml:"allow-imports" json:"allow_imports,omitempty"`
	DenyImports []string `toml:"deny-imports" json:"deny_imports,omitempty"`
	BlockingFunctions []string `toml:"blocking-functions" json:"blocking_functions,omitempty"`
}

// DirectionPolicy names one layer or bounded context and the other partitions
// it may import.
type DirectionPolicy struct {
	Name string `toml:"name" json:"name"`
	MayImport []string `toml:"may-import" json:"may_import,omitempty"`
}

// ConstructorPolicy names constructors that must not start goroutines.
type ConstructorPolicy struct {
	Package string `toml:"package" json:"package"`
	Symbols []string `toml:"symbols" json:"symbols"`
}

// ResourceConstructorPolicy names a callable whose cleanup result must be kept.
type ResourceConstructorPolicy struct {
	Package string `toml:"package" json:"package"`
	Symbol string `toml:"symbol" json:"symbol"`
	CleanupResult int `toml:"cleanup-result" json:"cleanup_result"`
	AllowedPackages []string `toml:"allowed-packages" json:"allowed_packages,omitempty"`
}

// TransactionPolicy names a transaction constructor whose result must defer
// its rollback method immediately.
type TransactionPolicy struct {
	Package string `toml:"package" json:"package"`
	Symbol string `toml:"symbol" json:"symbol"`
	Result int `toml:"result" json:"result"`
	RollbackMethod string `toml:"rollback-method" json:"rollback_method"`
}

// LockSensitiveCallPolicy names a callable forbidden while a lock is held.
type LockSensitiveCallPolicy struct {
	Package string `toml:"package" json:"package"`
	Symbol string `toml:"symbol" json:"symbol"`
	AllowedPackages []string `toml:"allowed-packages" json:"allowed_packages,omitempty"`
}

// NamedTypePolicy names one exact package-level type.
type NamedTypePolicy struct {
	Package string `toml:"package" json:"package"`
	Name string `toml:"name" json:"name"`
}

// SensitiveSinkPolicy names a callable and the argument positions that must
// not receive a sensitive value.
type SensitiveSinkPolicy struct {
	Package string `toml:"package" json:"package"`
	Symbol string `toml:"symbol" json:"symbol"`
	Arguments []int `toml:"arguments" json:"arguments,omitempty"`
	VariadicFrom *int `toml:"variadic-from" json:"variadic_from,omitempty"`
	AllowedPackages []string `toml:"allowed-packages" json:"allowed_packages,omitempty"`
}

// MetricLabelSinkPolicy names a metric callable and its label positions.
type MetricLabelSinkPolicy struct {
	Package string `toml:"package" json:"package"`
	Symbol string `toml:"symbol" json:"symbol"`
	Arguments []int `toml:"arguments" json:"arguments,omitempty"`
	VariadicFrom *int `toml:"variadic-from" json:"variadic_from,omitempty"`
}

// ForbiddenAPIPolicy names an organization-forbidden callable and its
// replacement.
type ForbiddenAPIPolicy struct {
	Package string `toml:"package" json:"package"`
	Symbol string `toml:"symbol" json:"symbol"`
	Replacement string `toml:"replacement" json:"replacement"`
	AllowedPackages []string `toml:"allowed-packages" json:"allowed_packages,omitempty"`
}

// ForbiddenTypePolicy forbids named types in the packages that match its
// structural package patterns. Types are written as import/path.Name.
type ForbiddenTypePolicy struct {
	Packages []string `toml:"packages" json:"packages"`
	Types []string `toml:"types" json:"types"`
	Reason string `toml:"reason" json:"reason"`
}

// DeniedModulePolicy names a module that packages must not depend on and the
// reason the report quotes.
type DeniedModulePolicy struct {
	Module string `toml:"module" json:"module"`
	Reason string `toml:"reason" json:"reason"`
	Transitive bool `toml:"transitive" json:"transitive,omitempty"`
}

// RequiredModulePolicy names a module that every main module's go.mod must
// require and the reason the report quotes.
type RequiredModulePolicy struct {
	Module string `toml:"module" json:"module"`
	Reason string `toml:"reason" json:"reason"`
}

// PackageLayoutPolicy declares the files and subpackages of the packages that
// match a structural package pattern. File and subpackage entries are
// path.Match patterns in which {package} stands for the segment the pattern
// captured.
type PackageLayoutPolicy struct {
	Pattern string `toml:"pattern" json:"pattern"`
	RequiredFiles []string `toml:"required-files" json:"required_files,omitempty"`
	OptionalFiles []string `toml:"optional-files" json:"optional_files,omitempty"`
	RequiredSubpackages []string `toml:"required-subpackages" json:"required_subpackages,omitempty"`
	Subpackages []string `toml:"subpackages" json:"subpackages,omitempty"`
	Closed bool `toml:"closed" json:"closed,omitempty"`
	Contents []PackageLayoutContentPolicy `toml:"contents" json:"contents,omitempty"`
}

// PackageLayoutContentPolicy requires or denies text in the files of a
// package layout that match Files.
type PackageLayoutContentPolicy struct {
	Files string `toml:"files" json:"files"`
	Require []string `toml:"require" json:"require,omitempty"`
	Deny []string `toml:"deny" json:"deny,omitempty"`
}

// BackendClientPolicy names a backend package tree and the adapter trees that
// may import it.
type BackendClientPolicy struct {
	Package string `toml:"package" json:"package"`
	AllowedPackages []string `toml:"allowed-packages" json:"allowed_packages"`
}

// MutableGlobalPolicy opts one package tree into shared-state enforcement.
type MutableGlobalPolicy struct {
	Package string `toml:"package" json:"package"`
}

// InterfaceNamePolicy requires interface name affixes in one package tree.
type InterfaceNamePolicy struct {
	Package string `toml:"package" json:"package"`
	RequiredPrefix string `toml:"required-prefix" json:"required_prefix,omitempty"`
	RequiredSuffix string `toml:"required-suffix" json:"required_suffix,omitempty"`
	AllowedNames []string `toml:"allowed-names" json:"allowed_names,omitempty"`
}

// BackendErrorFlowPolicy names a backend callable's error result.
type BackendErrorFlowPolicy struct {
	Package string `toml:"package" json:"package"`
	Symbol string `toml:"symbol" json:"symbol"`
	Result int `toml:"result" json:"result"`
}

// BackendErrorPassthroughPolicy names a wrapper that preserves backend errors.
type BackendErrorPassthroughPolicy struct {
	Package string `toml:"package" json:"package"`
	Symbol string `toml:"symbol" json:"symbol"`
	Result int `toml:"result" json:"result"`
	Arguments []int `toml:"arguments" json:"arguments,omitempty"`
	VariadicFrom *int `toml:"variadic-from" json:"variadic_from,omitempty"`
}

// GoroutineFanoutPolicy bounds loop-expanded goroutine launches in one tree.
type GoroutineFanoutPolicy struct {
	Package string `toml:"package" json:"package"`
	MaxStatic int `toml:"max-static" json:"max_static"`
}

// Validate applies the checks go-analysis makes on the shared policy document
// before any analyzer is constructed. Each policy rule validates the fields it
// owns when it is constructed from the policy.
func (p Policy) Validate() error {
	if p.AdapterRoots != nil {
		return errors.New(
			"adapter-roots are unsupported without a typed backend client policy; use backend-clients",
		)
	}
	promotedRules := make([]string, 0, len(p.Promotions))
	for ruleID := range p.Promotions {
		promotedRules = append(promotedRules, ruleID)
	}
	slices.Sort(promotedRules)
	for _, ruleID := range promotedRules {
		promotion := p.Promotions[ruleID]
		if !semanticVersionPattern.MatchString(promotion.Version) {
			return fmt.Errorf("promotion for %q requires a semantic version", ruleID)
		}
		if strings.TrimSpace(promotion.Evidence) == "" {
			return fmt.Errorf("promotion for %q requires non-empty evidence", ruleID)
		}
	}
	for _, packagePolicy := range p.Packages {
		classified := packagePolicy.Layer != "" || packagePolicy.Context != ""
		if len(packagePolicy.AllowImports) > 0 && len(packagePolicy.DenyImports) == 0 {
			return fmt.Errorf(
				"package policy %q allows imports without a deny policy",
				packagePolicy.Pattern,
			)
		}
		hasEnforceablePolicy := classified ||
			len(packagePolicy.DenyImports) > 0 ||
			len(packagePolicy.BlockingFunctions) > 0
		if !hasEnforceablePolicy {
			return fmt.Errorf(
				"package policy %q has no enforceable policy",
				packagePolicy.Pattern,
			)
		}
	}
	return nil
}

// IsZero reports whether no policy value is configured. Empty lists configure
// nothing, exactly as absent lists do.
func (p Policy) IsZero() bool {
	return string(p.CanonicalBytes()) == "{}"
}

// Clone returns an independent deep copy, so callers that receive the policy
// cannot change another holder's lists.
func (p Policy) Clone() Policy {
	var clone Policy
	if err := json.Unmarshal(p.CanonicalBytes(), &clone); err != nil {
		panic(fmt.Sprintf("clone policy: %v", err))
	}
	clone.AdapterRoots = slices.Clone(p.AdapterRoots)
	return clone
}

// CanonicalBytes returns a deterministic identity for the configured policy.
// List order is retained, so reordering a list changes identity even when the
// rules treat it as a set; that only costs a cache miss.
func (p Policy) CanonicalBytes() []byte {
	encoded, err := json.Marshal(p)
	if err != nil {
		panic(fmt.Sprintf("encode policy identity: %v", err))
	}
	return encoded
}
