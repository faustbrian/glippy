package analysis

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strings"
	"time"

	"golang.org/x/tools/go/packages"

	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

const packageAnalyzerCacheEntryVersion = 6

// PackageCacheOptions binds a caller-owned persistent store to the complete
// non-source identity of one typed analysis run. Source, package, module,
// workspace, environment, export, overlay, and imported-fact inputs are
// derived from the exact package load.
type PackageCacheOptions struct {
	Store *cache.Store
	ToolVersion string
	BuildGoVersion string
	SourceGoVersion string
	Configuration cache.Digest
	CGOEnabled bool
	FormatterMode string
	// WholeRun also caches the whole run's analysis under a key built
	// before anything is loaded, so an unchanged run skips loading and
	// type-checking entirely. Runs with a package session ignore it.
	WholeRun bool
	// PartialRoots lets a whole run that misses load only the roots a
	// change reached, when what the others report cannot depend on which
	// roots load. The unchanged roots they import then load as effect
	// layers, which costs about what loading them as roots saves until
	// their facts are restored too, so the CLI leaves it off.
	PartialRoots bool
}

type packageCachePlan struct {
	options PackageCacheOptions
	rules []cache.RuleInput
	// keepListing tells the whole-run cache to keep its key listing for an
	// in-process fact analyzer's metadata; listing is that listing.
	keepListing bool
	listing *packageCacheListing
}

// packageCacheListing is one go list run of a load's patterns with every
// package's dependencies, and the time it started.
type packageCacheListing struct {
	options PackageLoadOptions
	packages []*packages.Package
	listed time.Time
}

// reusableListing returns the packages a listing without tests of the
// dependencies and the load's patterns would have as roots, and when the
// key listing started, if that listing was of the same load and holds every
// dependency. A non-test package imports only non-test packages, so these
// roots reach the same graph that listing would. The listing is released
// either way, since nothing else reads it.
func (p *packageCachePlan) reusableListing(
	options PackageLoadOptions,
	dependencies []string,
) (time.Time, []*packages.Package, bool) {
	if p == nil || p.listing == nil {
		return time.Time{}, nil, false
	}
	listing := p.listing
	p.listing = nil
	if !samePackageListing(listing.options, options) {
		return time.Time{}, nil, false
	}
	plain := make(map[string]*packages.Package)
	testMains := make(map[string]bool)
	packages.Visit(
		listing.packages,
		nil,
		func(pkg *packages.Package) {
			if pkg.ForTest != "" {
				testMains[pkg.ForTest + ".test"] = true
				return
			}
			plain[pkg.ID] = pkg
		},
	)
	isTestMain := func(pkg *packages.Package) bool {
		return testMains[pkg.ID] && pkg.ID == pkg.PkgPath && pkg.Name == "main"
	}
	byPath := make(map[string]*packages.Package, len(plain))
	for _, pkg := range plain {
		if !isTestMain(pkg) {
			byPath[pkg.PkgPath] = pkg
		}
	}
	roots := make([]*packages.Package, 0, len(dependencies) + len(listing.packages))
	for _, path := range dependencies {
		pkg, found := byPath[path]
		if !found {
			return time.Time{}, nil, false
		}
		roots = append(roots, pkg)
	}
	for _, root := range listing.packages {
		if root.ForTest == "" && !isTestMain(root) {
			roots = append(roots, root)
		}
	}
	return listing.listed, roots, true
}

// samePackageListing reports whether two loads give go list the same
// directory, patterns, environment, build flags and overlay, so it lists the
// same packages for both, apart from whether tests are included.
func samePackageListing(left, right PackageLoadOptions) bool {
	return left.Dir == right.Dir &&
		slices.Equal(left.Patterns, right.Patterns) &&
		slices.Equal(left.Env, right.Env) &&
		slices.Equal(left.BuildTags, right.BuildTags) &&
		left.ModuleMode == right.ModuleMode &&
		left.AllowNetwork == right.AllowNetwork &&
		left.GOOS == right.GOOS &&
		left.GOARCH == right.GOARCH &&
		reflect.DeepEqual(left.Overlay, right.Overlay)
}

// keyInput returns the identity a run's cache keys share: the tool, its
// configuration and rules, and the build selection.
func (p *packageCachePlan) keyInput(options PackageLoadOptions) cache.KeyInput {
	return cache.KeyInput{
		ToolVersion: p.options.ToolVersion,
		BuildGoVersion: p.options.BuildGoVersion,
		SourceGoVersion: p.options.SourceGoVersion,
		Configuration: p.options.Configuration,
		Rules: p.rules,
		BuildTags: options.BuildTags,
		GOOS: options.GOOS,
		GOARCH: options.GOARCH,
		CGOEnabled: p.options.CGOEnabled,
		FormatterMode: p.options.FormatterMode,
	}
}

func preparePackageCachePlan(
	options *PackageCacheOptions,
	selection []rules.Selection,
	loadOptions PackageLoadOptions,
) (*packageCachePlan, error) {
	if options == nil {
		return nil, nil
	}
	if options.Store == nil {
		return nil, fmt.Errorf("package analysis cache requires a store")
	}
	values := []struct {
		name string
		value string
	}{
		{name: "tool version", value: options.ToolVersion},
		{name: "build Go version", value: options.BuildGoVersion},
		{name: "source Go version", value: options.SourceGoVersion},
		{name: "formatter mode", value: options.FormatterMode},
	}
	for _, value := range values {
		if strings.TrimSpace(value.value) == "" {
			return nil, fmt.Errorf("package analysis cache %s is required", value.name)
		}
	}
	if options.Configuration == (cache.Digest{}) {
		return nil, fmt.Errorf("package analysis cache configuration digest is required")
	}
	if err := validatePackageCacheLoadIdentity(loadOptions, options.CGOEnabled); err != nil {
		return nil, err
	}
	inputs := make([]cache.RuleInput, len(selection))
	for index, selected := range selection {
		inputs[index] = cache.RuleInput{
			ID: selected.ID,
			Severity: string(selected.Severity),
			Options: cache.DigestOf(selected.Options.CanonicalBytes()),
		}
	}
	return &packageCachePlan{options: *options, rules: inputs}, nil
}

type persistedRange struct {
	Start int `json:"start"`
	End int `json:"end"`
}

type persistedRelated struct {
	Range persistedRange `json:"range"`
	Message string `json:"message"`
	Label string `json:"label"`
}

type persistedEdit struct {
	Range persistedRange `json:"range"`
	NewText string `json:"newText"`
}

type persistedImportRequirement struct {
	Path string `json:"path"`
	Name string `json:"name"`
}

type persistedFix struct {
	Name string `json:"name"`
	Safety rules.FixSafety `json:"safety"`
	Edits []persistedEdit `json:"edits"`
	RequiredImports []persistedImportRequirement `json:"requiredImports"`
}

type persistedWithheldFix struct {
	Name string `json:"name"`
	Reason rules.FixWithholdingReason `json:"reason"`
	Message string `json:"message"`
}

type persistedDiagnostic struct {
	RuleID string `json:"rule"`
	Severity rules.Severity `json:"severity"`
	MessageKey string `json:"messageKey"`
	Message string `json:"message"`
	Path string `json:"path"`
	Digest string `json:"digest"`
	Range persistedRange `json:"range"`
	Label string `json:"label"`
	Related []persistedRelated `json:"related"`
	Notes []string `json:"notes"`
	Help string `json:"help"`
	Fixes []persistedFix `json:"fixes"`
	WithheldFixes []persistedWithheldFix `json:"withheldFixes"`
	WidenedFromPoint bool `json:"widenedFromPoint"`
}

type packageAnalyzerCacheEntry struct {
	Version int `json:"version"`
	RuleID string `json:"rule"`
	PackageID string `json:"packageId"`
	PackagePath string `json:"packagePath"`
	Diagnostics []persistedDiagnostic `json:"diagnostics"`
	FactSnapshots []packageFactSnapshot `json:"factSnapshots"`
}

func (r *packageAnalyzerRule) encodePackageCacheEntry(
	pkg *packages.Package,
	diagnostics []rules.Diagnostic,
	facts *analyzerFactSet,
) ([]byte, error) {
	if r == nil || strings.TrimSpace(r.metadata.ID) == "" || len(r.steps) == 0 {
		return nil, fmt.Errorf(
			"encode package analyzer cache entry requires a rule and execution plan",
		)
	}
	if pkg == nil ||
		strings.TrimSpace(pkg.ID) == "" ||
		pkg.Types == nil ||
		pkg.Types.Path() == "" {
		return nil, fmt.Errorf(
			"encode package analyzer cache entry requires an identified typed package",
		)
	}
	if facts == nil {
		return nil, fmt.Errorf("encode package analyzer cache entry requires facts")
	}
	if err := validateCanonicalDiagnostics(diagnostics); err != nil {
		return nil, err
	}
	entry := packageAnalyzerCacheEntry{
		Version: packageAnalyzerCacheEntryVersion,
		RuleID: r.metadata.ID,
		PackageID: pkg.ID,
		PackagePath: pkg.Types.Path(),
		Diagnostics: make([]persistedDiagnostic, len(diagnostics)),
		FactSnapshots: make([]packageFactSnapshot, len(r.steps)),
	}
	for index, diagnostic := range diagnostics {
		entry.Diagnostics[index] = persistDiagnostic(diagnostic)
	}
	for index, step := range r.steps {
		encoded, err := facts.encodePackageFactSnapshot(step.original, pkg.Types)
		if err != nil {
			return nil, fmt.Errorf(
				"encode analyzer %q facts: %w",
				step.original.Name,
				err,
			)
		}
		snapshot, err := decodePackageFactSnapshot(encoded)
		if err != nil {
			return nil, fmt.Errorf(
				"decode analyzer %q facts: %w",
				step.original.Name,
				err,
			)
		}
		entry.FactSnapshots[index] = snapshot
	}
	encoded, err := json.Marshal(entry)
	if err != nil {
		return nil, fmt.Errorf("encode package analyzer cache entry: %w", err)
	}
	if len(encoded) > cache.MaxEntrySize {
		return nil, fmt.Errorf(
			"package analyzer cache entry is %d bytes; maximum is %d",
			len(encoded),
			cache.MaxEntrySize,
		)
	}
	return encoded, nil
}

func (r *packageAnalyzerRule) restorePackageCacheEntry(
	pkg *packages.Package,
	sources PackageSourceSet,
	owners map[string]string,
	severity rules.Severity,
	facts *analyzerFactSet,
	encoded []byte,
) ([]rules.Diagnostic, error) {
	if r == nil || strings.TrimSpace(r.metadata.ID) == "" || len(r.steps) == 0 {
		return nil, fmt.Errorf(
			"restore package analyzer cache entry requires a rule and execution plan",
		)
	}
	if pkg == nil ||
		strings.TrimSpace(pkg.ID) == "" ||
		pkg.Types == nil ||
		pkg.Types.Path() == "" {
		return nil, fmt.Errorf(
			"restore package analyzer cache entry requires an identified typed package",
		)
	}
	if facts == nil {
		return nil, fmt.Errorf("restore package analyzer cache entry requires facts")
	}
	entry, err := decodePackageAnalyzerCacheEntry(encoded)
	if err != nil {
		return nil, err
	}
	if entry.RuleID != r.metadata.ID {
		return nil, fmt.Errorf(
			"package analyzer cache rule %q does not match %q",
			entry.RuleID,
			r.metadata.ID,
		)
	}
	if entry.PackageID != pkg.ID || entry.PackagePath != pkg.Types.Path() {
		return nil, fmt.Errorf(
			"package analyzer cache package identity does not match %q",
			pkg.ID,
		)
	}
	if len(entry.FactSnapshots) != len(r.steps) {
		return nil, fmt.Errorf(
			"package analyzer cache fact plan has %d steps; want %d",
			len(entry.FactSnapshots),
			len(r.steps),
		)
	}
	diagnostics := make([]rules.Diagnostic, len(entry.Diagnostics))
	for index, persisted := range entry.Diagnostics {
		diagnostic, err := restorePersistedDiagnostic(persisted)
		if err != nil {
			return nil, fmt.Errorf("restore cached diagnostic %d: %w", index, err)
		}
		file, found := sources.Lookup(diagnostic.Path)
		if !found || owners[diagnostic.Path] != pkg.ID {
			return nil, fmt.Errorf(
				"cached diagnostic %d source is not owned by package %q",
				index,
				pkg.ID,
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
		validated, err := diagnosticForFinding(file, r.metadata, severity, finding)
		if err != nil {
			return nil, fmt.Errorf("validate cached diagnostic %d: %w", index, err)
		}
		if !reflect.DeepEqual(validated, diagnostic) {
			return nil, fmt.Errorf("cached diagnostic %d identity is stale", index)
		}
		diagnostics[index] = diagnostic
	}
	if err := validateCanonicalDiagnostics(diagnostics); err != nil {
		return nil, err
	}

	candidate := cloneAnalyzerFactSet(facts)
	for index, snapshot := range entry.FactSnapshots {
		step := r.steps[index].original
		if snapshot.Analyzer != step.Name || snapshot.PackagePath != pkg.Types.Path() {
			return nil, fmt.Errorf(
				"package analyzer cache fact snapshot %d identity is stale",
				index,
			)
		}
		snapshotBytes, err := json.Marshal(snapshot)
		if err != nil {
			return nil, fmt.Errorf("encode cached fact snapshot %d: %w", index, err)
		}
		if err := candidate.restorePackageFactSnapshot(step, pkg, snapshotBytes);
			err != nil {
			return nil, fmt.Errorf("restore cached fact snapshot %d: %w", index, err)
		}
	}
	facts.packageValues = candidate.packageValues
	facts.objectViews = candidate.objectViews
	facts.packages = candidate.packages
	return diagnostics, nil
}

func decodePackageAnalyzerCacheEntry(encoded []byte) (packageAnalyzerCacheEntry, error) {
	if len(encoded) == 0 || len(encoded) > cache.MaxEntrySize {
		return packageAnalyzerCacheEntry{}, fmt.Errorf(
			"package analyzer cache entry size %d is outside 1..%d",
			len(encoded),
			cache.MaxEntrySize,
		)
	}
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.DisallowUnknownFields()
	var entry packageAnalyzerCacheEntry
	if err := decoder.Decode(&entry); err != nil {
		return packageAnalyzerCacheEntry{}, fmt.Errorf(
			"decode package analyzer cache entry: %w",
			err,
		)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return packageAnalyzerCacheEntry{}, fmt.Errorf(
			"decode package analyzer cache entry trailing data",
		)
	}
	canonical, err := json.Marshal(entry)
	if err != nil {
		return packageAnalyzerCacheEntry{}, fmt.Errorf(
			"re-encode package analyzer cache entry: %w",
			err,
		)
	}
	if !bytes.Equal(canonical, encoded) {
		return packageAnalyzerCacheEntry{}, fmt.Errorf(
			"package analyzer cache entry is not canonically encoded",
		)
	}
	if entry.Version != packageAnalyzerCacheEntryVersion {
		return packageAnalyzerCacheEntry{}, fmt.Errorf(
			"package analyzer cache entry version %d is unsupported",
			entry.Version,
		)
	}
	if strings.TrimSpace(entry.RuleID) == "" ||
		strings.TrimSpace(entry.PackageID) == "" ||
		strings.TrimSpace(entry.PackagePath) == "" ||
		entry.Diagnostics == nil ||
		entry.FactSnapshots == nil {
		return packageAnalyzerCacheEntry{}, fmt.Errorf(
			"package analyzer cache entry identity is incomplete",
		)
	}
	return entry, nil
}

func persistDiagnostic(diagnostic rules.Diagnostic) persistedDiagnostic {
	var related []persistedRelated
	if diagnostic.Related != nil {
		related = make([]persistedRelated, len(diagnostic.Related))
	}
	for index, item := range diagnostic.Related {
		related[index] = persistedRelated{
			Range: persistRange(item.Range),
			Message: item.Message,
			Label: item.Label,
		}
	}
	var fixes []persistedFix
	if diagnostic.Fixes != nil {
		fixes = make([]persistedFix, len(diagnostic.Fixes))
	}
	for index, fix := range diagnostic.Fixes {
		var edits []persistedEdit
		if fix.Edits != nil {
			edits = make([]persistedEdit, len(fix.Edits))
		}
		for editIndex, edit := range fix.Edits {
			edits[editIndex] = persistedEdit{
				Range: persistRange(edit.Range),
				NewText: edit.NewText,
			}
		}
		var requirements []persistedImportRequirement
		if fix.RequiredImports != nil {
			requirements = make([]persistedImportRequirement, len(fix.RequiredImports))
		}
		for requirementIndex, requirement := range fix.RequiredImports {
			requirements[requirementIndex] = persistedImportRequirement{
				Path: requirement.Path,
				Name: requirement.Name,
			}
		}
		fixes[index] = persistedFix{
			Name: fix.Name,
			Safety: fix.Safety,
			Edits: edits,
			RequiredImports: requirements,
		}
	}
	var withheldFixes []persistedWithheldFix
	if diagnostic.WithheldFixes != nil {
		withheldFixes = make([]persistedWithheldFix, len(diagnostic.WithheldFixes))
	}
	for index, fix := range diagnostic.WithheldFixes {
		withheldFixes[index] = persistedWithheldFix{
			Name: fix.Name,
			Reason: fix.Reason,
			Message: fix.Message,
		}
	}
	return persistedDiagnostic{
		RuleID: diagnostic.RuleID,
		Severity: diagnostic.Severity,
		MessageKey: diagnostic.MessageKey,
		Message: diagnostic.Message,
		Path: diagnostic.Path,
		Digest: hex.EncodeToString(diagnostic.Digest[:]),
		Range: persistRange(diagnostic.Range),
		Label: diagnostic.Label,
		Related: related,
		Notes: slices.Clone(diagnostic.Notes),
		Help: diagnostic.Help,
		Fixes: fixes,
		WithheldFixes: withheldFixes,
		WidenedFromPoint: diagnostic.WidenedFromPoint,
	}
}

func restorePersistedDiagnostic(persisted persistedDiagnostic) (rules.Diagnostic, error) {
	digestBytes, err := hex.DecodeString(persisted.Digest)
	if err != nil ||
		len(digestBytes) != len(source.Digest{}) ||
		persisted.Digest != hex.EncodeToString(digestBytes) {
		return rules.Diagnostic{}, fmt.Errorf("diagnostic source digest is invalid")
	}
	var digest source.Digest
	copy(digest[:], digestBytes)
	var related []rules.Related
	if persisted.Related != nil {
		related = make([]rules.Related, len(persisted.Related))
	}
	for index, item := range persisted.Related {
		related[index] = rules.Related{
			Range: restoreRange(item.Range),
			Message: item.Message,
			Label: item.Label,
		}
	}
	var fixes []rules.Fix
	if persisted.Fixes != nil {
		fixes = make([]rules.Fix, len(persisted.Fixes))
	}
	for index, fix := range persisted.Fixes {
		var edits []rules.Edit
		if fix.Edits != nil {
			edits = make([]rules.Edit, len(fix.Edits))
		}
		for editIndex, edit := range fix.Edits {
			edits[editIndex] = rules.Edit{
				Range: restoreRange(edit.Range),
				NewText: edit.NewText,
			}
		}
		var requirements []rules.ImportRequirement
		if fix.RequiredImports != nil {
			requirements = make([]rules.ImportRequirement, len(fix.RequiredImports))
		}
		for requirementIndex, requirement := range fix.RequiredImports {
			restored := rules.ImportRequirement{
				Path: requirement.Path,
				Name: requirement.Name,
			}
			if err := restored.Validate(); err != nil {
				return rules.Diagnostic{}, fmt.Errorf(
					"fix %q required import %d is invalid: %w",
					fix.Name,
					requirementIndex,
					err,
				)
			}
			requirements[requirementIndex] = restored
		}
		fixes[index] = rules.Fix{
			Name: fix.Name,
			Safety: fix.Safety,
			Edits: edits,
			RequiredImports: requirements,
		}
	}
	var withheldFixes []rules.WithheldFix
	if persisted.WithheldFixes != nil {
		withheldFixes = make([]rules.WithheldFix, len(persisted.WithheldFixes))
	}
	for index, fix := range persisted.WithheldFixes {
		withheldFixes[index] = rules.WithheldFix{
			Name: fix.Name,
			Reason: fix.Reason,
			Message: fix.Message,
		}
	}
	return rules.Diagnostic{
		RuleID: persisted.RuleID,
		Severity: persisted.Severity,
		MessageKey: persisted.MessageKey,
		Message: persisted.Message,
		Path: persisted.Path,
		Digest: digest,
		Range: restoreRange(persisted.Range),
		Label: persisted.Label,
		Related: related,
		Notes: slices.Clone(persisted.Notes),
		Help: persisted.Help,
		Fixes: fixes,
		WithheldFixes: withheldFixes,
		WidenedFromPoint: persisted.WidenedFromPoint,
	}, nil
}

func validateCanonicalDiagnostics(diagnostics []rules.Diagnostic) error {
	if diagnostics == nil {
		return fmt.Errorf("package analyzer cache diagnostics are required")
	}
	ordered := OrderDiagnostics(diagnostics)
	if !reflect.DeepEqual(ordered, diagnostics) {
		return fmt.Errorf("package analyzer cache diagnostics are unordered")
	}
	for index := 1; index < len(diagnostics); index++ {
		if reflect.DeepEqual(diagnostics[index - 1], diagnostics[index]) {
			return fmt.Errorf("package analyzer cache diagnostics are duplicated")
		}
	}
	return nil
}

func cloneAnalyzerFactSet(facts *analyzerFactSet) *analyzerFactSet {
	clone := newAnalyzerFactSet()
	for key, value := range facts.packageValues {
		clone.packageValues[key] = bytes.Clone(value)
	}
	for key, view := range facts.objectViews {
		clonedView := &objectFactView{
			values: make(map[objectFactKey][]byte, len(view.values)),
			order: make(map[objectFactKey]int, len(view.order)),
		}
		for fact, value := range view.values {
			clonedView.values[fact] = bytes.Clone(value)
		}
		for fact, order := range view.order {
			clonedView.order[fact] = order
		}
		clone.objectViews[key] = clonedView
	}
	for package_, loaded := range facts.packages {
		clone.packages[package_] = loaded
	}
	return clone
}

func persistRange(range_ source.Range) persistedRange {
	return persistedRange{Start: range_.Start, End: range_.End}
}

func restoreRange(range_ persistedRange) source.Range {
	return source.Range{Start: range_.Start, End: range_.End}
}
