package analysis

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/faustbrian/glippy/internal/baseline"
	"github.com/faustbrian/glippy/internal/config"
	"github.com/faustbrian/glippy/internal/policy"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
	"github.com/faustbrian/glippy/internal/suppressions"
)

// RunOptions selects native rules and suppression policy for one source file.
type RunOptions struct {
	SourceGoVersion string
	// ConfigPath is the loaded configuration file as it is shown in the
	// origins of rule levels. It is empty when no file was loaded.
	ConfigPath string
	// PresetKey is the configuration key that chose Presets, lint.preset or
	// lint.presets. It is empty when neither key was written.
	PresetKey string
	// ProfileKey is lint.profile when the configuration chose Profile, and
	// empty when Profile is the implicit default.
	ProfileKey string
	Profile config.Profile
	ProfileRules map[string]rules.Severity
	Preset rules.Preset
	Presets []rules.Preset
	WarningsAsErrors bool
	// AdvisoryWarnings reports visible warn diagnostics without letting them
	// alone produce the findings outcome (configuration lint.fail-on = "error").
	AdvisoryWarnings bool
	Overrides map[string]rules.Severity
	RuleOptions map[string]rules.OptionSet
	PathRoot string
	PathOverrides []config.LintOverride
	LintLevels []rules.LintLevelDirective
	Only []string
	Except []string
	RequireSuppressionReason bool
	SuppressionExpiryCutoff string
	// ReportUnusedStaticcheckSuppressions reports Staticcheck //lint:
	// directives that suppress nothing.
	ReportUnusedStaticcheckSuppressions bool
	// Policy is the resolved [lint.policy] table that constructs policy rules.
	Policy policy.Policy
	Cache *PackageCacheOptions
	Statistics *Statistics
	Profiler PhaseProfiler
	PackageSession *PackageSession
	// TargetFacts holds the effect facts CollectTargetFacts loaded for this
	// run's target, which the run reads instead of loading them again.
	TargetFacts *TargetFacts
	// VariantFacts holds the build-variant facts every target of a matrix
	// agrees on, which the run adds to TargetFacts. It requires
	// TargetFacts.
	VariantFacts *VariantFacts
	// analyzeEveryRoot keeps a run from reusing cached roots.
	analyzeEveryRoot bool
	// rejectedRoots names stored root group results an earlier attempt of
	// this run could not decode; the run stores those groups again in their
	// place.
	rejectedRoots []rejectedRootEntry
}

// Result is one reporter-ready syntax analysis result over one source version.
type Result struct {
	Path string
	Digest source.Digest
	PackageID string
	// ModuleFile marks the result for a main module's go.mod file, which has
	// no Go syntax to format or fix and belongs to no package.
	ModuleFile bool
	// WholeFileRules lists the rules whose findings here concern the file as
	// a whole, such as a missing go.mod requirement, so any change to the
	// file can produce them.
	WholeFileRules []string
	Targets []string
	Requirement rules.Requirement
	Selection []rules.Selection
	Diagnostics []rules.Diagnostic
	PreexistingDiagnostics []rules.Diagnostic
	Baselined []rules.Diagnostic
	BaselineProblems []baseline.Problem
	Suppressed []suppressions.SuppressedDiagnostic
	UnusedSuppressions []suppressions.Directive
	SuppressionProblems []suppressions.Problem
	// ImportNames maps each import path of the file's package to the name of
	// the package it imports, for fixes that add or remove imports. It is nil
	// when the file was analyzed without types.
	ImportNames map[string]string
	// DotImportExports maps each import path the file's package dot-imports
	// to the exported names of the imported package's scope, so fixes can
	// tell whether a dot import is still used. It is nil when the file was
	// analyzed without types or its package has no dot import.
	DotImportExports map[string][]string
	// Abstentions lists the selected rules that judged nothing in this file's
	// package, with the targets that abstained once a target matrix tags it.
	Abstentions []RuleAbstention
	// AdvisoryWarnings records the outcome policy that produced this result:
	// when true, visible warn diagnostics are reported but are not findings.
	AdvisoryWarnings bool
}

// RuleAbstention records that a rule could not judge a file's package under
// the listed targets, so a target matrix merge judges the rule's findings in
// that package by the other targets alone.
type RuleAbstention struct {
	RuleID string
	Targets []string
}

// packageAbstention records that a package rule abstained from a package.
type packageAbstention struct {
	PackageID string
	RuleID string
}

// Run resolves, schedules, and suppresses native syntax diagnostics.
func Run(
	ctx context.Context,
	file *source.File,
	registry *rules.Registry,
	options RunOptions,
) (Result, error) {
	if ctx == nil {
		return Result{}, fmt.Errorf("analysis run requires a context")
	}
	if file == nil {
		return Result{}, fmt.Errorf("analysis run requires a source file")
	}
	if registry == nil {
		return Result{}, fmt.Errorf("analysis run requires a rule registry")
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	ctx = withStatistics(ctx, options.Statistics)
	resolution, err := options.RuleResolutionForPath(file.Path())
	if err != nil {
		return Result{}, fmt.Errorf("resolve analysis rules: %w", err)
	}
	selection, err := registry.ResolveOptions(resolution)
	if err != nil {
		return Result{}, fmt.Errorf("resolve analysis rules: %w", err)
	}
	options.Statistics.recordPlan(registry, selection)
	options.Statistics.recordSourceFile(file.Path())
	result := Result{
		Path: file.Path(),
		Digest: file.Digest(),
		Requirement: rules.MaximumRequirement(selection),
		Selection: slices.Clone(selection),
		Diagnostics: []rules.Diagnostic{},
		Baselined: []rules.Diagnostic{},
		BaselineProblems: []baseline.Problem{},
		Suppressed: []suppressions.SuppressedDiagnostic{},
		UnusedSuppressions: []suppressions.Directive{},
		SuppressionProblems: []suppressions.Problem{},
		AdvisoryWarnings: options.AdvisoryWarnings,
	}
	for _, selected := range selection {
		if selected.Requirement != rules.RequireSyntax {
			return result, fmt.Errorf(
				"selected rule %q requires %s; analysis driver currently supports syntax rules only",
				selected.ID,
				selected.Requirement,
			)
		}
	}

	index, problems := suppressions.Parse(
		file,
		suppressions.ParseOptions{
			KnownRules: registry.IDs(),
			RequireReason: options.RequireSuppressionReason,
			ExpiryCutoff: options.SuppressionExpiryCutoff,
			ReportUnusedStaticcheck: options.ReportUnusedStaticcheckSuppressions,
			SelectedRules: selectedRuleIDs(selection),
		},
	)
	diagnostics, err := RunSyntax(ctx, file, registry, selection)
	if err != nil {
		return result, err
	}
	application := index.Apply(diagnostics)
	result.Diagnostics = application.Diagnostics
	result.Suppressed = application.Suppressed
	result.UnusedSuppressions = application.Unused
	result.SuppressionProblems = problems
	return result, nil
}

// RuleResolution returns the canonical registry selection bound to this run.
func (options RunOptions) RuleResolution() (rules.ResolveOptions, error) {
	policy, err := options.lintPolicy()
	if err != nil {
		return rules.ResolveOptions{}, err
	}
	return options.ruleResolution(policy.LintForExecution()), nil
}

// RuleResolutionForPath resolves the exact policy for one physical source file.
func (options RunOptions) RuleResolutionForPath(sourcePath string) (rules.ResolveOptions, error) {
	policy, err := options.lintPolicy()
	if err != nil {
		return rules.ResolveOptions{}, err
	}
	if len(options.PathOverrides) == 0 {
		return options.ruleResolution(policy.Lint), nil
	}
	relative, err := projectRelativeAnalysisPath(options.PathRoot, sourcePath)
	if err != nil {
		return rules.ResolveOptions{}, err
	}
	resolved, matches, err := policy.LintForPath(relative)
	if err != nil {
		return rules.ResolveOptions{}, err
	}
	resolution := options.ruleResolution(resolved)
	for _, match := range matches {
		override := policy.Lint.Overrides[match - 1]
		for ruleID := range override.Rules {
			resolution.Origins.Rules[ruleID] = rules.LevelOrigin{
				Kind: rules.OriginOverride,
				Paths: slices.Clone(override.Paths),
				File: options.ConfigPath,
			}
		}
	}
	return resolution, nil
}

func (options RunOptions) lintPolicy() (config.Config, error) {
	if options.Presets != nil && options.Preset != "" {
		return config.Config{}, fmt.Errorf(
			"singular and plural preset policy cannot both be configured",
		)
	}
	presets := options.Presets
	if presets == nil {
		presets = []rules.Preset{options.Preset}
	}
	return config.Config{
		Lint: config.Lint{
			Profile: options.Profile,
			ProfileRules: cloneSeverityOverrides(options.ProfileRules),
			Presets: slices.Clone(presets),
			WarningsAsErrors: options.WarningsAsErrors,
			Rules: cloneSeverityOverrides(options.Overrides),
			RuleOptions: cloneRuleOptions(options.RuleOptions),
			Overrides: clonePathOverrides(options.PathOverrides),
		},
	}, nil
}

// levelOrigins says where a policy's presets and rule severities came from.
func (options RunOptions) levelOrigins(policy config.Lint) rules.LevelOrigins {
	presetKey := options.PresetKey
	if presetKey == "" {
		presetKey = "lint.presets"
	}
	origins := rules.LevelOrigins{
		Presets: rules.LevelOrigin{
			Kind: rules.OriginPresets,
			Detail: presetKey,
			File: options.ConfigPath,
		},
		Rules: make(
			map[string]rules.LevelOrigin,
			len(policy.ProfileRules) + len(policy.Rules),
		),
	}
	if policy.Profile != "" {
		origins.Presets = rules.LevelOrigin{
			Kind: rules.OriginProfile,
			Detail: string(policy.Profile),
			Implicit: options.ProfileKey == "",
			File: options.ConfigPath,
		}
	}
	for ruleID := range policy.ProfileRules {
		origins.Rules[ruleID] = origins.Presets
	}
	for ruleID := range policy.Rules {
		origins.Rules[ruleID] = rules.LevelOrigin{
			Kind: rules.OriginRules,
			File: options.ConfigPath,
		}
	}
	return origins
}

func (options RunOptions) ruleResolution(policy config.Lint) rules.ResolveOptions {
	return rules.ResolveOptions{
		Origins: options.levelOrigins(policy),
		Presets: slices.Clone(policy.Presets),
		Overrides: cloneSeverityOverrides(policy.EffectiveRules()),
		RuleOptions: cloneRuleOptions(policy.RuleOptions),
		SourceGoVersion: options.SourceGoVersion,
		WarningsAsErrors: policy.WarningsAsErrors,
		LintLevels: cloneLintLevelDirectives(options.LintLevels),
		Only: slices.Clone(options.Only),
		Except: slices.Clone(options.Except),
	}
}

func projectRelativeAnalysisPath(root, sourcePath string) (string, error) {
	if root == "" {
		return "", fmt.Errorf("path-scoped lint policy requires a project root")
	}
	absoluteRoot, err := filepath.Abs(root)
	if err != nil {
		return "", fmt.Errorf("resolve path-scoped lint root %q: %w", root, err)
	}
	absoluteSource := sourcePath
	if filepath.IsAbs(sourcePath) {
		absoluteSource, err = filepath.Abs(sourcePath)
		if err != nil {
			return "", fmt.Errorf(
				"resolve path-scoped lint source %q: %w",
				sourcePath,
				err,
			)
		}
	} else {
		absoluteSource = filepath.Join(absoluteRoot, sourcePath)
	}
	relative, err := filepath.Rel(absoluteRoot, absoluteSource)
	if err != nil ||
		relative == ".." ||
		strings.HasPrefix(relative, ".." + string(filepath.Separator)) {
		return "", fmt.Errorf(
			"path-scoped lint source %q is outside project root %q",
			sourcePath,
			root,
		)
	}
	return filepath.ToSlash(relative), nil
}

func cloneSeverityOverrides(values map[string]rules.Severity) map[string]rules.Severity {
	if values == nil {
		return nil
	}
	result := make(map[string]rules.Severity, len(values))
	for id, severity := range values {
		result[id] = severity
	}
	return result
}

func cloneRuleOptions(values map[string]rules.OptionSet) map[string]rules.OptionSet {
	if values == nil {
		return nil
	}
	result := make(map[string]rules.OptionSet, len(values))
	for id, options := range values {
		result[id] = options
	}
	return result
}

func clonePathOverrides(values []config.LintOverride) []config.LintOverride {
	if values == nil {
		return nil
	}
	result := make([]config.LintOverride, len(values))
	for index, override := range values {
		result[index] = config.LintOverride{
			Paths: slices.Clone(override.Paths),
			Rules: cloneSeverityOverrides(override.Rules),
		}
	}
	return result
}

func cloneLintLevelDirectives(directives []rules.LintLevelDirective) []rules.LintLevelDirective {
	if directives == nil {
		return nil
	}
	result := make([]rules.LintLevelDirective, len(directives))
	for index, directive := range directives {
		result[index] = rules.LintLevelDirective{
			Level: directive.Level,
			Targets: slices.Clone(directive.Targets),
		}
	}
	return result
}

// selectedRuleIDs returns the IDs of the selected rules, never nil.
func selectedRuleIDs(selection []rules.Selection) []string {
	ruleIDs := make([]string, 0, len(selection))
	for _, selected := range selection {
		ruleIDs = append(ruleIDs, selected.ID)
	}
	return ruleIDs
}
