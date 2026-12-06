package analysis

import (
	"fmt"
	"slices"
	"strings"

	goanalysis "golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/packages"

	"github.com/faustbrian/glippy/internal/policy"
	"github.com/faustbrian/glippy/internal/rules"
)

// PolicyAnalyzerFactory constructs one fresh analyzer graph from the resolved
// [lint.policy] table, as a go-analysis New(Options) constructor does. An error
// means the policy is invalid for this rule.
type PolicyAnalyzerFactory func(policy.Policy) (*goanalysis.Analyzer, error)

// PolicyError reports a [lint.policy] value that a policy rule rejected when
// it was constructed. It is invalid configuration, not an analysis failure.
type PolicyError struct {
	RuleID string
	Err error
}

func (e *PolicyError) Error() string {
	return fmt.Sprintf("lint.policy: %s: %v", e.RuleID, e.Err)
}

func (e *PolicyError) Unwrap() error {
	return e.Err
}

// AdaptPolicyAnalyzerFactory adapts one organization policy analyzer (ADR
// 0023). The rule must belong only to the policy preset and run at the types
// tier. Admission uses the empty policy, which every go-analysis constructor
// accepts; each typed invocation then constructs its own graph from the
// configured policy. Policy rules never analyze test variants, matching the
// go-analysis driver, which loads packages without tests.
func AdaptPolicyAnalyzerFactory(
	factory PolicyAnalyzerFactory,
	options AnalyzerAdapterOptions,
) (rules.Rule, error) {
	if factory == nil {
		return nil, fmt.Errorf("adapt policy analyzer: nil factory")
	}
	ruleID := options.Metadata.ID
	if !slices.Equal(options.Metadata.Presets, []rules.Preset{rules.PresetPolicy}) {
		return nil, fmt.Errorf(
			"adapt policy analyzer %q: metadata must belong only to the policy preset",
			ruleID,
		)
	}
	if options.Metadata.Requirement != rules.RequireTypes {
		return nil, fmt.Errorf(
			"adapt policy analyzer %q: policy rules run at the types tier",
			ruleID,
		)
	}
	if !options.Metadata.RunOnGenerated {
		return nil, fmt.Errorf(
			"adapt policy analyzer %q: policy rules analyze generated files, as go-analysis does by default",
			ruleID,
		)
	}
	if len(options.FlagBindings) != 0 || len(options.Metadata.Options) != 0 {
		return nil, fmt.Errorf(
			"adapt policy analyzer %q: policy rules take [lint.policy], not rule options",
			ruleID,
		)
	}

	var admissionErr error
	emptyPolicyFactory := func() *goanalysis.Analyzer {
		analyzer, err := factory(policy.Policy{})
		if err != nil && admissionErr == nil {
			admissionErr = err
		}
		return analyzer
	}
	compiledSyntax := options.CompiledSyntax
	options.CompiledSyntax = false
	adapted, err := AdaptAnalyzerFactory(emptyPolicyFactory, options)
	if admissionErr != nil {
		return nil, fmt.Errorf(
			"adapt policy analyzer %q: the empty policy must be valid: %w",
			ruleID,
			admissionErr,
		)
	}
	if err != nil {
		return nil, fmt.Errorf("adapt policy analyzer %q: %w", ruleID, err)
	}
	packageRule := adapted.(*packageAnalyzerRule)
	if packageRule.usesFacts() {
		return nil, fmt.Errorf(
			"adapt policy analyzer %q: policy rules must not use facts",
			ruleID,
		)
	}
	packageRule.policyFactory = factory
	packageRule.compiledSyntax = compiledSyntax
	// Admission is over; runtime graphs come only from policyInstance. The
	// admission closure, which records errors in shared state, must not run
	// again.
	packageRule.factory = func() *goanalysis.Analyzer {
		panic("policy analyzers are constructed from [lint.policy] only")
	}
	return packageRule, nil
}

// PolicyValidator returns a check that constructs every registered policy rule
// from a candidate [lint.policy] table, so invalid policy fails configuration
// loading for every rule, whether or not it is enabled, as go-analysis
// validates its whole policy document.
func PolicyValidator(registry *rules.Registry) func(policy.Policy) error {
	return func(configured policy.Policy) error {
		for _, ruleID := range registry.IDs() {
			nativeRule, _ := registry.Lookup(ruleID)
			if moduleRule, found := nativeRule.(*moduleFileRule); found {
				if _, err := moduleRule.check(configured); err != nil {
					return err
				}
				continue
			}
			packageRule, adapted := nativeRule.(*packageAnalyzerRule)
			if !adapted || packageRule.policyFactory == nil {
				continue
			}
			if _, err := packageRule.policyInstance(configured); err != nil {
				return err
			}
		}
		return nil
	}
}

// policyInstance constructs and validates one runtime graph for configured.
func (r *packageAnalyzerRule) policyInstance(
	configured policy.Policy,
) (*goanalysis.Analyzer, error) {
	instance, err := callPolicyAnalyzerFactory(r.policyFactory, configured.Clone())
	if err != nil {
		return nil, &PolicyError{RuleID: r.metadata.ID, Err: err}
	}
	if err := validateAnalyzerFactoryInstance(
		instance,
		r.analyzer.Name,
		r.contract,
		r.admission,
	);
		err != nil {
		return nil, &PolicyError{RuleID: r.metadata.ID, Err: err}
	}
	return instance, nil
}

func callPolicyAnalyzerFactory(
	factory PolicyAnalyzerFactory,
	configured policy.Policy,
) (analyzer *goanalysis.Analyzer, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("factory panicked: %v", recovered)
		}
	}()
	return factory(configured)
}

// analyzesProductionSources reports whether a test-excluding rule runs on pkg.
// The ordinary package is analyzed. Its augmented test variant stands in only
// when the load selected no ordinary package, as when the input is one
// _test.go file; the variant then owns the production files. External test
// packages contain only test files and are never analyzed.
func analyzesProductionSources(pkg *packages.Package, ordinaryPackages map[string]struct{}) bool {
	if pkg.ForTest == "" {
		return true
	}
	if pkg.PkgPath != pkg.ForTest {
		return false
	}
	_, ordinaryLoaded := ordinaryPackages[pkg.ForTest]
	return !ordinaryLoaded
}

// withoutTestFileDiagnostics drops diagnostics in _test.go files, which a
// test-excluding rule may produce only while it analyzes an augmented variant.
func withoutTestFileDiagnostics(diagnostics []rules.Diagnostic) []rules.Diagnostic {
	kept := diagnostics[:0]
	for _, diagnostic := range diagnostics {
		if !strings.HasSuffix(diagnostic.Path, "_test.go") {
			kept = append(kept, diagnostic)
		}
	}
	return kept
}

// excludesTestVariants reports whether a package rule must skip augmented
// test variants and external test packages, which carry ForTest.
func excludesTestVariants(metadata rules.Metadata) bool {
	return slices.Contains(metadata.Presets, rules.PresetPolicy)
}
