package rules

import (
	"fmt"
	"go/version"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
)

var (
	ruleIDPattern = regexp.MustCompile(`^[a-z][a-z0-9]*(?:-[a-z0-9]+)*$`)
	policyRuleIDPattern = regexp.MustCompile(
		`^[a-z][a-z0-9]*(?:-[a-z0-9]+)*/[a-z][a-z0-9]*(?:-[a-z0-9]+)*$`,
	)
	goVersionPattern = regexp.MustCompile(`^1\.(?:0|[1-9][0-9]*)$`)
	// whySentenceBreak finds the end of a sentence followed by another.
	whySentenceBreak = regexp.MustCompile(`[.!?]\s+[A-Z]`)
)

type registryEntry struct {
	rule Rule
	metadata Metadata
}

// Registry is an immutable, ID-ordered native rule set.
type Registry struct {
	ids []string
	entries map[string]registryEntry
}

// ResolveOptions is one complete, immutable rule-selection policy.
type ResolveOptions struct {
	Presets []Preset
	Overrides map[string]Severity
	RuleOptions map[string]OptionSet
	SourceGoVersion string
	WarningsAsErrors bool
	LintLevels []LintLevelDirective
	Only []string
	Except []string
	// Origins describes where the presets and overrides came from, so each
	// selection can say where its level was set.
	Origins LevelOrigins
}

// LevelOrigins names the sources of a resolution's presets and overrides.
type LevelOrigins struct {
	// Presets is where the presets were chosen; the resolver adds the group.
	Presets LevelOrigin
	// Rules is, per rule ID, where its override was set.
	Rules map[string]LevelOrigin
}

// CloneMetadata returns an independent copy of rule metadata.
func CloneMetadata(metadata Metadata) Metadata {
	return cloneMetadata(metadata)
}

// NewRegistry validates and snapshots native rules.
func NewRegistry(nativeRules ...Rule) (*Registry, error) {
	entries := make(map[string]registryEntry, len(nativeRules))
	for index, nativeRule := range nativeRules {
		if nilRule(nativeRule) {
			return nil, fmt.Errorf("rule %d is nil", index)
		}
		metadata := cloneMetadata(nativeRule.Metadata())
		_, packageWide := nativeRule.(PackageRule)
		if err := validateMetadata(metadata, packageWide); err != nil {
			return nil, fmt.Errorf("rule %d: %w", index, err)
		}
		if _, exists := entries[metadata.ID]; exists {
			return nil, fmt.Errorf("duplicate rule ID %q", metadata.ID)
		}
		entries[metadata.ID] = registryEntry{rule: nativeRule, metadata: metadata}
	}
	ids := make([]string, 0, len(entries))
	for id := range entries {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return &Registry{ids: ids, entries: entries}, nil
}

// WithWhy returns a copy of the registry with each rule's Why taken from
// lines. It rejects a line for an unknown rule, for a rule whose metadata
// already says why, and a line that is not one sentence in the Why style.
func (r *Registry) WithWhy(lines map[string]string) (*Registry, error) {
	entries := make(map[string]registryEntry, len(r.entries))
	for id, entry := range r.entries {
		entries[id] = entry
	}
	for id, line := range lines {
		entry, found := entries[id]
		if !found {
			return nil, fmt.Errorf("why line for unknown rule %q", id)
		}
		if entry.metadata.Why != "" {
			return nil, fmt.Errorf("%s: why is already set", id)
		}
		if err := validateWhy(line); err != nil {
			return nil, fmt.Errorf("%s: %w", id, err)
		}
		entry.metadata.Why = line
		entries[id] = entry
	}
	return &Registry{ids: slices.Clone(r.ids), entries: entries}, nil
}

// WithScopes returns a copy of the registry with each rule's Scope taken
// from scopes. It rejects a scope for an unknown rule, for a rule that
// already declares one, and a value that is not a Scope.
func (r *Registry) WithScopes(scopes map[string]Scope) (*Registry, error) {
	entries := maps.Clone(r.entries)
	for id, scope := range scopes {
		entry, found := entries[id]
		switch {
		case !found:
			return nil, fmt.Errorf("scope for unknown rule %q", id)
		case entry.metadata.Scope != "":
			return nil, fmt.Errorf("%s: scope is already set", id)
		case !scope.Within(ScopeRun):
			return nil, fmt.Errorf("%s: unknown scope %q", id, scope)
		}
		entry.metadata.Scope = scope
		entries[id] = entry
	}
	return &Registry{ids: slices.Clone(r.ids), entries: entries}, nil
}

// validateWhy checks the Why style: one sentence on one line, at most 130
// characters, without a closing period.
func validateWhy(line string) error {
	switch {
	case strings.TrimSpace(line) != line || line == "":
		return fmt.Errorf("why must be non-empty without surrounding space")
	case strings.ContainsAny(line, "\n\t"):
		return fmt.Errorf("why must be one line")
	case len(line) > 130:
		return fmt.Errorf("why must be at most 130 characters")
	case strings.HasSuffix(line, "."):
		return fmt.Errorf("why must not end with a period")
	case whySentenceBreak.MatchString(line):
		return fmt.Errorf("why must be one sentence")
	}
	return nil
}

// NewDefaultRegistry constructs the native built-in rule registry.
func NewDefaultRegistry() (*Registry, error) {
	return NewRegistry(DefaultRules()...)
}

// DefaultRules returns the native built-in rules for product-level registry
// composition with adapted analyzers.
func DefaultRules() []Rule {
	return []Rule{
		contextKeyRule{},
		deferInInfiniteLoopRule{},
		duplicateConditionRule{},
		errorsIsArgumentsRule{},
		identicalBranchesRule{},
		ineffectiveBreakRule{},
		nilnessRule{},
		redundantBoolComparisonRule{},
	}
}

// IDs returns registered IDs in canonical order.
func (r *Registry) IDs() []string {
	if r == nil {
		return nil
	}
	return slices.Clone(r.ids)
}

// Lookup returns one registered native rule.
func (r *Registry) Lookup(id string) (Rule, bool) {
	if r == nil {
		return nil, false
	}
	entry, found := r.entries[id]
	return entry.rule, found
}

// Metadata returns an independent metadata copy for one rule.
func (r *Registry) Metadata(id string) (Metadata, bool) {
	if r == nil {
		return Metadata{}, false
	}
	entry, found := r.entries[id]
	if !found {
		return Metadata{}, false
	}
	return cloneMetadata(entry.metadata), true
}

// OptionSchemas returns independent typed option metadata by rule ID.
func (r *Registry) OptionSchemas() map[string][]OptionMetadata {
	if r == nil {
		return nil
	}
	result := make(map[string][]OptionMetadata, len(r.entries))
	for _, id := range r.ids {
		result[id] = cloneOptionMetadata(r.entries[id].metadata.Options)
	}
	return result
}

// Resolve applies one preset and explicit overrides into an ordered selection.
func (r *Registry) Resolve(preset Preset, overrides map[string]Severity) ([]Selection, error) {
	return r.ResolveConfigured(preset, overrides, nil)
}

// ResolveConfigured applies severity and typed option configuration into an
// ordered immutable selection.
func (r *Registry) ResolveConfigured(
	preset Preset,
	overrides map[string]Severity,
	options map[string]OptionSet,
) ([]Selection, error) {
	return r.ResolveConfiguredForGoVersion(preset, overrides, options, "")
}

// ResolveConfiguredForGoVersion applies configuration and omits rules whose
// declared minimum exceeds the selected normalized source language version.
// An empty source version retains the version-independent registry contract.
func (r *Registry) ResolveConfiguredForGoVersion(
	preset Preset,
	overrides map[string]Severity,
	options map[string]OptionSet,
	sourceGoVersion string,
) ([]Selection, error) {
	return r.ResolveOptions(
		ResolveOptions{
			Presets: []Preset{preset},
			Overrides: overrides,
			RuleOptions: options,
			SourceGoVersion: sourceGoVersion,
		},
	)
}

// ResolveOptions composes preset groups, applies explicit rule policy, and
// returns one ID-ordered selection. Restriction rules remain individually
// selectable through overrides, while migration requires a separate target
// contract before its group can be selected.
func (r *Registry) ResolveOptions(options ResolveOptions) ([]Selection, error) {
	if r == nil {
		return nil, fmt.Errorf("resolve requires a registry")
	}
	sourceGoVersion := options.SourceGoVersion
	if sourceGoVersion != "" &&
		(!version.IsValid(sourceGoVersion) ||
			version.Lang(sourceGoVersion) != sourceGoVersion) {
		return nil, fmt.Errorf("invalid source Go version %q", sourceGoVersion)
	}
	selectedPresets := make(map[Preset]struct{}, len(options.Presets))
	for _, preset := range options.Presets {
		if !validPreset(preset) {
			return nil, fmt.Errorf("unknown preset %q", preset)
		}
		if exactIDOnlyPreset(preset) {
			return nil, fmt.Errorf("%s preset must be enabled rule by rule", preset)
		}
		if preset == PresetMigration {
			return nil, fmt.Errorf("migration preset requires an explicit target")
		}
		if _, duplicate := selectedPresets[preset]; duplicate {
			return nil, fmt.Errorf("duplicate preset %q", preset)
		}
		selectedPresets[preset] = struct{}{}
	}
	overrides := options.Overrides
	overrideIDs := make([]string, 0, len(overrides))
	for id := range overrides {
		overrideIDs = append(overrideIDs, id)
	}
	sort.Strings(overrideIDs)
	for _, id := range overrideIDs {
		severity := overrides[id]
		if _, found := r.entries[id]; !found {
			return nil, fmt.Errorf("unknown rule %q", id)
		}
		if !validSeverity(severity) {
			return nil, fmt.Errorf("invalid severity %q for rule %q", severity, id)
		}
	}
	ruleOptions := options.RuleOptions
	optionRuleIDs := make([]string, 0, len(ruleOptions))
	for id := range ruleOptions {
		optionRuleIDs = append(optionRuleIDs, id)
	}
	sort.Strings(optionRuleIDs)
	for _, id := range optionRuleIDs {
		entry, found := r.entries[id]
		if !found {
			return nil, fmt.Errorf("unknown rule %q in rule options", id)
		}
		if err := validateOptionSet(entry.metadata, ruleOptions[id]); err != nil {
			return nil, err
		}
	}
	only, err := r.validateRuleFilter("only", options.Only)
	if err != nil {
		return nil, err
	}
	except, err := r.validateRuleFilter("except", options.Except)
	if err != nil {
		return nil, err
	}
	levelTargets, err := r.validateLintLevels(options.LintLevels)
	if err != nil {
		return nil, err
	}
	severities := make(map[string]Severity, len(r.ids))
	origins := make(map[string]LevelOrigin, len(r.ids))
	presetOrigin := options.Origins.Presets
	if presetOrigin.Kind == "" {
		presetOrigin = LevelOrigin{Kind: OriginPresets, Detail: "lint.presets"}
	}
	eligible := make(map[string]struct{}, len(r.ids))
	forbidden := make(map[string]struct{})
	for _, id := range r.ids {
		metadata := r.entries[id].metadata
		severity := SeverityOff
		origin := LevelOrigin{}
		for _, preset := range metadata.Presets {
			if _, enabled := selectedPresets[preset]; enabled {
				severity = metadata.DefaultSeverity
				origin = presetOrigin
				origin.Group = string(preset)
				break
			}
		}
		if override, found := overrides[id]; found {
			severity = override
			origin = LevelOrigin{Kind: OriginRules}
			if named, found := options.Origins.Rules[id]; found {
				origin = named
			}
		}
		if len(only) > 0 {
			if _, selected := only[id]; !selected {
				continue
			}
			if severity == SeverityOff {
				severity = metadata.DefaultSeverity
				if severity == SeverityOff {
					severity = SeverityWarn
				}
				origin = LevelOrigin{Kind: OriginOnly}
			}
			origin.Only = true
		}
		if _, excluded := except[id]; excluded {
			continue
		}
		eligible[id] = struct{}{}
		severities[id] = severity
		origins[id] = origin
	}
	for index, directive := range options.LintLevels {
		matched := slices.Clone(levelTargets[index].ids)
		if levelTargets[index].warnings {
			for _, id := range r.ids {
				if severities[id] == SeverityWarn {
					matched = append(matched, id)
				}
			}
		}
		slices.Sort(matched)
		matched = slices.Compact(matched)
		for _, id := range matched {
			if _, applies := eligible[id]; !applies {
				continue
			}
			if _, locked := forbidden[id]; locked {
				if directive.Level == LintAllow || directive.Level == LintWarn {
					return nil, fmt.Errorf(
						"cannot lower forbidden rule %q to %s",
						id,
						directive.Level,
					)
				}
				continue
			}
			origins[id] = LevelOrigin{
				Kind: OriginCLI,
				Detail: lintLevelFlag(directive),
				Level: directive.Level,
				Targets: slices.Clone(directive.Targets),
				Only: origins[id].Only,
			}
			switch directive.Level {
			case LintAllow:
				severities[id] = SeverityOff
			case LintWarn:
				severities[id] = SeverityWarn
			case LintDeny:
				severities[id] = SeverityError
			case LintForbid:
				severities[id] = SeverityError
				forbidden[id] = struct{}{}
			}
		}
	}
	selection := make([]Selection, 0, len(r.ids))
	for _, id := range r.ids {
		if _, selected := eligible[id]; !selected {
			continue
		}
		metadata := r.entries[id].metadata
		severity := severities[id]
		if severity == SeverityOff {
			continue
		}
		origin := origins[id]
		if options.WarningsAsErrors && severity == SeverityWarn {
			severity = SeverityError
			origin.Raised = true
		}
		if sourceGoVersion != "" &&
			version.Compare(sourceGoVersion, "go" + metadata.MinimumGoVersion) < 0 {
			continue
		}
		if metadata.MaximumGoVersion != "" &&
			(sourceGoVersion == "" ||
				version.Compare(
					sourceGoVersion,
					"go" + metadata.MaximumGoVersion,
				) >=
					0) {
			continue
		}
		configured := ruleOptions[id]
		resolvedValues := make(map[string]OptionValue, len(metadata.Options))
		for _, option := range metadata.Options {
			value, found := configured.values[option.Name]
			if option.Required && !found {
				return nil, fmt.Errorf(
					"rule %q is missing required option %q",
					id,
					option.Name,
				)
			}
			if !found && option.Default != nil {
				value, found = *option.Default, true
			}
			if found {
				resolvedValues[option.Name] = value
			}
		}
		resolved := NewOptionSet(resolvedValues)
		if validator, found := r.entries[id].rule.(OptionValidator); found {
			if err := validator.ValidateOptions(resolved); err != nil {
				return nil, fmt.Errorf("rule %q options: %w", id, err)
			}
		}
		selection = append(
			selection,
			Selection{
				ID: id,
				Severity: severity,
				Requirement: metadata.Requirement,
				Options: resolved,
				Origin: origin,
			},
		)
	}
	return selection, nil
}

// lintLevelFlag renders a command-line lint level as it is written, such as
// -D suspicious.
func lintLevelFlag(directive LintLevelDirective) string {
	flag := map[LintLevel]string{
		LintAllow: "-A",
		LintWarn: "-W",
		LintDeny: "-D",
		LintForbid: "-F",
	}[directive.Level]
	return flag + " " + strings.Join(directive.Targets, ",")
}

type validatedLintLevelTargets struct {
	ids []string
	warnings bool
}

func (r *Registry) validateLintLevels(
	directives []LintLevelDirective,
) ([]validatedLintLevelTargets, error) {
	result := make([]validatedLintLevelTargets, len(directives))
	for index, directive := range directives {
		if !validLintLevel(directive.Level) {
			return nil, fmt.Errorf("invalid lint level %q", directive.Level)
		}
		if len(directive.Targets) == 0 {
			return nil, fmt.Errorf(
				"lint level %q requires at least one target",
				directive.Level,
			)
		}
		seen := make(map[string]struct{}, len(directive.Targets))
		matched := make(map[string]struct{})
		for _, target := range directive.Targets {
			if _, duplicate := seen[target]; duplicate {
				return nil, fmt.Errorf("duplicate lint level target %q", target)
			}
			seen[target] = struct{}{}
			if target == "warnings" {
				result[index].warnings = true
				continue
			}
			preset := Preset(target)
			if validPreset(preset) {
				if exactIDOnlyPreset(preset) {
					return nil, fmt.Errorf(
						"%s lint level must target exact rule IDs",
						preset,
					)
				}
				if preset == PresetMigration {
					return nil, fmt.Errorf(
						"migration lint level requires an explicit target",
					)
				}
				for _, id := range r.ids {
					if slices.Contains(r.entries[id].metadata.Presets, preset) {
						matched[id] = struct{}{}
					}
				}
				continue
			}
			if _, found := r.entries[target]; !found {
				return nil, fmt.Errorf("unknown lint level target %q", target)
			}
			matched[target] = struct{}{}
		}
		result[index].ids = make([]string, 0, len(matched))
		for id := range matched {
			result[index].ids = append(result[index].ids, id)
		}
		sort.Strings(result[index].ids)
	}
	return result, nil
}

func validLintLevel(level LintLevel) bool {
	switch level {
	case LintAllow, LintWarn, LintDeny, LintForbid:
		return true
	default:
		return false
	}
}

func (r *Registry) validateRuleFilter(name string, ids []string) (map[string]struct{}, error) {
	result := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		if _, found := r.entries[id]; !found {
			return nil, fmt.Errorf("unknown rule %q in %s filter", id, name)
		}
		if _, duplicate := result[id]; duplicate {
			return nil, fmt.Errorf("duplicate rule %q in %s filter", id, name)
		}
		result[id] = struct{}{}
	}
	return result, nil
}

func validateOptionSet(metadata Metadata, configured OptionSet) error {
	schema := make(map[string]OptionMetadata, len(metadata.Options))
	for _, option := range metadata.Options {
		schema[option.Name] = option
	}
	names := make([]string, 0, len(configured.values))
	for name := range configured.values {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		value := configured.values[name]
		option, found := schema[name]
		if !found {
			return fmt.Errorf("rule %q has unknown option %q", metadata.ID, name)
		}
		if err := ValidateOptionValue(option, value); err != nil {
			return fmt.Errorf("rule %q option %q %w", metadata.ID, name, err)
		}
	}
	return nil
}

func nilRule(nativeRule Rule) bool {
	if nativeRule == nil {
		return true
	}
	value := reflect.ValueOf(nativeRule)
	switch value.Kind() {
	case reflect.Chan,
		reflect.Func,
		reflect.Interface,
		reflect.Map,
		reflect.Pointer,
		reflect.Slice:
		return value.IsNil()
	default:
		return false
	}
}

// MaximumRequirement returns the most expensive selected representation.
func MaximumRequirement(selection []Selection) Requirement {
	maximum := RequireLexical
	for _, selected := range selection {
		if selected.Requirement > maximum {
			maximum = selected.Requirement
		}
	}
	return maximum
}

func validateTargetMatrixMerge(merge TargetMatrixMerge) error {
	if len(merge.PackageMessageKeys) != 0 && !merge.Intersect {
		return fmt.Errorf("target matrix package message keys require intersection")
	}
	if len(merge.UnionMessageKeys) != 0 && strings.TrimSpace(merge.UnionSafe) == "" {
		return fmt.Errorf("target matrix union message keys require a union-safe reason")
	}
	if merge.UnionSafe != "" && len(merge.UnionMessageKeys) == 0 && merge.Intersect {
		return fmt.Errorf("a union-safe target matrix merge cannot intersect")
	}
	seen := make(map[string]struct{}, len(merge.PackageMessageKeys))
	for _, key := range merge.PackageMessageKeys {
		if strings.TrimSpace(key) == "" {
			return fmt.Errorf("target matrix package message key is empty")
		}
		if _, duplicate := seen[key]; duplicate {
			return fmt.Errorf("duplicate target matrix package message key %q", key)
		}
		seen[key] = struct{}{}
	}
	return nil
}

func validateMetadata(metadata Metadata, packageWide bool) error {
	if err := validateRuleID(metadata); err != nil {
		return err
	}
	if strings.TrimSpace(metadata.Summary) == "" {
		return fmt.Errorf("%s: summary is required", metadata.ID)
	}
	if metadata.Scope != "" && !metadata.Scope.Within(ScopeRun) {
		return fmt.Errorf("%s: unknown scope %q", metadata.ID, metadata.Scope)
	}
	if metadata.Why != "" {
		if err := validateWhy(metadata.Why); err != nil {
			return fmt.Errorf("%s: %w", metadata.ID, err)
		}
	}
	if strings.TrimSpace(metadata.Documentation) == "" {
		return fmt.Errorf("%s: documentation is required", metadata.ID)
	}
	if !validSeverity(metadata.DefaultSeverity) {
		return fmt.Errorf(
			"%s: invalid default severity %q",
			metadata.ID,
			metadata.DefaultSeverity,
		)
	}
	if len(metadata.Presets) == 0 {
		return fmt.Errorf("%s: at least one preset is required", metadata.ID)
	}
	if err := validateUnique(metadata.Presets, validPreset, "preset"); err != nil {
		return fmt.Errorf("%s: %w", metadata.ID, err)
	}
	if !goVersionPattern.MatchString(metadata.MinimumGoVersion) {
		return fmt.Errorf(
			"%s: invalid minimum Go version %q",
			metadata.ID,
			metadata.MinimumGoVersion,
		)
	}
	if metadata.MaximumGoVersion != "" &&
		(!goVersionPattern.MatchString(metadata.MaximumGoVersion) ||
			version.Compare(
				"go" + metadata.MaximumGoVersion,
				"go" + metadata.MinimumGoVersion,
			) <=
				0) {
		return fmt.Errorf(
			"%s: invalid maximum Go version %q",
			metadata.ID,
			metadata.MaximumGoVersion,
		)
	}
	if metadata.Requirement > RequireSSA {
		return fmt.Errorf(
			"%s: invalid analysis requirement %d",
			metadata.ID,
			metadata.Requirement,
		)
	}
	if metadata.RunDespiteTypeErrors && metadata.Requirement < RequireTypes {
		return fmt.Errorf(
			"%s: cheap-tier rule cannot opt into type-error packages",
			metadata.ID,
		)
	}
	if packageWide && metadata.Requirement != RequireTypes {
		return fmt.Errorf("%s: package-wide rule must require types", metadata.ID)
	}
	if metadata.RequiresDependencySyntax &&
		(!packageWide || metadata.Requirement != RequireTypes) {
		return fmt.Errorf(
			"%s: dependency syntax requires a package-wide types rule",
			metadata.ID,
		)
	}
	if metadata.ReadsImportSource && metadata.Requirement < RequireTypes {
		return fmt.Errorf("%s: reading import source requires types", metadata.ID)
	}
	if metadata.RequiresEffectFacts && metadata.Requirement < RequireControlFlow {
		return fmt.Errorf(
			"%s: effect facts require control-flow or SSA analysis",
			metadata.ID,
		)
	}
	if metadata.RequiresPurityFacts && !metadata.RequiresEffectFacts {
		return fmt.Errorf("%s: purity facts require effect facts", metadata.ID)
	}
	if metadata.RequiresNilabilityFacts && !metadata.RequiresEffectFacts {
		return fmt.Errorf("%s: nilability facts require effect facts", metadata.ID)
	}
	if metadata.Requirement == RequireSyntax && len(metadata.NodeInterests) == 0 {
		return fmt.Errorf(
			"%s: %s rule must declare node interests",
			metadata.ID,
			metadata.Requirement,
		)
	}
	if metadata.Requirement == RequireTypes && packageWide && len(metadata.NodeInterests) != 0 {
		return fmt.Errorf(
			"%s: package-wide rule must not declare node interests",
			metadata.ID,
		)
	}
	if metadata.Requirement == RequireTypes &&
		!packageWide &&
		len(metadata.NodeInterests) == 0 {
		return fmt.Errorf("%s: types rule must declare node interests", metadata.ID)
	}
	if metadata.Requirement == RequireControlFlow && len(metadata.NodeInterests) != 0 {
		return fmt.Errorf(
			"%s: control flow rule must not declare node interests",
			metadata.ID,
		)
	}
	if metadata.Requirement == RequireSSA && len(metadata.NodeInterests) != 0 {
		return fmt.Errorf("%s: SSA rule must not declare node interests", metadata.ID)
	}
	if metadata.Requirement == RequireSSA && metadata.RunDespiteTypeErrors {
		return fmt.Errorf("%s: SSA rule cannot run on type-error packages", metadata.ID)
	}
	if err := validateUnique(metadata.NodeInterests, validNodeKind, "node interest");
		err != nil {
		return fmt.Errorf("%s: %w", metadata.ID, err)
	}
	if len(metadata.Categories) == 0 {
		return fmt.Errorf("%s: at least one category is required", metadata.ID)
	}
	if err := validateUnique(metadata.Categories, validCategory, "category"); err != nil {
		return fmt.Errorf("%s: %w", metadata.ID, err)
	}
	if err := validateTargetMatrixMerge(metadata.TargetMatrix); err != nil {
		return fmt.Errorf("%s: %w", metadata.ID, err)
	}
	// Only control-flow and SSA contexts expose effect facts, which is why
	// their rules intersect by default (EffectiveTargetMatrix).
	if metadata.TargetMatrix.UnionSafe != "" && metadata.Requirement < RequireControlFlow {
		return fmt.Errorf(
			"%s: only a control-flow or SSA rule can be union-safe",
			metadata.ID,
		)
	}
	fixNames := make(map[string]struct{}, len(metadata.Fixes))
	for _, fix := range metadata.Fixes {
		if strings.TrimSpace(fix.Name) == "" || strings.TrimSpace(fix.Description) == "" {
			return fmt.Errorf("%s: fix name and description are required", metadata.ID)
		}
		if !validFixSafety(fix.Safety) {
			return fmt.Errorf("%s: invalid fix safety %q", metadata.ID, fix.Safety)
		}
		if _, duplicate := fixNames[fix.Name]; duplicate {
			return fmt.Errorf("%s: duplicate fix name %q", metadata.ID, fix.Name)
		}
		fixNames[fix.Name] = struct{}{}
	}
	optionNames := make(map[string]struct{}, len(metadata.Options))
	for _, option := range metadata.Options {
		if strings.TrimSpace(option.Name) == "" || strings.TrimSpace(option.Summary) == "" {
			return fmt.Errorf("%s: option name and summary are required", metadata.ID)
		}
		if !validOptionKind(option.Kind) {
			return fmt.Errorf("%s: invalid option kind %q", metadata.ID, option.Kind)
		}
		if option.Required && option.Default != nil {
			return fmt.Errorf(
				"%s: required option %q must not declare a default",
				metadata.ID,
				option.Name,
			)
		}
		if !option.Required && option.Default == nil {
			return fmt.Errorf(
				"%s: optional option %q requires a default",
				metadata.ID,
				option.Name,
			)
		}
		if option.Default != nil && option.Default.kind != option.Kind {
			return fmt.Errorf(
				"%s: option %q default has kind %q; want %q",
				metadata.ID,
				option.Name,
				option.Default.kind,
				option.Kind,
			)
		}
		if (option.Minimum != nil || option.Maximum != nil) &&
			option.Kind != OptionInteger {
			return fmt.Errorf(
				"%s: option %q bounds require integer kind",
				metadata.ID,
				option.Name,
			)
		}
		if option.Minimum != nil &&
			option.Maximum != nil &&
			*option.Minimum > *option.Maximum {
			return fmt.Errorf(
				"%s: option %q minimum %d exceeds maximum %d",
				metadata.ID,
				option.Name,
				*option.Minimum,
				*option.Maximum,
			)
		}
		if len(option.Choices) != 0 && option.Kind != OptionStrings {
			return fmt.Errorf(
				"%s: option %q choices require string-list kind",
				metadata.ID,
				option.Name,
			)
		}
		choices := make(map[string]struct{}, len(option.Choices))
		for _, choice := range option.Choices {
			if strings.TrimSpace(choice) == "" {
				return fmt.Errorf(
					"%s: option %q choices must not be empty",
					metadata.ID,
					option.Name,
				)
			}
			if _, duplicate := choices[choice]; duplicate {
				return fmt.Errorf(
					"%s: option %q has duplicate choice %q",
					metadata.ID,
					option.Name,
					choice,
				)
			}
			choices[choice] = struct{}{}
		}
		if option.Default != nil {
			if err := ValidateOptionValue(option, *option.Default); err != nil {
				return fmt.Errorf(
					"%s: option %q default %s %w",
					metadata.ID,
					option.Name,
					option.Default.String(),
					err,
				)
			}
		}
		if _, duplicate := optionNames[option.Name]; duplicate {
			return fmt.Errorf("%s: duplicate option name %q", metadata.ID, option.Name)
		}
		optionNames[option.Name] = struct{}{}
	}
	if metadata.Deprecation != nil && strings.TrimSpace(metadata.Deprecation.Message) == "" {
		return fmt.Errorf("%s: deprecation message is required", metadata.ID)
	}
	for _, limitation := range metadata.KnownLimitations {
		if strings.TrimSpace(limitation) == "" {
			return fmt.Errorf("%s: known limitations must not be empty", metadata.ID)
		}
	}
	if len(metadata.Examples) == 0 {
		return fmt.Errorf("%s: at least one example is required", metadata.ID)
	}
	for _, example := range metadata.Examples {
		if strings.TrimSpace(example.Incorrect) == "" ||
			strings.TrimSpace(example.Correct) == "" {
			return fmt.Errorf(
				"%s: examples require incorrect and correct source",
				metadata.ID,
			)
		}
	}
	return nil
}

func validateUnique[T comparable](values []T, valid func(T) bool, label string) error {
	seen := make(map[T]struct{}, len(values))
	for _, value := range values {
		if !valid(value) {
			return fmt.Errorf("invalid %s %v", label, value)
		}
		if _, duplicate := seen[value]; duplicate {
			return fmt.Errorf("duplicate %s %v", label, value)
		}
		seen[value] = struct{}{}
	}
	return nil
}

func validSeverity(value Severity) bool {
	switch value {
	case SeverityOff, SeverityWarn, SeverityError:
		return true
	default:
		return false
	}
}

// validateRuleID enforces the two rule ID shapes. Organization policy rules
// keep the "category/name" IDs their diagnostics and baselines already embed;
// every other rule uses one unprefixed kebab-case name.
func validateRuleID(metadata Metadata) error {
	policyRule := slices.Contains(metadata.Presets, PresetPolicy)
	if !policyRule {
		if !ruleIDPattern.MatchString(metadata.ID) {
			return fmt.Errorf("invalid rule ID %q", metadata.ID)
		}
		return nil
	}

	if !policyRuleIDPattern.MatchString(metadata.ID) {
		return fmt.Errorf(
			"invalid policy rule ID %q: policy rule IDs use category/name",
			metadata.ID,
		)
	}
	if len(metadata.Presets) != 1 {
		return fmt.Errorf(
			"%s: a policy rule must belong only to the policy preset",
			metadata.ID,
		)
	}
	return nil
}

// IsPolicyRuleID reports whether id has the category-prefixed shape that only
// policy rules may use.
func IsPolicyRuleID(id string) bool {
	return policyRuleIDPattern.MatchString(id)
}

// exactIDOnlyPreset reports whether a group may be selected only rule by rule.
func exactIDOnlyPreset(preset Preset) bool {
	return preset == PresetRestriction || preset == PresetPolicy
}

func validPreset(value Preset) bool {
	switch value {
	case PresetCorrectness,
		PresetSuspicious,
		PresetPerformance,
		PresetComplexity,
		PresetStyle,
		PresetPedantic,
		PresetNursery,
		PresetRestriction,
		PresetMigration,
		PresetPolicy:
		return true
	default:
		return false
	}
}

func validCategory(value Category) bool {
	switch value {
	case CategoryCorrectness,
		CategorySafety,
		CategorySuspicious,
		CategoryPerformance,
		CategoryComplexity,
		CategoryStyle,
		CategoryMigration,
		CategoryMaintainability:
		return true
	default:
		return false
	}
}

func validFixSafety(value FixSafety) bool {
	switch value {
	case FixSafe, FixSuggestion, FixUnsafe:
		return true
	default:
		return false
	}
}

func validOptionKind(value OptionKind) bool {
	switch value {
	case OptionBoolean, OptionInteger, OptionString, OptionStrings:
		return true
	default:
		return false
	}
}

func validNodeKind(value NodeKind) bool {
	_, valid := NodePrototype(value)
	return valid
}

func cloneMetadata(metadata Metadata) Metadata {
	result := metadata
	result.Presets = slices.Clone(metadata.Presets)
	result.NodeInterests = slices.Clone(metadata.NodeInterests)
	result.Categories = slices.Clone(metadata.Categories)
	result.Fixes = slices.Clone(metadata.Fixes)
	result.Options = cloneOptionMetadata(metadata.Options)
	result.KnownLimitations = slices.Clone(metadata.KnownLimitations)
	result.Examples = slices.Clone(metadata.Examples)
	if metadata.Deprecation != nil {
		copy := *metadata.Deprecation
		result.Deprecation = &copy
	}
	return result
}
