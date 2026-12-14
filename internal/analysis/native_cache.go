package analysis

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"sort"

	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/nilability/models"
	"github.com/faustbrian/glippy/internal/rules"
)

const nativePackageCacheEntryVersion = 6

type nativePackageCacheEntry struct {
	Version int `json:"version"`
	Requirement rules.Requirement `json:"requirement"`
	Rules []nativeRuleSnapshot `json:"rules"`
	Diagnostics []nativePersistedDiagnostic `json:"diagnostics"`
	Abstentions []nativePersistedAbstention `json:"abstentions"`
}

type nativePersistedAbstention struct {
	PackageID string `json:"packageId"`
	RuleID string `json:"ruleId"`
}

type nativeRuleSnapshot struct {
	ID string `json:"id"`
	Severity rules.Severity `json:"severity"`
	Requirement rules.Requirement `json:"requirement"`
	Execution string `json:"execution"`
	NodeInterests []rules.NodeKind `json:"nodeInterests"`
	RequiresDependencySyntax bool `json:"requiresDependencySyntax"`
	RequiresEffectFacts bool `json:"requiresEffectFacts"`
	RequiresPurityFacts bool `json:"requiresPurityFacts,omitempty"`
	RequiresNilabilityFacts bool `json:"requiresNilabilityFacts,omitempty"`
	RequiresPackageBuild bool `json:"requiresPackageBuild,omitempty"`
	RunOnGenerated bool `json:"runOnGenerated"`
	RunDespiteTypeErrors bool `json:"runDespiteTypeErrors"`
	MinimumGoVersion string `json:"minimumGoVersion"`
	MaximumGoVersion string `json:"maximumGoVersion,omitempty"`
	Fixes []nativeFixSnapshot `json:"fixes"`
	OptionsDigest string `json:"optionsDigest"`
}

type nativeFixSnapshot struct {
	Name string `json:"name"`
	Safety rules.FixSafety `json:"safety"`
}

type nativePersistedDiagnostic struct {
	PackageID string `json:"packageId"`
	Diagnostic persistedDiagnostic `json:"diagnostic"`
}

func runNativePackageAnalysis(
	ctx context.Context,
	loaded PackageLoadResult,
	loadOptions PackageLoadOptions,
	cachePlan *packageCachePlan,
	registry *rules.Registry,
	typesSelection []rules.Selection,
	controlFlowSelection []rules.Selection,
	ssaSelection []rules.Selection,
) ([]rules.Diagnostic, []packageAbstention, error) {
	selection := make(
		[]rules.Selection,
		0,
		len(typesSelection) + len(controlFlowSelection) + len(ssaSelection),
	)
	selection = append(selection, typesSelection...)
	selection = append(selection, controlFlowSelection...)
	selection = append(selection, ssaSelection...)
	if len(selection) == 0 {
		return []rules.Diagnostic{}, []packageAbstention{}, nil
	}
	snapshots, err := nativeRuleSnapshots(
		registry,
		typesSelection,
		controlFlowSelection,
		ssaSelection,
	)
	if err != nil {
		return nil, nil, err
	}

	packageBuild := false
	for _, selected := range selection {
		metadata, _ := registry.Metadata(selected.ID)
		packageBuild = packageBuild || metadata.RequiresPackageBuild
	}
	key, cacheable := nativePackageCacheKey(loaded, loadOptions, cachePlan, packageBuild)
	// A run that reuses some roots' results analyzes only the others.
	cacheable = cacheable && loaded.analyze == nil
	statistics := statisticsFromContext(ctx)
	invalidHit := false
	// oversized reports that the key holds the marker of an entry too large
	// to store; the same inputs give the same entry, so it is not encoded
	// again.
	oversized := false
	if cacheable {
		encoded, found, err := cachePlan.options.Store.Get(ctx, key)
		if err != nil {
			return nil, nil, fmt.Errorf("read native analysis cache: %w", err)
		}
		oversized = found && bytes.Equal(encoded, nativeAnalysisOversizedMarker)
		if oversized {
			statistics.recordCacheLookup(false, false)
		} else if found {
			diagnostics, abstentions, restoreErr := restoreNativePackageCacheEntry(
				registry,
				selection,
				snapshots,
				loaded,
				encoded,
			)
			if restoreErr == nil {
				statistics.recordCacheLookup(true, false)
				return diagnostics, abstentions, nil
			}
			invalidHit = true
			statistics.recordCacheLookup(false, true)
		} else {
			statistics.recordCacheLookup(false, false)
		}
	}

	typedDiagnostics, abstentions, err := runTypes(ctx, loaded, registry, typesSelection)
	if err != nil {
		return nil, nil, err
	}
	if err := captureProfilePhase(ctx, ProfilePhaseTypes); err != nil {
		return nil, nil, err
	}
	controlFlowDiagnostics, err := RunControlFlow(ctx, loaded, registry, controlFlowSelection)
	if err != nil {
		return nil, nil, err
	}
	if err := captureProfilePhase(ctx, ProfilePhaseControlFlow); err != nil {
		return nil, nil, err
	}
	ssaDiagnostics, err := RunSSA(ctx, loaded, registry, ssaSelection)
	if err != nil {
		return nil, nil, err
	}
	if err := captureProfilePhase(ctx, ProfilePhaseSSA); err != nil {
		return nil, nil, err
	}
	diagnostics := make(
		[]rules.Diagnostic,
		0,
		len(typedDiagnostics) + len(controlFlowDiagnostics) + len(ssaDiagnostics),
	)
	diagnostics = append(diagnostics, typedDiagnostics...)
	diagnostics = append(diagnostics, controlFlowDiagnostics...)
	diagnostics = append(diagnostics, ssaDiagnostics...)
	diagnostics = OrderDiagnostics(diagnostics)

	if cacheable && !oversized {
		encoded, err := encodeNativePackageCacheEntry(
			selection,
			snapshots,
			loaded,
			diagnostics,
			abstentions,
		)
		if err != nil {
			return nil, nil, err
		}
		// An entry too large to store leaves the marker in its place.
		if encoded == nil {
			encoded = nativeAnalysisOversizedMarker
		}
		// An entry that failed to restore is replaced, or it would miss on
		// every run.
		write := cachePlan.options.Store.Put
		if invalidHit {
			write = cachePlan.options.Store.Replace
		}
		if err := write(ctx, key, encoded); err != nil {
			return nil, nil, fmt.Errorf("write native analysis cache: %w", err)
		}
		statistics.recordCacheWrite()
	}
	return diagnostics, abstentions, nil
}

// nativeAnalysisOversizedMarker is stored, in place of a native analysis
// entry that exceeds the store's size limit, under the key that entry
// would have. It is not JSON, so it never restores as an entry.
var nativeAnalysisOversizedMarker = []byte("glippy-native-analysis-oversized-v1")

func nativePackageCacheKey(
	loaded PackageLoadResult,
	loadOptions PackageLoadOptions,
	plan *packageCachePlan,
	packageBuild bool,
) (cache.Key, bool) {
	if plan == nil {
		return cache.Key{}, false
	}
	key, err := buildPackageCacheKey(
		packageCacheKeyInput{
			PackageBuild: packageBuild,
			Namespace: "native-analysis-v1",
			ToolVersion: plan.options.ToolVersion,
			BuildGoVersion: plan.options.BuildGoVersion,
			SourceGoVersion: plan.options.SourceGoVersion,
			Configuration: plan.options.Configuration,
			Rules: plan.rules,
			CGOEnabled: plan.options.CGOEnabled,
			FormatterMode: plan.options.FormatterMode,
			LoadOptions: loadOptions,
			Loaded: loaded,
			Facts: nativeEffectCacheDigests(loaded.effectFacts),
		},
	)
	if err != nil {
		return cache.Key{}, false
	}
	return key, true
}

func nativeRuleSnapshots(
	registry *rules.Registry,
	typesSelection []rules.Selection,
	controlFlowSelection []rules.Selection,
	ssaSelection []rules.Selection,
) ([]nativeRuleSnapshot, error) {
	if _, _, err := prepareTypesRules(registry, typesSelection); err != nil {
		return nil, err
	}
	if _, err := prepareControlFlowRules(registry, controlFlowSelection); err != nil {
		return nil, err
	}
	if _, err := prepareSSARules(registry, ssaSelection); err != nil {
		return nil, err
	}
	selection := make(
		[]rules.Selection,
		0,
		len(typesSelection) + len(controlFlowSelection) + len(ssaSelection),
	)
	selection = append(selection, typesSelection...)
	selection = append(selection, controlFlowSelection...)
	selection = append(selection, ssaSelection...)
	sort.Slice(
		selection,
		func(left, right int) bool {
			return selection[left].ID < selection[right].ID
		},
	)
	snapshots := make([]nativeRuleSnapshot, len(selection))
	for index, selected := range selection {
		rule, found := registry.Lookup(selected.ID)
		if !found {
			return nil, fmt.Errorf(
				"native analysis cache selected rule %q is unknown",
				selected.ID,
			)
		}
		metadata, _ := registry.Metadata(selected.ID)
		execution := ""
		switch selected.Requirement {
		case rules.RequireTypes:
			if _, packageWide := rule.(rules.PackageRule); packageWide {
				execution = "package"
			} else {
				execution = "types"
			}
		case rules.RequireControlFlow:
			execution = "control-flow"
		case rules.RequireSSA:
			execution = "ssa"
		default:
			return nil, fmt.Errorf(
				"native analysis cache selected rule %q has invalid requirement",
				selected.ID,
			)
		}
		fixes := make([]nativeFixSnapshot, len(metadata.Fixes))
		for fixIndex, fix := range metadata.Fixes {
			fixes[fixIndex] = nativeFixSnapshot{Name: fix.Name, Safety: fix.Safety}
		}
		optionsDigest := cache.DigestOf(selected.Options.CanonicalBytes())
		snapshots[index] = nativeRuleSnapshot{
			ID: selected.ID,
			Severity: selected.Severity,
			Requirement: selected.Requirement,
			Execution: execution,
			NodeInterests: slices.Clone(metadata.NodeInterests),
			RequiresDependencySyntax: metadata.RequiresDependencySyntax,
			RequiresEffectFacts: metadata.RequiresEffectFacts,
			RequiresPurityFacts: metadata.RequiresPurityFacts,
			RequiresNilabilityFacts: metadata.RequiresNilabilityFacts,
			RequiresPackageBuild: metadata.RequiresPackageBuild,
			RunOnGenerated: metadata.RunOnGenerated,
			RunDespiteTypeErrors: metadata.RunDespiteTypeErrors,
			MinimumGoVersion: metadata.MinimumGoVersion,
			MaximumGoVersion: metadata.MaximumGoVersion,
			Fixes: fixes,
			OptionsDigest: hex.EncodeToString(optionsDigest[:]),
		}
	}
	return snapshots, nil
}

// nativeEffectCacheDigests binds the effect facts and the embedded
// nilability library models, so a binary whose models differ never reuses a
// native result.
func nativeEffectCacheDigests(facts *nativeEffectFacts) map[string]cache.Digest {
	digests := map[string]cache.Digest{
		"nilability-models-v1": cache.Digest(models.EmbeddedDigest()),
	}
	if facts != nil {
		digests["native-effects-v44"] = facts.digest()
	}
	return digests
}

func nativeSourceOwners(loaded PackageLoadResult) (map[string]string, error) {
	packages_, err := canonicalPackages(loaded.Packages)
	if err != nil {
		return nil, err
	}
	files, err := canonicalTypedFiles(packages_, loaded.Sources)
	if err != nil {
		return nil, err
	}
	owners := make(map[string]string, len(files))
	for _, work := range files {
		owners[work.file.path] = work.package_.ID
	}
	return owners, nil
}

// encodeNativePackageCacheEntry encodes a native analysis entry, or returns
// nil when it exceeds the store's size limit.
func encodeNativePackageCacheEntry(
	selection []rules.Selection,
	snapshots []nativeRuleSnapshot,
	loaded PackageLoadResult,
	diagnostics []rules.Diagnostic,
	abstentions []packageAbstention,
) ([]byte, error) {
	if len(selection) == 0 || len(snapshots) != len(selection) {
		return nil, fmt.Errorf("encode native analysis cache entry requires selected rules")
	}
	if err := validateCanonicalDiagnostics(diagnostics); err != nil {
		return nil, err
	}
	owners, err := nativeSourceOwners(loaded)
	if err != nil {
		return nil, err
	}
	entry := nativePackageCacheEntry{
		Version: nativePackageCacheEntryVersion,
		Requirement: rules.MaximumRequirement(selection),
		Rules: slices.Clone(snapshots),
		Diagnostics: make([]nativePersistedDiagnostic, len(diagnostics)),
		Abstentions: make([]nativePersistedAbstention, len(abstentions)),
	}
	for index, abstention := range abstentions {
		entry.Abstentions[index] = nativePersistedAbstention(abstention)
	}
	for index, diagnostic := range diagnostics {
		owner, found := owners[diagnostic.Path]
		if !found {
			return nil, fmt.Errorf("native diagnostic %d source is not owned", index)
		}
		entry.Diagnostics[index] = nativePersistedDiagnostic{
			PackageID: owner,
			Diagnostic: persistDiagnostic(diagnostic),
		}
	}
	encoded, err := json.Marshal(entry)
	if err != nil {
		return nil, fmt.Errorf("encode native analysis cache entry: %w", err)
	}
	// An entry too large to store is not an error: the run keeps its
	// findings and the caller stores a marker instead.
	if len(encoded) > cache.MaxEntrySize {
		return nil, nil
	}
	return encoded, nil
}

func restoreNativePackageCacheEntry(
	registry *rules.Registry,
	selection []rules.Selection,
	snapshots []nativeRuleSnapshot,
	loaded PackageLoadResult,
	encoded []byte,
) ([]rules.Diagnostic, []packageAbstention, error) {
	if registry == nil || len(selection) == 0 || len(snapshots) != len(selection) {
		return nil, nil, fmt.Errorf(
			"restore native analysis cache entry requires selected rules",
		)
	}
	entry, err := decodeNativePackageCacheEntry(encoded)
	if err != nil {
		return nil, nil, err
	}
	if entry.Requirement != rules.MaximumRequirement(selection) {
		return nil, nil, fmt.Errorf("native analysis cache requirement is stale")
	}
	if !reflect.DeepEqual(entry.Rules, snapshots) {
		return nil, nil, fmt.Errorf("native analysis cache rule metadata is stale")
	}
	owners, err := nativeSourceOwners(loaded)
	if err != nil {
		return nil, nil, err
	}
	type activeRule struct {
		metadata rules.Metadata
		severity rules.Severity
	}
	active := make(map[string]activeRule, len(selection))
	for _, selected := range selection {
		if _, duplicate := active[selected.ID]; duplicate {
			return nil, nil, fmt.Errorf(
				"native analysis cache selected rule %q is duplicated",
				selected.ID,
			)
		}
		rule, found := registry.Lookup(selected.ID)
		if !found {
			return nil, nil, fmt.Errorf(
				"native analysis cache selected rule %q is unknown",
				selected.ID,
			)
		}
		if _, adapted := rule.(*packageAnalyzerRule); adapted {
			return nil, nil, fmt.Errorf(
				"native analysis cache selected rule %q is adapted",
				selected.ID,
			)
		}
		metadata, _ := registry.Metadata(selected.ID)
		if metadata.Requirement != selected.Requirement ||
			metadata.Requirement < rules.RequireTypes {
			return nil, nil, fmt.Errorf(
				"native analysis cache selected rule %q has stale metadata",
				selected.ID,
			)
		}
		active[selected.ID] = activeRule{metadata: metadata, severity: selected.Severity}
	}

	diagnostics := make([]rules.Diagnostic, len(entry.Diagnostics))
	for index, persisted := range entry.Diagnostics {
		diagnostic, err := restorePersistedDiagnostic(persisted.Diagnostic)
		if err != nil {
			return nil, nil, fmt.Errorf(
				"restore cached native diagnostic %d: %w",
				index,
				err,
			)
		}
		execution, found := active[diagnostic.RuleID]
		if !found {
			return nil, nil, fmt.Errorf(
				"cached native diagnostic %d rule is not selected",
				index,
			)
		}
		if owner, found := owners[diagnostic.Path]; !found || owner != persisted.PackageID {
			return nil, nil, fmt.Errorf(
				"cached native diagnostic %d source is not owned",
				index,
			)
		}
		file, found := loaded.Sources.Lookup(diagnostic.Path)
		if !found {
			return nil, nil, fmt.Errorf(
				"cached native diagnostic %d source is missing",
				index,
			)
		}
		if file.Metadata().Generated && !execution.metadata.RunOnGenerated {
			return nil, nil, fmt.Errorf(
				"cached native diagnostic %d is in an ineligible generated source",
				index,
			)
		}
		finding := rules.Finding{
			MessageKey: diagnostic.MessageKey,
			Message: diagnostic.Message,
			Range: diagnostic.Range,
			Label: diagnostic.Label,
			Related: diagnostic.Related,
			Notes: diagnostic.Notes,
			Help: diagnostic.Help,
			Fixes: diagnostic.Fixes,
			WithheldFixes: diagnostic.WithheldFixes,
			WidenedFromPoint: diagnostic.WidenedFromPoint,
		}
		validated, err := diagnosticForFinding(
			file,
			execution.metadata,
			execution.severity,
			finding,
		)
		if err != nil {
			return nil, nil, fmt.Errorf(
				"validate cached native diagnostic %d: %w",
				index,
				err,
			)
		}
		if !reflect.DeepEqual(validated, diagnostic) {
			return nil, nil, fmt.Errorf(
				"cached native diagnostic %d identity is stale",
				index,
			)
		}
		diagnostics[index] = diagnostic
	}
	if err := validateCanonicalDiagnostics(diagnostics); err != nil {
		return nil, nil, err
	}
	abstentions := make([]packageAbstention, len(entry.Abstentions))
	ownedPackages := make(map[string]bool, len(owners))
	for _, owner := range owners {
		ownedPackages[owner] = true
	}
	seen := make(map[packageAbstention]bool, len(entry.Abstentions))
	reported := make(map[packageAbstention]bool, len(diagnostics))
	for _, diagnostic := range diagnostics {
		reported[packageAbstention{owners[diagnostic.Path], diagnostic.RuleID}] = true
	}
	for index, persisted := range entry.Abstentions {
		abstention := packageAbstention(persisted)
		_, found := active[abstention.RuleID]
		rule, _ := registry.Lookup(abstention.RuleID)
		if _, packageRule := rule.(rules.PackageRule); !found || !packageRule {
			return nil, nil, fmt.Errorf(
				"cached native abstention %d rule is not a selected package rule",
				index,
			)
		}
		if reported[abstention] {
			return nil, nil, fmt.Errorf(
				"cached native abstention %d package has findings",
				index,
			)
		}
		if !ownedPackages[abstention.PackageID] || seen[abstention] {
			return nil, nil, fmt.Errorf(
				"cached native abstention %d package is not owned once",
				index,
			)
		}
		seen[abstention] = true
		abstentions[index] = abstention
	}
	return diagnostics, abstentions, nil
}

func decodeNativePackageCacheEntry(encoded []byte) (nativePackageCacheEntry, error) {
	if len(encoded) == 0 || len(encoded) > cache.MaxEntrySize {
		return nativePackageCacheEntry{}, fmt.Errorf(
			"native analysis cache entry size %d is outside 1..%d",
			len(encoded),
			cache.MaxEntrySize,
		)
	}
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.DisallowUnknownFields()
	var entry nativePackageCacheEntry
	if err := decoder.Decode(&entry); err != nil {
		return nativePackageCacheEntry{}, fmt.Errorf(
			"decode native analysis cache entry: %w",
			err,
		)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nativePackageCacheEntry{}, fmt.Errorf(
			"decode native analysis cache entry trailing data",
		)
	}
	canonical, err := json.Marshal(entry)
	if err != nil {
		return nativePackageCacheEntry{}, fmt.Errorf(
			"re-encode native analysis cache entry: %w",
			err,
		)
	}
	if !bytes.Equal(canonical, encoded) {
		return nativePackageCacheEntry{}, fmt.Errorf(
			"native analysis cache entry is not canonically encoded",
		)
	}
	if entry.Version != nativePackageCacheEntryVersion {
		return nativePackageCacheEntry{}, fmt.Errorf(
			"native analysis cache entry version %d is unsupported",
			entry.Version,
		)
	}
	if entry.Requirement < rules.RequireTypes ||
		entry.Requirement > rules.RequireSSA ||
		entry.Rules == nil ||
		entry.Diagnostics == nil {
		return nativePackageCacheEntry{}, fmt.Errorf(
			"native analysis cache entry identity is incomplete",
		)
	}
	return entry, nil
}
