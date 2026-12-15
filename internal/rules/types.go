// Package rules defines native lint-rule contracts and canonical metadata.
package rules

import (
	"github.com/faustbrian/glippy/internal/nilability"
	"context"
	"maps"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"slices"
	"sync"

	"github.com/faustbrian/glippy/internal/contracts"
	"github.com/faustbrian/glippy/internal/source"
	"golang.org/x/mod/module"
	"golang.org/x/tools/go/cfg"
	"golang.org/x/tools/go/ssa"
	"golang.org/x/tools/go/types/typeutil"
)

// Requirement is the most expensive representation a rule requires.
type Requirement uint8

const (
	RequireLexical Requirement = iota
	RequireSyntax
	RequireTypes
	RequireControlFlow
	RequireSSA
)

func (r Requirement) String() string {
	switch r {
	case RequireLexical:
		return "lexical source"
	case RequireSyntax:
		return "syntax"
	case RequireTypes:
		return "types"
	case RequireControlFlow:
		return "control flow"
	case RequireSSA:
		return "SSA"
	default:
		return fmt.Sprintf("requirement(%d)", r)
	}
}

// Severity is the configured diagnostic level for one rule.
type Severity string

const (
	SeverityOff Severity = "off"
	SeverityWarn Severity = "warn"
	SeverityError Severity = "error"
)

// LintLevel is one command-line diagnostic policy compatible with Clippy's
// allow, warn, deny, and forbid model.
type LintLevel string

const (
	LintAllow LintLevel = "allow"
	LintWarn LintLevel = "warn"
	LintDeny LintLevel = "deny"
	LintForbid LintLevel = "forbid"
)

// LintLevelDirective applies one ordered level to exact rule IDs or preset
// groups. A forbidden rule cannot be lowered by a later directive.
type LintLevelDirective struct {
	Level LintLevel
	Targets []string
}

// Preset is one coherent built-in rule group.
type Preset string

const (
	PresetCorrectness Preset = "correctness"
	PresetSuspicious Preset = "suspicious"
	PresetPerformance Preset = "performance"
	PresetComplexity Preset = "complexity"
	PresetStyle Preset = "style"
	PresetPedantic Preset = "pedantic"
	PresetNursery Preset = "nursery"
	PresetRestriction Preset = "restriction"
	PresetMigration Preset = "migration"
	// PresetPolicy holds organization policy rules. Like restriction rules,
	// they are enabled only by exact rule ID, and only they carry a category
	// prefix such as "lifecycle/" in their IDs.
	PresetPolicy Preset = "policy"
)

// Category classifies the observable concern reported by a rule.
type Category string

const (
	CategoryCorrectness Category = "correctness"
	CategorySafety Category = "safety"
	CategorySuspicious Category = "suspicious"
	CategoryPerformance Category = "performance"
	CategoryComplexity Category = "complexity"
	CategoryStyle Category = "style"
	CategoryMigration Category = "migration"
	CategoryMaintainability Category = "maintainability"
)

// FixSafety controls whether a fix may run without an explicit opt-in.
type FixSafety string

const (
	FixSafe FixSafety = "safe"
	FixSuggestion FixSafety = "suggestion"
	FixUnsafe FixSafety = "unsafe"
)

// FixMetadata describes one named transformation a rule may offer.
type FixMetadata struct {
	Name string
	Description string
	Safety FixSafety
}

// OptionKind is the scalar type accepted by one rule option.
type OptionKind string

const (
	OptionBoolean OptionKind = "boolean"
	OptionInteger OptionKind = "integer"
	OptionString OptionKind = "string"
	OptionStrings OptionKind = "strings"
)

// OptionValidator is implemented by a rule whose options constrain one
// another. Resolution calls it with each enabled rule's resolved option set,
// defaults included, so invalid combinations fail configuration checks
// before analysis starts.
type OptionValidator interface {
	ValidateOptions(OptionSet) error
}

// OptionMetadata is one typed configuration field owned by a rule.
type OptionMetadata struct {
	Name string
	Summary string
	Kind OptionKind
	Required bool
	Default *OptionValue
	Minimum *int64
	Maximum *int64
	// Choices, when set on a string-list option, lists every value its
	// items may take; configuration naming any other value is rejected.
	Choices []string
}

// Deprecation records a rule replacement without silently changing its ID.
type Deprecation struct {
	Since string
	Replacement string
	Message string
}

// Example is one paired incorrect and correct rule example.
type Example struct {
	Title string
	Incorrect string
	Correct string
}

// TargetMatrixMerge says how an analysis target matrix combines one rule's
// findings from its targets. The zero value reports the union, except for
// control-flow and SSA rules, which see effect facts that hold on their
// target alone and so intersect unless UnionSafe says why they need not
// (see Metadata.EffectiveTargetMatrix).
type TargetMatrixMerge struct {
	// Intersect keeps a finding only when every target that compiled its file
	// reported it. Dead-code and reachability rules need this, because code
	// that one target does not use may be used under another.
	Intersect bool
	// PackageMessageKeys name findings about a configured entry, such as a
	// reachability root, that is valid when any target resolves it. Such a
	// finding is kept only when every target that compiled its package
	// reported it. It requires Intersect.
	PackageMessageKeys []string
	// UnionSafe gives the reason a control-flow or SSA rule's findings, or
	// those under UnionMessageKeys, stay correct advice on every target
	// when one target's facts alone produce them, so they merge by union.
	UnionSafe string
	// UnionMessageKeys limit UnionSafe to findings under these keys; the
	// rule's other findings intersect. It requires UnionSafe.
	UnionMessageKeys []string
}

// EffectiveTargetMatrix returns how a target matrix merges the rule's
// findings. A control-flow or SSA rule reads facts that hold on its target
// alone, such as a build-variant helper that never returns, so its
// findings intersect unless TargetMatrix.UnionSafe says otherwise: a rule
// left unclassified loses a finding rather than advising a change another
// target needs.
func (m Metadata) EffectiveTargetMatrix() TargetMatrixMerge {
	merge := m.TargetMatrix
	if m.Requirement >= RequireControlFlow &&
		(merge.UnionSafe == "" || len(merge.UnionMessageKeys) != 0) {
		merge.Intersect = true
	}
	return merge
}

// UnionMerged reports whether a finding under messageKey merges by union.
func (m TargetMatrixMerge) UnionMerged(messageKey string) bool {
	if len(m.UnionMessageKeys) != 0 {
		return slices.Contains(m.UnionMessageKeys, messageKey)
	}
	return !m.Intersect
}

// Metadata is the canonical rule documentation and scheduling contract.
type Metadata struct {
	ID string
	Summary string
	// Why says in one sentence why a finding of the rule matters, as in
	// "append may return a new slice, so the discarded result loses the
	// appended values". It starts in lower case unless it starts with code
	// or an acronym and has no closing period. The text reporter prints it
	// once per rule per run.
	Why string
	Documentation string
	DefaultSeverity Severity
	Presets []Preset
	MinimumGoVersion string
	// MaximumGoVersion, when set, limits the rule to modules whose go
	// version is before it, for a defect a later Go release fixed. A rule
	// with it does not run when the go version is unknown.
	MaximumGoVersion string
	Requirement Requirement
	NodeInterests []NodeKind
	RequiresDependencySyntax bool
	// ReadsImportSource marks a rule that reads what only source type
	// checking gives an imported package, such as its unexported names, so
	// its findings for a package depend on whether its imports were
	// type-checked from source, or that reads imported packages' source
	// text through TypesContext.ImportSources, which the types tier gives
	// only to such a rule, together with TypesContext.ResolveImport, which
	// binds an import path in that source to its package, and
	// TypesContext.Sizes, the analysis target's type sizes. A run that would load only some roots loads
	// every root while such a rule is selected, unless the rule is tested to
	// report the same in a partial load.
	ReadsImportSource bool
	RequiresEffectFacts bool
	// RequiresPurityFacts derives the SSA function facts, purity and
	// interface-result typedness, for the linted packages as well as their
	// selected-module dependencies. It requires RequiresEffectFacts.
	RequiresPurityFacts bool
	// RequiresNilabilityFacts derives the nilability summaries of the
	// exported functions of the selected-module dependencies and of the
	// linted packages, and resolves the library models and project
	// contracts that take precedence over them, so the SSA context's
	// nilability analysis sees them. It requires RequiresEffectFacts.
	RequiresNilabilityFacts bool
	// RequiresPackageBuild gives package rules the package's build facts,
	// which the analysis computes only for rules that ask for them.
	RequiresPackageBuild bool
	RunOnGenerated bool
	RunDespiteTypeErrors bool
	Categories []Category
	TargetMatrix TargetMatrixMerge
	Fixes []FixMetadata
	Options []OptionMetadata
	Deprecation *Deprecation
	KnownLimitations []string
	Examples []Example
	// PointPositions, when set, says why the rule reports findings at a
	// position with no span, such as the end of a file, instead of
	// underlining the code at fault. Rules without it must report spans.
	PointPositions string
	// Scope says what a finding of the rule depends on, so a cache can
	// keep it while only that input is unchanged. An unset scope is
	// treated as ScopeRun.
	Scope Scope
}

// Scope is the widest input a rule's findings for one package depend on.
type Scope string

const (
	// ScopeFile rules read only the file they report on.
	ScopeFile Scope = "file"
	// ScopePackage rules read their own package: its files, test variants
	// and build facts (PackageBuild), plus the type information of the
	// packages it imports, transitively.
	ScopePackage Scope = "package"
	// ScopeClosure rules also read what imported packages do beyond their
	// type information, such as function bodies or facts. package-layout
	// also reads directory listings it records per package, which a
	// reused result lists again.
	ScopeClosure Scope = "closure"
	// ScopeRun rules read other packages of the run, or files outside the
	// package sources.
	ScopeRun Scope = "run"
)

// Within reports whether a scope's inputs are covered by limit's.
func (s Scope) Within(limit Scope) bool {
	order := []Scope{ScopeFile, ScopePackage, ScopeClosure, ScopeRun}
	declared := slices.Index(order, s)
	return declared >= 0 && declared <= slices.Index(order, limit)
}

// EffectiveScope returns the rule's scope, or ScopeRun when it declares none.
func (m Metadata) EffectiveScope() Scope {
	if m.Scope == "" {
		return ScopeRun
	}
	return m.Scope
}

// Rule is the common metadata boundary implemented by every native rule.
type Rule interface {
	Metadata() Metadata
}

// SyntaxRule receives only nodes matching its declared interests. Runs keep
// its findings per file contents when its Scope is ScopeFile.
type SyntaxRule interface {
	Rule
	RunSyntax(*Context, ast.Node) ([]Finding, error)
}

// SyntaxFileRule runs once over one immutable source-backed syntax view.
// Runs keep its findings per file contents when its Scope is ScopeFile.
type SyntaxFileRule interface {
	Rule
	RunSyntaxFile(*Context) ([]Finding, error)
}

// TypesRule receives package AST nodes with shared type information and exact
// physical source identity.
type TypesRule interface {
	Rule
	RunTypes(*TypesContext, ast.Node) ([]Finding, error)
}

// PackageRule runs once for each selected typed package and may report against
// the package's canonically owned physical source files.
type PackageRule interface {
	Rule
	RunPackage(*PackageContext) ([]PackageFinding, error)
}

// ControlFlowRule runs once for each function declaration and function literal
// through a graph shared with every enabled control-flow rule.
type ControlFlowRule interface {
	Rule
	RunControlFlow(*ControlFlowContext) ([]Finding, error)
}

// SSARule runs once for each source function through a program shared with
// every enabled SSA rule.
type SSARule interface {
	Rule
	RunSSA(*SSAContext) ([]Finding, error)
}

// SSAInitializerRule marks an SSA rule that also needs package-level variable
// initializer instructions. The scheduler invokes RunSSA once per physical
// source file with the synthetic package init function and that file's AST.
type SSAInitializerRule interface {
	SSARule
	RunsOnSSAInitializers()
}

// SSADebugRule marks an SSA rule that needs source-expression-to-value
// mappings. The scheduler enables the more expensive x/tools debug mapping
// only when at least one selected SSA rule declares this requirement.
type SSADebugRule interface {
	SSARule
	RequiresSSADebug()
}

// Context is the immutable per-file syntax rule context.
type Context struct {
	file *source.File
	options OptionSet
}

// NewContext creates an immutable per-file rule context.
func NewContext(file *source.File, options OptionSet) *Context {
	return &Context{file: file, options: options}
}

// TypesContext binds one package AST to its exact immutable physical source.
type TypesContext struct {
	file *source.File
	syntax *ast.File
	packageSyntax *PackageSyntax
	fileSet *token.FileSet
	packageID string
	package_ *types.Package
	info *types.Info
	illTyped bool
	options OptionSet
	modulePath string
	// importPaths returns a loaded package's direct imports as listed by
	// the go command, or false when the load did not list it.
	importPaths func(path string) ([]string, bool)
	// importSources returns a loaded package's compiled Go files, as listed
	// by the go command, with the text the run analyzes.
	importSources func(path string) ([]ImportSource, bool, error)
	// resolveImport maps an import path written in a loaded package's
	// source to the package the load binds it to.
	resolveImport func(from, path string) (ImportedPackage, bool)
	// declarationFileSet returns the file set that resolves the positions
	// of a loaded package's objects, or false when the load did not list
	// the package.
	declarationFileSet func(*types.Package) (*token.FileSet, bool)
	sizes types.Sizes
	// loadScope holds what every analyzed package of the load shares.
	loadScope *LoadScope
	// identifyImport returns the identity of the package the load lists
	// under a path in the analyzed package's import closure.
	identifyImport func(path string) (any, bool)
	memoLock sync.Mutex
	memo map[string]any
}

// LoadScope holds values that every analyzed package of one load shares,
// such as the reduced type check of an imported package's sources. A run
// makes one per load, so nothing in it outlives the load.
type LoadScope struct {
	lock sync.Mutex
	memo map[any]any
}

// NewLoadScope returns an empty scope for one load.
func NewLoadScope() *LoadScope {
	return &LoadScope{memo: make(map[any]any)}
}

// memoized returns the value stored under key, building it once.
func (s *LoadScope) memoized(key any, build func() any) any {
	s.lock.Lock()
	defer s.lock.Unlock()
	if value, found := s.memo[key]; found {
		return value
	}
	value := build()
	s.memo[key] = value
	return value
}

// PackageSyntax is one immutable package-level syntax view shared by every
// per-file and per-rule context in an analysis tier.
type PackageSyntax struct {
	files []*ast.File
	memoLock sync.Mutex
	memo map[string]any
}

// NewPackageSyntax snapshots one package's syntax slice while sharing the
// immutable ASTs themselves.
func NewPackageSyntax(files []*ast.File) *PackageSyntax {
	return &PackageSyntax{files: slices.Clone(files)}
}

// Len returns the number of package syntax trees.
func (s *PackageSyntax) Len() int {
	if s == nil {
		return 0
	}
	return len(s.files)
}

// At returns one immutable syntax tree by canonical package index.
func (s *PackageSyntax) At(index int) *ast.File {
	if s == nil || index < 0 || index >= len(s.files) {
		return nil
	}
	return s.files[index]
}

func (s *PackageSyntax) memoized(key string, build func() any) any {
	if s == nil || build == nil {
		return nil
	}
	s.memoLock.Lock()
	defer s.memoLock.Unlock()
	if s.memo == nil {
		s.memo = make(map[string]any)
	}
	if value, found := s.memo[key]; found {
		return value
	}
	value := build()
	s.memo[key] = value
	return value
}

// PackageFile binds one package AST to its exact immutable physical source and
// records whether the current package invocation owns reporter-visible output
// for that file.
type PackageFile struct {
	file *source.File
	syntax *ast.File
	fileSet *token.FileSet
	target bool
	contextID *packageContextID
}

type packageContextID struct {
	marker byte
	abstained bool
}

// PackageContext exposes one shared typed package and its canonical physical
// source mapping to a package-wide native rule.
type PackageContext struct {
	fileSet *token.FileSet
	packageID string
	package_ *types.Package
	info *types.Info
	sizes types.Sizes
	illTyped bool
	files []PackageFile
	dependencies []PackageDependency
	program *packageProgram
	testVariant *PackageDependency
	options OptionSet
	tests PackageTests
	contextID *packageContextID
	wireTypes []contracts.WireType
	constrainedTypes map[string]bool
	build PackageBuild
	cancel context.Context
}

// packageProgram is the whole-load view shared by every package callback of
// one rule in one run.
type packageProgram struct {
	packages []PackageDependency
	values *ProgramValues
}

// ProgramValues memoizes values computed over a whole load so a rule can
// build one program-wide result and reuse it in every package callback.
type ProgramValues struct {
	lock sync.Mutex
	values map[string]programValue
}

type programValue struct {
	value any
	err error
}

// NewProgramValues returns an empty program-wide memo.
func NewProgramValues() *ProgramValues {
	return &ProgramValues{values: make(map[string]programValue)}
}

// Value returns the memoized value for key, building it on first use. A
// build error is memoized with it, so every callback observes the same
// outcome.
func (v *ProgramValues) Value(key string, build func() (any, error)) (any, error) {
	if v == nil {
		return nil, fmt.Errorf("program values are unavailable")
	}
	v.lock.Lock()
	defer v.lock.Unlock()
	if cached, found := v.values[key]; found {
		return cached.value, cached.err
	}
	value, err := build()
	v.values[key] = programValue{value: value, err: err}
	return value, err
}

// PackageTests describes the test files a package load found beside one
// package's files.
type PackageTests struct {
	// Loaded reports whether the load included test variants. Without them,
	// Files is always empty and says nothing about the directory.
	Loaded bool
	// Files lists the absolute paths of the _test.go files, in any build
	// configuration, in the package's directories.
	Files []string
}

// PackageDependency is one immutable dependency package view exposed only to
// package-wide rules that declare dependency syntax in canonical metadata.
type PackageDependency struct {
	fileSet *token.FileSet
	packageID string
	package_ *types.Package
	info *types.Info
	sizes types.Sizes
	illTyped bool
	files []PackageFile
	modulePath string
}

// PackageFinding binds one ordinary finding to the owned physical file it
// targets.
type PackageFinding struct {
	File PackageFile
	Finding Finding
}

// NewPackageFile constructs one read-only package-file view.
func NewPackageFile(
	file *source.File,
	syntax *ast.File,
	fileSet *token.FileSet,
	target bool,
) PackageFile {
	return PackageFile{file: file, syntax: syntax, fileSet: fileSet, target: target}
}

// NewPackageContext constructs one read-only package-wide rule context.
func NewPackageContext(
	fileSet *token.FileSet,
	packageID string,
	package_ *types.Package,
	info *types.Info,
	sizes types.Sizes,
	illTyped bool,
	files []PackageFile,
	dependencies []PackageDependency,
	options OptionSet,
	tests PackageTests,
) *PackageContext {
	contextID := &packageContextID{}
	files = slices.Clone(files)
	for index := range files {
		files[index].contextID = contextID
	}
	return &PackageContext{
		fileSet: fileSet,
		packageID: packageID,
		package_: package_,
		info: info,
		sizes: sizes,
		illTyped: illTyped,
		files: files,
		dependencies: slices.Clone(dependencies),
		options: options,
		tests: PackageTests{Loaded: tests.Loaded, Files: slices.Clone(tests.Files)},
		contextID: contextID,
	}
}

// NewPackageDependency constructs one read-only dependency-package view.
func NewPackageDependency(
	fileSet *token.FileSet,
	packageID string,
	package_ *types.Package,
	info *types.Info,
	sizes types.Sizes,
	illTyped bool,
	files []PackageFile,
) PackageDependency {
	files = slices.Clone(files)
	for index := range files {
		files[index].target = false
		files[index].contextID = nil
	}
	return PackageDependency{
		fileSet: fileSet,
		packageID: packageID,
		package_: package_,
		info: info,
		sizes: sizes,
		illTyped: illTyped,
		files: files,
	}
}

// Source returns the exact immutable source captured for this package file.
func (f PackageFile) Source() *source.File {
	return f.file
}

// Syntax returns the shared package AST for this physical file.
func (f PackageFile) Syntax() *ast.File {
	return f.syntax
}

// Target reports whether this package invocation owns diagnostics for the file.
func (f PackageFile) Target() bool {
	return f.target
}

// Range maps an AST node to this package file's exact physical byte range.
func (f PackageFile) Range(node ast.Node) (source.Range, error) {
	if node == nil {
		return source.Range{}, fmt.Errorf("package range requires a syntax node")
	}
	range_, err := f.PositionRange(node.Pos(), node.End())
	if err != nil {
		return source.Range{}, err
	}
	range_.End = f.file.NodeEnd(range_.End)
	return range_, nil
}

// PositionRange maps package positions to this exact physical source.
func (f PackageFile) PositionRange(start, end token.Pos) (source.Range, error) {
	if f.file == nil || f.fileSet == nil {
		return source.Range{}, fmt.Errorf(
			"package range requires source and package positions",
		)
	}
	if !start.IsValid() || !end.IsValid() {
		return source.Range{}, fmt.Errorf("package range positions are invalid")
	}
	physicalStart := f.fileSet.PositionFor(start, false)
	physicalEnd := f.fileSet.PositionFor(end, false)
	if physicalStart.Filename != f.file.Path() || physicalEnd.Filename != f.file.Path() {
		return source.Range{}, fmt.Errorf(
			"package range positions belong to another source file",
		)
	}
	range_ := source.Range{Start: physicalStart.Offset, End: physicalEnd.Offset}
	if _, valid := f.file.Slice(range_); !valid {
		return source.Range{}, fmt.Errorf(
			"package positions map to an invalid physical range",
		)
	}
	return range_, nil
}

// TokenRange maps a package position to this file's exact lexical token.
func (f PackageFile) TokenRange(position token.Pos) (source.Range, error) {
	if f.file == nil || f.fileSet == nil || !position.IsValid() {
		return source.Range{}, fmt.Errorf(
			"package token range requires source and a package position",
		)
	}
	physical := f.fileSet.PositionFor(position, false)
	if physical.Filename != f.file.Path() {
		return source.Range{}, fmt.Errorf(
			"package token position belongs to another source file",
		)
	}
	range_, found := f.file.TokenRangeAtOffset(physical.Offset)
	if !found {
		return source.Range{}, fmt.Errorf(
			"package token position does not identify a physical token",
		)
	}
	return range_, nil
}

// Files returns independent descriptors in canonical physical path order.
func (c *PackageContext) Files() []PackageFile {
	if c == nil {
		return nil
	}
	return slices.Clone(c.files)
}

// Dependencies returns dependency packages in deterministic dependency-first
// order. Rules without a declared dependency-syntax requirement receive none.
func (c *PackageContext) Dependencies() []PackageDependency {
	if c == nil {
		return nil
	}
	return slices.Clone(c.dependencies)
}

// WithModulePath returns a copy of the view that records the path of the
// module containing the package, or an empty path for packages outside any
// module, such as the standard library.
func (d PackageDependency) WithModulePath(path string) PackageDependency {
	d.files = slices.Clone(d.files)
	d.modulePath = path
	return d
}

// ModulePath returns the path of the module containing the package, when the
// view records one.
func (d PackageDependency) ModulePath() string {
	return d.modulePath
}

// PackageID returns the opaque go/packages identity for this dependency.
func (d PackageDependency) PackageID() string {
	return d.packageID
}

// Package returns the shared read-only go/types package for this dependency.
func (d PackageDependency) Package() *types.Package {
	return d.package_
}

// Info returns the shared read-only type information for dependency AST nodes.
func (d PackageDependency) Info() *types.Info {
	return d.info
}

// Sizes returns the dependency's architecture-specific type sizes.
func (d PackageDependency) Sizes() types.Sizes {
	return d.sizes
}

// FileSet returns the dependency's shared read-only position mapping.
func (d PackageDependency) FileSet() *token.FileSet {
	return d.fileSet
}

// IllTyped reports whether dependency loading encountered type errors.
func (d PackageDependency) IllTyped() bool {
	return d.illTyped
}

// Files returns independent, non-target dependency file descriptors in
// canonical physical path order.
func (d PackageDependency) Files() []PackageFile {
	return slices.Clone(d.files)
}

// Tests returns an independent copy of the test files the load found beside
// the package.
func (c *PackageContext) Tests() PackageTests {
	if c == nil {
		return PackageTests{}
	}
	return PackageTests{Loaded: c.tests.Loaded, Files: slices.Clone(c.tests.Files)}
}

// OwnsTarget reports whether a descriptor came from this exact callback and is
// eligible for reporter-visible output.
func (c *PackageContext) OwnsTarget(file PackageFile) bool {
	if c == nil || c.contextID == nil || file.contextID != c.contextID || !file.target {
		return false
	}
	for _, candidate := range c.files {
		if candidate.contextID == file.contextID &&
			candidate.target &&
			candidate.file == file.file &&
			candidate.syntax == file.syntax &&
			candidate.fileSet == file.fileSet {
			return true
		}
	}
	return false
}

// PackageID returns the opaque go/packages identity for this package.
func (c *PackageContext) PackageID() string {
	if c == nil {
		return ""
	}
	return c.packageID
}

// Package returns the shared read-only go/types package.
func (c *PackageContext) Package() *types.Package {
	if c == nil {
		return nil
	}
	return c.package_
}

// Info returns the shared read-only type information for package AST nodes.
func (c *PackageContext) Info() *types.Info {
	if c == nil {
		return nil
	}
	return c.info
}

// Sizes returns the shared architecture-specific type-size implementation.
func (c *PackageContext) Sizes() types.Sizes {
	if c == nil {
		return nil
	}
	return c.sizes
}

// Abstain records that the rule cannot judge this package in the current
// build selection, so a target matrix merge does not count this target
// against findings other targets report in the package. A rule that abstains
// must report no findings for the package.
func (c *PackageContext) Abstain() {
	if c != nil && c.contextID != nil {
		c.contextID.abstained = true
	}
}

// Abstained reports whether the rule abstained from this package.
func (c *PackageContext) Abstained() bool {
	return c != nil && c.contextID != nil && c.contextID.abstained
}

// WithProgram returns a copy of the context that also exposes every package
// of the load, with dependency syntax, and a memo shared by the rule's
// callbacks in this run. The copy keeps this context's target files.
func (c *PackageContext) WithProgram(
	packages []PackageDependency,
	values *ProgramValues,
) *PackageContext {
	if c == nil {
		return nil
	}
	copied := *c
	copied.program = &packageProgram{packages: slices.Clone(packages), values: values}
	return &copied
}

// WithCancellation returns a copy of the context that reports the run's
// cancellation through Err.
func (c *PackageContext) WithCancellation(ctx context.Context) *PackageContext {
	if c == nil {
		return nil
	}
	copied := *c
	copied.cancel = ctx
	return &copied
}

// Err reports why the run was cancelled, or nil while it continues. A rule
// whose package-wide analysis can run long checks it between rounds.
func (c *PackageContext) Err() error {
	if c == nil || c.cancel == nil {
		return nil
	}
	return c.cancel.Err()
}

// WithWireTypes returns a copy of the context that carries the configured
// wire-contract types.
func (c *PackageContext) WithWireTypes(wireTypes []contracts.WireType) *PackageContext {
	if c == nil {
		return nil
	}
	copied := *c
	copied.wireTypes = slices.Clone(wireTypes)
	return &copied
}

// WithConstrainedTypeNames returns a copy of the context that records the
// package-level type names declared only in files the build selection
// excludes.
func (c *PackageContext) WithConstrainedTypeNames(names map[string]bool) *PackageContext {
	if c == nil {
		return nil
	}
	copied := *c
	copied.constrainedTypes = maps.Clone(names)
	return &copied
}

// ConstrainedTypeName reports whether a package-level type of that name is
// declared in a file the build selection excludes.
func (c *PackageContext) ConstrainedTypeName(name string) bool {
	return c != nil && c.constrainedTypes[name]
}

// WireTypes returns the configured wire-contract types in symbol order.
func (c *PackageContext) WireTypes() []contracts.WireType {
	if c == nil {
		return nil
	}
	return slices.Clone(c.wireTypes)
}

// ProgramPackages returns read-only, non-target views of every package in the
// load and its dependencies in deterministic package ID order. Only rules that
// declare dependency syntax receive them.
func (c *PackageContext) ProgramPackages() ([]PackageDependency, bool) {
	if c == nil || c.program == nil {
		return nil, false
	}
	return slices.Clone(c.program.packages), true
}

// ProgramValue memoizes a value computed over the whole load for this rule's
// callbacks in the current run.
func (c *PackageContext) ProgramValue(key string, build func() (any, error)) (any, error) {
	if c == nil || c.program == nil {
		return nil, fmt.Errorf("program values require dependency syntax")
	}
	return c.program.values.Value(key, build)
}

// WithTestVariant returns a copy of the context that also exposes the
// package's in-package test variant. The copy keeps this context's target
// files, so findings still report only against the package's own files.
func (c *PackageContext) WithTestVariant(variant PackageDependency) *PackageContext {
	if c == nil {
		return nil
	}
	copied := *c
	copied.testVariant = &variant
	return &copied
}

// TestVariant returns the in-package test variant, which type-checks the
// package's files together with its internal _test.go files, when the load
// included tests. Every view it returns is read-only and has no target files.
func (c *PackageContext) TestVariant() (PackageDependency, bool) {
	if c == nil || c.testVariant == nil {
		return PackageDependency{}, false
	}
	variant := *c.testVariant
	variant.files = slices.Clone(variant.files)
	return variant, true
}

// FileSet returns the shared read-only package position mapping.
func (c *PackageContext) FileSet() *token.FileSet {
	if c == nil {
		return nil
	}
	return c.fileSet
}

// IllTyped reports whether package loading encountered type errors.
func (c *PackageContext) IllTyped() bool {
	return c != nil && c.illTyped
}

// BooleanOption returns one configured boolean rule option.
func (c *PackageContext) BooleanOption(name string) (bool, bool) {
	if c == nil {
		return false, false
	}
	return c.options.Boolean(name)
}

// IntegerOption returns one configured integer rule option.
func (c *PackageContext) IntegerOption(name string) (int64, bool) {
	if c == nil {
		return 0, false
	}
	return c.options.Integer(name)
}

// StringOption returns one configured string rule option.
func (c *PackageContext) StringOption(name string) (string, bool) {
	if c == nil {
		return "", false
	}
	return c.options.String(name)
}

// StringsOption returns one independently owned string-list rule option.
func (c *PackageContext) StringsOption(name string) ([]string, bool) {
	if c == nil {
		return nil, false
	}
	return c.options.Strings(name)
}

// ControlFlowContext binds one function graph to its shared typed package and
// exact immutable physical source.
type ControlFlowContext struct {
	typesContext *TypesContext
	function ast.Node
	body *ast.BlockStmt
	graph *cfg.CFG
	effects EffectFacts
	callMayReturn func(*ast.CallExpr) bool
	callIsTestingSkip func(*ast.CallExpr) bool
	callIsTestingFailure func(*ast.CallExpr) bool
	shared *ControlFlowShared
}

// ControlFlowShared owns lazily constructed, rule-independent state for one
// function graph. The scheduler supplies one instance to every selected CFG
// rule so compatible rules do not repeat the same bounded propagation.
type ControlFlowShared struct {
	lockStateOnce sync.Once
	lockState *lockStateAnalysis
	resourceUseOnce sync.Once
	resourceUse *resourceUseAnalysis
	channelUseOnce sync.Once
	channelUse *channelUseAnalysis
	httpResponseBodyStateOnce sync.Once
	httpResponseBodyState *httpResponseBodyStateAnalysis
	transactionStateOnce sync.Once
	transactionState *sqlTransactionStateAnalysis
	waitGroupCounterOnce sync.Once
	waitGroupCounter *waitGroupCounterAnalysis
}

// NewControlFlowShared constructs one function-local shared analysis cache.
func NewControlFlowShared() *ControlFlowShared {
	return &ControlFlowShared{}
}

// ParameterEffectKind identifies a proven terminal ownership effect applied
// to one function parameter.
type ParameterEffectKind uint8

const (
	ParameterEffectClose ParameterEffectKind = 1 << iota
	ParameterEffectTransactionComplete
	ParameterEffectCancelInvoke
	ParameterEffectTransfer
	// ParameterEffectRelease returns an acquired pgxpool connection to its
	// pool, or takes it over with Hijack. It is separate from Close so that
	// the generic closer rules do not treat any Release method as closing.
	ParameterEffectRelease
)

// ParameterEffectSummary describes every normally returning path through one
// statically resolved function parameter. Known distinguishes a proven borrow
// from an unavailable or ambiguous summary. Always is true only when every
// normally returning path reaches one of Kinds before returning.
// GuaranteedKinds contains effects independently present on every path, while
// Kinds also includes effects that occur only on alternative terminal paths.
// Rebound marks a summary that ends the value on every path but may give
// the variable another value first, on some path before it ends it, so
// the value it ends may not be the caller's. OnlyReadsThrough marks a
// pointer parameter that the function only dereferences to read, so a
// variable whose address the caller passes keeps its value.
// OnlyBorrowsThrough narrows it to a pointer whose pointee the function
// only compares or lends to calls that borrow it, so the value the
// caller's variable holds is not ended either; without it, a read
// through the pointer may close, keep or hand on that value.
type ParameterEffectSummary struct {
	Known bool
	Always bool
	Kinds ParameterEffectKind
	GuaranteedKinds ParameterEffectKind
	Rebound bool
	OnlyReadsThrough bool
	OnlyBorrowsThrough bool
}

// NilState is a proven nilness state for one returned value.
type NilState uint8

const (
	NilStateUnknown NilState = iota
	NilStateNil
	NilStateNonNil
)

// Nilness is the possible nilness of a value, ordered as a join
// semilattice with NilnessUnknown as its bottom and NilnessMaybe as its top.
// The global variants record that the value may only be nil because it was
// loaded from a package-level variable.
type Nilness uint8

const (
	NilnessUnknown Nilness = iota
	NilnessNever
	NilnessAlways
	NilnessMaybeGlobal
	NilnessMaybe
	NilnessAlwaysGlobal
)

// ValueNilness describes a pointer-like value. Outer is the nilness of the
// value itself; for an interface value it is the nilness of the interface,
// and Inner is the nilness of the concrete value it stores when it is not
// nil.
type ValueNilness struct {
	Inner Nilness
	Outer Nilness
}

// TypednessSummary is a function's interface-result typedness fact: the
// nilness of each result on every normal return, and whether the function is
// trivial, meaning its body only returns constants or untyped nil.
type TypednessSummary struct {
	Results []ValueNilness
	Trivial bool
}

// ReturnStateSummary relates one nil-capable result to one error result.
// Each field is independently unknown unless every matching return proves the
// same state. Modeled reports that a known state rests on a standard library
// nil-error model, directly or through a delegated return, rather than on
// analyzed source or a configured contract alone.
type ReturnStateSummary struct {
	WhenErrorNil NilState
	WhenErrorNonNil NilState
	Modeled bool
}

// GuaranteesAny reports whether at least one accepted effect is independently
// guaranteed or every possible terminal effect belongs to the accepted set.
func (s ParameterEffectSummary) GuaranteesAny(accepted ParameterEffectKind) bool {
	return s.Known &&
		s.Always &&
		(s.GuaranteedKinds & accepted != 0 || s.Kinds != 0 && s.Kinds & ^accepted == 0)
}

// EffectFacts exposes immutable, stable cross-load semantic summaries to
// control-flow rules without exposing dependency source as lint targets.
type EffectFacts interface {
	ParameterEffect(*types.Func, int) ParameterEffectSummary
	ReceiverEffect(*types.Func) ParameterEffectSummary
	WriterBorrow(*types.Func, int) bool
	NoOpClose(*types.Func) bool
	ReturnState(*types.Func, int, int) ReturnStateSummary
	ResultState(*types.Func, int) NilState
	MustUseResult(*types.Func, int) bool
	Blocking(*types.Func) bool
	ReturnAliasesArgument(*types.Func, int, int) bool
	CleanupManagedResult(*types.Func, int) bool
	ReceiverCopyResult(*types.Func, int) bool
	OwnedHTTPResponseResult(*types.Func, int) bool
	NewExecCommandResult(*types.Func) bool
	HTTPBodyEffect(*types.Func, int) HTTPBodyEffect
	Pure(*types.Func) bool
	Typedness(*types.Func) (TypednessSummary, bool)
	Nilability(*types.Func) (nilability.Summary, bool)
	NilabilityDeclared(*types.Func) (nilability.Declared, bool)
	// BuildVariant reports whether a function is defined in a
	// build-variant or cgo file, and whether its nilability summary is
	// withheld from its callers.
	BuildVariant(*types.Func) (variant bool, withheld bool)
	// BuildVariantFile reports whether a file is a build-variant or cgo
	// file, whose package variables keep only a non-nil nilability state.
	BuildVariantFile(*token.File) bool
}

// SSAContext binds one source function or package initializer to its shared SSA
// program, typed package, and exact immutable physical source.
type SSAContext struct {
	nilability *NilabilityPackages
	noReturn func(*types.Func) bool
	typesContext *TypesContext
	program *ssa.Program
	ssaPackage *ssa.Package
	function *ssa.Function
	syntax ast.Node
	effects EffectFacts
}

// NewSSAContext constructs one read-only SSA rule context.
func NewSSAContext(
	typesContext *TypesContext,
	program *ssa.Program,
	ssaPackage *ssa.Package,
	function *ssa.Function,
	syntax ast.Node,
	effects EffectFacts,
) *SSAContext {
	return &SSAContext{
		typesContext: typesContext,
		program: program,
		ssaPackage: ssaPackage,
		function: function,
		syntax: syntax,
		effects: effects,
	}
}

// ReturnState returns a conservative nil/error relation for a statically
// resolved function result pair.
func (c *SSAContext) ReturnState(
	function *types.Func,
	valueResult int,
	errorResult int,
) ReturnStateSummary {
	if c == nil || c.effects == nil || function == nil {
		return ReturnStateSummary{}
	}
	return c.effects.ReturnState(function, valueResult, errorResult)
}

// ResultState returns the proven unconditional nilness of one function result.
func (c *SSAContext) ResultState(function *types.Func, result int) NilState {
	if c == nil || c.effects == nil || function == nil || result < 0 {
		return NilStateUnknown
	}
	return c.effects.ResultState(function, result)
}

// Typedness returns the result-nilness fact of a statically called function,
// when the selected modules or the curated standard-library table prove one.
func (c *SSAContext) Typedness(function *types.Func) (TypednessSummary, bool) {
	if c == nil || c.effects == nil || function == nil {
		return TypednessSummary{}, false
	}
	return c.effects.Typedness(function)
}

// NilabilityPackages computes the nilability analysis of each SSA package
// once, on first use, and shares it between every rule and function of the
// run. It is not safe for concurrent use.
type NilabilityPackages struct {
	effects EffectFacts
	// fieldOwners is the run's index of declared fields' owning types,
	// shared by every package the run solves and dropped with the run
	// (DEVELOP-7389).
	fieldOwners *contracts.FieldOwners
	packages map[*ssa.Package]*nilability.Package
}

// NewNilabilityPackages returns an empty cache whose analyses read
// dependency summaries from effects and declared fields through
// fieldOwners, the run's index.
func NewNilabilityPackages(
	effects EffectFacts,
	fieldOwners *contracts.FieldOwners,
) *NilabilityPackages {
	if fieldOwners == nil {
		panic("rules: nilability packages without a field owner index")
	}
	return &NilabilityPackages{
		effects: effects,
		fieldOwners: fieldOwners,
		packages: make(map[*ssa.Package]*nilability.Package),
	}
}

// Package returns the solved nilability analysis of one SSA package.
func (n *NilabilityPackages) Package(pkg *ssa.Package) *nilability.Package {
	if solved, found := n.packages[pkg]; found {
		return solved
	}
	config := nilability.Config{}
	if n.effects != nil {
		config.Dependency = n.effects.Nilability
		config.Declared = n.effects.NilabilityDeclared
		if globals, known := n.effects.(interface {
			DependencyGlobalState(*types.Var) (nilability.State, bool)
		});
			known {
			config.DependencyGlobal = globals.DependencyGlobalState
		}
		if writers, known := n.effects.(interface {
			WrittenElsewhere(*types.Var) bool
		});
			known {
			config.WrittenElsewhere = writers.WrittenElsewhere
		}
		if fields, known := n.effects.(interface {
			NilabilityField(*contracts.FieldOwners, *types.Var) (nilability.State, bool)
		});
			known {
			config.DeclaredField = func(field *types.Var) (nilability.State, bool) {
				return fields.NilabilityField(n.fieldOwners, field)
			}
		}
		config.BuildVariant = n.effects.BuildVariant
		config.BuildVariantFile = n.effects.BuildVariantFile
	}
	solved := nilability.NewPackage(pkg, config)
	n.packages[pkg] = solved
	return solved
}

// UseNoReturn sets the predicate the SSA program used to end blocks after
// calls that never return.
func (c *SSAContext) UseNoReturn(noReturn func(*types.Func) bool) {
	c.noReturn = noReturn
}

// NoReturn reports whether a call of function never returns, by the
// predicate the SSA program was built with. SSA applies it only to static
// calls; rules use it for interface method calls.
func (c *SSAContext) NoReturn(function *types.Func) bool {
	return c != nil && c.noReturn != nil && function != nil && c.noReturn(function)
}

// UseNilability makes the context share one nilability analysis per package.
func (c *SSAContext) UseNilability(packages *NilabilityPackages) {
	c.nilability = packages
}

// Nilability returns the nilability analysis of the context's function,
// computed once per package and shared by every rule in the run.
func (c *SSAContext) Nilability() nilability.Function {
	return c.nilabilityPackage().Function(c.function)
}

// NilabilitySummary returns a function's nilability summary and reports
// whether one exists: what project contracts and library models declare,
// over the solved summary of a function of this package, a dependency's
// fact, or the convention for error- and ok-returning functions.
func (c *SSAContext) NilabilitySummary(function *types.Func) (nilability.Summary, bool) {
	return c.nilabilityPackage().Summary(function)
}

func (c *SSAContext) nilabilityPackage() *nilability.Package {
	if c.nilability == nil {
		// A context outside a run's shared cache is its own run.
		c.nilability = NewNilabilityPackages(c.effects, contracts.NewFieldOwners())
	}
	return c.nilability.Package(c.ssaPackage)
}

// PureCall reports whether a call has no side effects, so that discarding its
// results or making it again changes nothing. The callee must be a statically
// known pure function and no argument may be a function value. Interface
// dispatch, function values, and unknown or out-of-module functions are
// impure.
func (c *SSAContext) PureCall(call *ssa.CallCommon) bool {
	if c == nil || c.effects == nil || call == nil || call.IsInvoke() {
		return false
	}
	callee := call.StaticCallee()
	if callee == nil {
		return false
	}
	object, _ := callee.Object().(*types.Func)
	if object == nil {
		return false
	}
	for _, argument := range call.Args {
		if isSignature(argument.Type()) {
			return false
		}
	}
	return c.effects.Pure(object)
}

func isSignature(type_ types.Type) bool {
	_, function := type_.Underlying().(*types.Signature)
	return function
}

// Program returns the shared read-only SSA program for the current package.
func (c *SSAContext) Program() *ssa.Program {
	if c == nil {
		return nil
	}
	return c.program
}

// SSAPackage returns the shared read-only SSA package for the function.
func (c *SSAContext) SSAPackage() *ssa.Package {
	if c == nil {
		return nil
	}
	return c.ssaPackage
}

// Function returns the shared read-only SSA function.
func (c *SSAContext) Function() *ssa.Function {
	if c == nil {
		return nil
	}
	return c.function
}

// Syntax returns the declaration or literal represented by Function. An
// initializer context returns the physical file AST whose package-level
// initializer expressions are eligible to report.
func (c *SSAContext) Syntax() ast.Node {
	if c == nil {
		return nil
	}
	return c.syntax
}

// IllTyped reports whether package loading encountered type errors.
func (c *SSAContext) IllTyped() bool {
	return c != nil && c.typesContext.IllTyped()
}

// File returns the exact immutable source version for the current package AST.
func (c *SSAContext) File() *source.File {
	if c == nil {
		return nil
	}
	return c.typesContext.File()
}

// PackageID returns the opaque go/packages identity for the current package.
func (c *SSAContext) PackageID() string {
	if c == nil {
		return ""
	}
	return c.typesContext.PackageID()
}

// Package returns the shared read-only go/types package.
func (c *SSAContext) Package() *types.Package {
	if c == nil {
		return nil
	}
	return c.typesContext.Package()
}

// Info returns the shared read-only type information for package AST nodes.
func (c *SSAContext) Info() *types.Info {
	if c == nil {
		return nil
	}
	return c.typesContext.Info()
}

// PackageSyntax returns the package-loaded syntax trees indexed by Info.
// Callers must treat the returned trees as immutable.
func (c *SSAContext) PackageSyntax() *PackageSyntax {
	if c == nil || c.typesContext == nil {
		return nil
	}
	return c.typesContext.PackageSyntax()
}

// FileSet returns the shared read-only package position mapping.
func (c *SSAContext) FileSet() *token.FileSet {
	if c == nil || c.typesContext == nil {
		return nil
	}
	return c.typesContext.fileSet
}

// Range maps a package AST node to its current physical source range.
func (c *SSAContext) Range(node ast.Node) (source.Range, error) {
	if c == nil || c.typesContext == nil {
		return source.Range{}, fmt.Errorf("SSA range requires a context")
	}
	return c.typesContext.Range(node)
}

// PositionRange maps package positions to the exact current physical source.
func (c *SSAContext) PositionRange(start, end token.Pos) (source.Range, error) {
	if c == nil || c.typesContext == nil {
		return source.Range{}, fmt.Errorf("SSA range requires a context")
	}
	return c.typesContext.PositionRange(start, end)
}

// TokenRange maps a package position to the exact physical lexical token.
func (c *SSAContext) TokenRange(position token.Pos) (source.Range, error) {
	if c == nil || c.typesContext == nil {
		return source.Range{}, fmt.Errorf("SSA token range requires a context")
	}
	return c.typesContext.TokenRange(position)
}

// BooleanOption returns one configured boolean rule option.
func (c *SSAContext) BooleanOption(name string) (bool, bool) {
	if c == nil || c.typesContext == nil {
		return false, false
	}
	return c.typesContext.BooleanOption(name)
}

// IntegerOption returns one configured integer rule option.
func (c *SSAContext) IntegerOption(name string) (int64, bool) {
	if c == nil || c.typesContext == nil {
		return 0, false
	}
	return c.typesContext.IntegerOption(name)
}

// StringOption returns one configured string rule option.
func (c *SSAContext) StringOption(name string) (string, bool) {
	if c == nil || c.typesContext == nil {
		return "", false
	}
	return c.typesContext.StringOption(name)
}

// StringsOption returns one independently owned string-list rule option.
func (c *SSAContext) StringsOption(name string) ([]string, bool) {
	if c == nil || c.typesContext == nil {
		return nil, false
	}
	return c.typesContext.StringsOption(name)
}

// NewControlFlowContext constructs one read-only control-flow rule context.
func NewControlFlowContext(
	typesContext *TypesContext,
	function ast.Node,
	body *ast.BlockStmt,
	graph *cfg.CFG,
	effects EffectFacts,
	callMayReturn func(*ast.CallExpr) bool,
	callIsTestingSkip func(*ast.CallExpr) bool,
	callIsTestingFailure func(*ast.CallExpr) bool,
	shared *ControlFlowShared,
) *ControlFlowContext {
	return &ControlFlowContext{
		typesContext: typesContext,
		function: function,
		body: body,
		graph: graph,
		effects: effects,
		callMayReturn: callMayReturn,
		callIsTestingSkip: callIsTestingSkip,
		callIsTestingFailure: callIsTestingFailure,
		shared: shared,
	}
}

// Function returns the function declaration or literal that owns the graph.
func (c *ControlFlowContext) Function() ast.Node {
	if c == nil {
		return nil
	}
	return c.function
}

// Body returns the function body used to construct the graph.
func (c *ControlFlowContext) Body() *ast.BlockStmt {
	if c == nil {
		return nil
	}
	return c.body
}

// Graph returns the shared read-only control-flow graph for the function.
func (c *ControlFlowContext) Graph() *cfg.CFG {
	if c == nil {
		return nil
	}
	return c.graph
}

// CallMayReturn reports whether the shared no-return analysis found a normal
// continuation for one call. Missing or dynamic call information is
// conservative and therefore returns true.
func (c *ControlFlowContext) CallMayReturn(call *ast.CallExpr) bool {
	if c == nil || c.callMayReturn == nil || call == nil {
		return true
	}
	return c.callMayReturn(call)
}

// CallIsTestingSkip reports whether a statically resolved no-return call is a
// direct testing skip or a selected local-source wrapper whose terminal paths
// are testing skips. Unknown and dynamic calls conservatively return false.
func (c *ControlFlowContext) CallIsTestingSkip(call *ast.CallExpr) bool {
	if c == nil || c.callIsTestingSkip == nil || call == nil {
		return false
	}
	return c.callIsTestingSkip(call)
}

// CallIsTestingFailure reports whether a statically resolved no-return call is
// a direct testing failure or a selected local-source wrapper whose terminal
// paths are testing failures. Unknown and dynamic calls conservatively return
// false.
func (c *ControlFlowContext) CallIsTestingFailure(call *ast.CallExpr) bool {
	if c == nil || c.callIsTestingFailure == nil || call == nil {
		return false
	}
	return c.callIsTestingFailure(call)
}

// ParameterEffect returns the conservative summary for one argument of a
// statically resolved call. Dynamic calls and invalid argument indexes are
// unknown.
func (c *ControlFlowContext) ParameterEffect(
	call *ast.CallExpr,
	argument int,
) ParameterEffectSummary {
	if c == nil ||
		c.typesContext == nil ||
		c.effects == nil ||
		call == nil ||
		argument < 0 ||
		argument >= len(call.Args) {
		return ParameterEffectSummary{}
	}
	callee := typeutil.StaticCallee(c.typesContext.info, call)
	if callee == nil {
		return ParameterEffectSummary{}
	}
	parameter, valid := StaticCallParameter(c.typesContext.info, call, callee, argument)
	if !valid {
		return ParameterEffectSummary{}
	}
	return c.effects.ParameterEffect(callee, parameter)
}

// WriterBorrow reports whether one statically resolved call parameter is
// proven to borrow an io.Writer synchronously without retaining, returning,
// reinitializing, or otherwise exposing it.
func (c *ControlFlowContext) WriterBorrow(call *ast.CallExpr, argument int) bool {
	if c == nil ||
		c.typesContext == nil ||
		c.effects == nil ||
		call == nil ||
		argument < 0 ||
		argument >= len(call.Args) {
		return false
	}
	callee := typeutil.StaticCallee(c.typesContext.info, call)
	if callee == nil {
		return false
	}
	parameter, valid := StaticCallParameter(c.typesContext.info, call, callee, argument)
	return valid && c.effects.WriterBorrow(callee, parameter)
}

// ReceiverEffect returns the conservative summary for the receiver of one
// statically resolved method call. Dynamic calls and functions without a
// receiver are unknown.
func (c *ControlFlowContext) ReceiverEffect(call *ast.CallExpr) ParameterEffectSummary {
	callee := c.staticCallee(call)
	if callee == nil {
		return ParameterEffectSummary{}
	}
	return c.effects.ReceiverEffect(callee)
}

// NoOpCloser reports whether selected local source proves the exact
// conventional Close method satisfies the versioned no-op close contract.
func (c *ControlFlowContext) NoOpCloser(type_ types.Type) bool {
	if c == nil || c.typesContext == nil || c.effects == nil || type_ == nil {
		return false
	}
	object, _, _ := types.LookupFieldOrMethod(type_, true, c.typesContext.package_, "Close")
	method, _ := object.(*types.Func)
	return method != nil && c.effects.NoOpClose(method)
}

// MustUse reports whether a configured contract requires one result from a
// statically resolved call to be consumed.
func (c *ControlFlowContext) MustUse(call *ast.CallExpr, result int) bool {
	callee := c.staticCallee(call)
	return callee != nil && result >= 0 && c.effects.MustUseResult(callee, result)
}

// Blocking reports whether a configured contract marks a statically resolved
// call as a blocking operation.
func (c *ControlFlowContext) Blocking(call *ast.CallExpr) bool {
	callee := c.staticCallee(call)
	return callee != nil && c.effects.Blocking(callee)
}

// ReturnAliasesArgument reports whether a configured contract states that one
// call result aliases the selected call argument.
func (c *ControlFlowContext) ReturnAliasesArgument(
	call *ast.CallExpr,
	result int,
	argument int,
) bool {
	callee := c.staticCallee(call)
	if callee == nil || result < 0 || argument < 0 || argument >= len(call.Args) {
		return false
	}
	parameter, valid := StaticCallParameter(c.typesContext.info, call, callee, argument)
	return valid && c.effects.ReturnAliasesArgument(callee, result, parameter)
}

// ReceiverCopyResult reports whether an exact call result is nil or the
// address of a copy of the method's receiver that shares every resource the
// receiver holds, so the caller owns nothing new to close.
func (c *ControlFlowContext) ReceiverCopyResult(call *ast.CallExpr, result int) bool {
	if c == nil || c.effects == nil {
		return false
	}
	callee := c.staticCallee(call)
	return callee != nil && result >= 0 && c.effects.ReceiverCopyResult(callee, result)
}

// CleanupManagedResult reports whether an exact call result is returned from a
// helper only after cleanup has been registered on every normally returning
// path.
func (c *ControlFlowContext) CleanupManagedResult(call *ast.CallExpr, result int) bool {
	if c == nil || c.effects == nil {
		return false
	}
	callee := c.staticCallee(call)
	return callee != nil && result >= 0 && c.effects.CleanupManagedResult(callee, result)
}

// OwnedHTTPResponseResult reports whether a statically resolved call result
// is an *http.Response whose open body the caller owns, because the callee
// returns a response it acquired from net/http, directly or through another
// such helper, without closing, storing or handing on its body.
func (c *ControlFlowContext) OwnedHTTPResponseResult(call *ast.CallExpr, result int) bool {
	callee := c.staticCallee(call)
	return callee != nil && result >= 0 && c.effects.OwnedHTTPResponseResult(callee, result)
}

// HTTPBodyEffect is what a function does on every normally returning path
// to the body of a *http.Response or io.ReadCloser parameter, under the
// strict allowlist that only http-response-body-not-closed reads.
// HTTPBodyEnded ends the body on every such path. HTTPBodyBorrowed leaves
// it with the caller: the function never hands it on, and it ends it, if
// at all, only on the right of && or || in an assignment to blank
// identifiers whose value reaches the ending call through parentheses, !
// and binary operators alone, with no later call, so it may close the
// body on some paths without passing on which through that statement. A
// caller that can learn the condition anyway, by recomputing it or from a
// result, pointer or variable the function sets from it, is reported
// where it skips the close.
// A function with two such ends, which may cover each other, and every
// other function is HTTPBodyUnknown.
type HTTPBodyEffect uint8

const (
	HTTPBodyUnknown HTTPBodyEffect = iota
	HTTPBodyBorrowed
	HTTPBodyEnded
)

// HTTPBodyEffect returns the body effect of the parameter that argument
// binds in a statically resolved call.
func (c *ControlFlowContext) HTTPBodyEffect(call *ast.CallExpr, argument int) HTTPBodyEffect {
	callee := c.staticCallee(call)
	parameter, valid := StaticCallParameter(c.Info(), call, callee, argument)
	if !valid {
		return HTTPBodyUnknown
	}
	return c.effects.HTTPBodyEffect(callee, parameter)
}

// Pure reports whether a statically resolved call has no side effects: its
// callee is pure and no argument is a function value. Interface dispatch,
// function values, and unknown functions are impure.
func (c *ControlFlowContext) Pure(call *ast.CallExpr) bool {
	callee := c.staticCallee(call)
	if callee == nil {
		return false
	}
	for _, argument := range call.Args {
		if type_ := c.typesContext.info.TypeOf(argument);
			type_ == nil || isSignature(type_) {
			return false
		}
	}
	return c.effects.Pure(callee)
}

// ReturnState returns a configured nil/error relationship for one statically
// resolved call.
func (c *ControlFlowContext) ReturnState(
	call *ast.CallExpr,
	valueResult int,
	errorResult int,
) ReturnStateSummary {
	callee := c.staticCallee(call)
	if callee == nil || valueResult < 0 || errorResult < 0 {
		return ReturnStateSummary{}
	}
	return c.effects.ReturnState(callee, valueResult, errorResult)
}

// ResultState returns the proven unconditional nilness of one statically
// resolved call result.
func (c *ControlFlowContext) ResultState(call *ast.CallExpr, result int) NilState {
	callee := c.staticCallee(call)
	if callee == nil || result < 0 {
		return NilStateUnknown
	}
	return c.effects.ResultState(callee, result)
}

// ResultStateFor returns the proven unconditional nilness of one result from
// an exact statically selected function or method.
func (c *ControlFlowContext) ResultStateFor(function *types.Func, result int) NilState {
	if c == nil || c.effects == nil || function == nil || result < 0 {
		return NilStateUnknown
	}
	return c.effects.ResultState(function, result)
}

func (c *ControlFlowContext) staticCallee(call *ast.CallExpr) *types.Func {
	if c == nil || c.typesContext == nil || c.effects == nil || call == nil {
		return nil
	}
	return typeutil.StaticCallee(c.typesContext.info, call)
}

// StaticCallParameter maps one call argument to the callee parameter index.
// Method-expression calls expose the receiver as argument zero even though the
// receiver is not part of a configured or inferred parameter contract.
func StaticCallParameter(
	info *types.Info,
	call *ast.CallExpr,
	callee *types.Func,
	argument int,
) (int, bool) {
	if info == nil || call == nil || callee == nil || argument < 0 {
		return 0, false
	}
	signature, _ := callee.Type().(*types.Signature)
	if signature == nil || signature.Params() == nil {
		return 0, false
	}
	parameter := argument
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selection := info.Selections[selector];
		selection != nil && selection.Kind() == types.MethodExpr {
		parameter--
	}
	if parameter < 0 {
		return 0, false
	}
	if signature.Variadic() && parameter >= signature.Params().Len() - 1 {
		parameter = signature.Params().Len() - 1
	}
	return parameter, parameter >= 0 && parameter < signature.Params().Len()
}

// IllTyped reports whether package loading encountered type errors.
func (c *ControlFlowContext) IllTyped() bool {
	return c != nil && c.typesContext.IllTyped()
}

// File returns the exact immutable source version for the current package AST.
func (c *ControlFlowContext) File() *source.File {
	if c == nil {
		return nil
	}
	return c.typesContext.File()
}

// PackageID returns the opaque go/packages identity for the current package.
func (c *ControlFlowContext) PackageID() string {
	if c == nil {
		return ""
	}
	return c.typesContext.PackageID()
}

// Package returns the shared read-only go/types package.
func (c *ControlFlowContext) Package() *types.Package {
	if c == nil {
		return nil
	}
	return c.typesContext.Package()
}

// Info returns the shared read-only type information for package AST nodes.
func (c *ControlFlowContext) Info() *types.Info {
	if c == nil {
		return nil
	}
	return c.typesContext.Info()
}

// PackageSyntax returns the package-loaded syntax trees indexed by Info.
// Callers must treat the returned trees as immutable.
func (c *ControlFlowContext) PackageSyntax() *PackageSyntax {
	if c == nil || c.typesContext == nil {
		return nil
	}
	return c.typesContext.PackageSyntax()
}

// Range maps a package AST node to its current physical source range.
func (c *ControlFlowContext) Range(node ast.Node) (source.Range, error) {
	if c == nil || c.typesContext == nil {
		return source.Range{}, fmt.Errorf("control-flow range requires a context")
	}
	return c.typesContext.Range(node)
}

// PositionRange maps package positions to the exact current physical source.
func (c *ControlFlowContext) PositionRange(start, end token.Pos) (source.Range, error) {
	if c == nil || c.typesContext == nil {
		return source.Range{}, fmt.Errorf("control-flow range requires a context")
	}
	return c.typesContext.PositionRange(start, end)
}

// TokenRange maps a package position to the exact physical lexical token.
func (c *ControlFlowContext) TokenRange(position token.Pos) (source.Range, error) {
	if c == nil || c.typesContext == nil {
		return source.Range{}, fmt.Errorf("control-flow token range requires a context")
	}
	return c.typesContext.TokenRange(position)
}

// BooleanOption returns one configured boolean rule option.
func (c *ControlFlowContext) BooleanOption(name string) (bool, bool) {
	if c == nil || c.typesContext == nil {
		return false, false
	}
	return c.typesContext.BooleanOption(name)
}

// IntegerOption returns one configured integer rule option.
func (c *ControlFlowContext) IntegerOption(name string) (int64, bool) {
	if c == nil || c.typesContext == nil {
		return 0, false
	}
	return c.typesContext.IntegerOption(name)
}

// StringOption returns one configured string rule option.
func (c *ControlFlowContext) StringOption(name string) (string, bool) {
	if c == nil || c.typesContext == nil {
		return "", false
	}
	return c.typesContext.StringOption(name)
}

// StringsOption returns one independently owned string-list rule option.
func (c *ControlFlowContext) StringsOption(name string) ([]string, bool) {
	if c == nil || c.typesContext == nil {
		return nil, false
	}
	return c.typesContext.StringsOption(name)
}

// NewTypesContext constructs one read-only typed rule context.
func NewTypesContext(
	file *source.File,
	syntax *ast.File,
	fileSet *token.FileSet,
	packageID string,
	package_ *types.Package,
	info *types.Info,
	illTyped bool,
	options OptionSet,
	packageSyntax *PackageSyntax,
) *TypesContext {
	return &TypesContext{
		file: file,
		syntax: syntax,
		packageSyntax: packageSyntax,
		fileSet: fileSet,
		packageID: packageID,
		package_: package_,
		info: info,
		illTyped: illTyped,
		options: options,
	}
}

// WithModulePath returns a copy of the context that records the path of the
// module containing the package, or an empty path for packages outside any
// module.
func (c *TypesContext) WithModulePath(path string) *TypesContext {
	if c == nil {
		return nil
	}
	return &TypesContext{
		file: c.file,
		syntax: c.syntax,
		packageSyntax: c.packageSyntax,
		fileSet: c.fileSet,
		packageID: c.packageID,
		package_: c.package_,
		info: c.info,
		illTyped: c.illTyped,
		options: c.options,
		modulePath: path,
		importPaths: c.importPaths,
		importSources: c.importSources,
		resolveImport: c.resolveImport,
		declarationFileSet: c.declarationFileSet,
		sizes: c.sizes,
		loadScope: c.loadScope,
		identifyImport: c.identifyImport,
	}
}

// WithImportPaths returns a copy of the context that answers ImportPaths
// from the load's package listing.
func (c *TypesContext) WithImportPaths(lookup func(path string) ([]string, bool)) *TypesContext {
	if c == nil {
		return nil
	}
	return &TypesContext{
		file: c.file,
		syntax: c.syntax,
		packageSyntax: c.packageSyntax,
		fileSet: c.fileSet,
		packageID: c.packageID,
		package_: c.package_,
		info: c.info,
		illTyped: c.illTyped,
		options: c.options,
		modulePath: c.modulePath,
		importPaths: lookup,
		importSources: c.importSources,
		resolveImport: c.resolveImport,
		declarationFileSet: c.declarationFileSet,
		sizes: c.sizes,
		loadScope: c.loadScope,
		identifyImport: c.identifyImport,
	}
}

// ImportSource is one compiled Go file of a package and the exact text the
// run analyzes for it. Callers must not change Contents.
type ImportSource struct {
	Path string
	Contents []byte
}

// WithImportSources returns a copy of the context that answers
// ImportSources from the load's package listing.
func (c *TypesContext) WithImportSources(
	lookup func(path string) ([]ImportSource, bool, error),
) *TypesContext {
	if c == nil {
		return nil
	}
	copied := c.WithImportPaths(c.importPaths)
	copied.importSources = lookup
	return copied
}

// ImportedPackage is a package as the load lists it: its package path,
// which differs from the import path for a vendored package, and its name.
type ImportedPackage struct {
	Path string
	Name string
}

// WithImportResolution returns a copy of the context that answers
// ResolveImport from the load's package listing and Sizes with the
// analysis target's type sizes.
func (c *TypesContext) WithImportResolution(
	resolve func(from, path string) (ImportedPackage, bool),
	sizes types.Sizes,
) *TypesContext {
	if c == nil {
		return nil
	}
	copied := c.WithImportPaths(c.importPaths)
	copied.resolveImport = resolve
	copied.sizes = sizes
	return copied
}

// WithLoadScope returns a copy of the context that shares scope with the
// load's other analyzed packages and identifies, through identify, the
// package the load lists under a path in the analyzed package's import
// closure. Two paths share a value in scope only when identify gives the
// same identity, so a test variant, which the load lists under its
// package's path, does not share the package's value.
func (c *TypesContext) WithLoadScope(
	scope *LoadScope,
	identify func(path string) (any, bool),
) *TypesContext {
	if c == nil {
		return nil
	}
	copied := c.WithImportPaths(c.importPaths)
	copied.loadScope = scope
	copied.identifyImport = identify
	return copied
}

// WithDeclarationFileSets returns a copy of the context that answers
// DeclarationFileSet from the load's packages. An editor session keeps
// the dependencies of a reloaded package from an earlier load, so their
// positions resolve against that load's file set, not the package's.
func (c *TypesContext) WithDeclarationFileSets(
	lookup func(*types.Package) (*token.FileSet, bool),
) *TypesContext {
	if c == nil {
		return nil
	}
	copied := c.WithImportPaths(c.importPaths)
	copied.declarationFileSet = lookup
	return copied
}

// DeclarationFileSet returns the file set that resolves the positions of
// the objects declared in pkg: the one the load recorded for it, or the
// analyzed package's when the load does not list pkg, as for a context
// whose packages share one file set.
func (c *TypesContext) DeclarationFileSet(pkg *types.Package) *token.FileSet {
	if c == nil {
		return nil
	}
	if c.declarationFileSet != nil {
		if fileSet, listed := c.declarationFileSet(pkg); listed {
			return fileSet
		}
	}
	return c.fileSet
}

// ResolveImport returns the package an import path written in the source
// of the loaded package from refers to. Only types-tier rules that
// declare ReadsImportSource receive it; it reports false for any other
// rule and for an import the load did not list or could not resolve.
func (c *TypesContext) ResolveImport(from, path string) (ImportedPackage, bool) {
	if c == nil || c.resolveImport == nil {
		return ImportedPackage{}, false
	}
	return c.resolveImport(from, path)
}

// Sizes returns the analysis target's type sizes, or nil when the context
// was given none.
func (c *TypesContext) Sizes() types.Sizes {
	if c == nil {
		return nil
	}
	return c.sizes
}

// ImportSources returns the compiled Go files, as the go command lists
// them, of a package the analyzed package reaches, with the text the run
// analyzes: an overlay's text before the captured or on-disk file, so a
// rule can read what export data drops, such as comments. Only types-tier
// rules that declare ReadsImportSource receive it; it reports false for
// any other rule and for a package the load did not list.
func (c *TypesContext) ImportSources(path string) ([]ImportSource, bool, error) {
	if c == nil || c.importSources == nil {
		return nil, false, nil
	}
	return c.importSources(path)
}

// ImportPaths returns the direct imports of a package the analyzed package
// reaches, as the go command lists them, including imports used only in
// function bodies. Unlike Imports on a *types.Package read from export
// data, it does not depend on whether that package was type-checked from
// source. It reports false when the load did not list the package.
func (c *TypesContext) ImportPaths(path string) ([]string, bool) {
	if c == nil || c.importPaths == nil {
		return nil, false
	}
	return c.importPaths(path)
}

// ModulePath returns the path of the module containing the package, or an
// empty string when the load recorded none.
func (c *TypesContext) ModulePath() string {
	if c == nil {
		return ""
	}
	return c.modulePath
}

// PackageSyntax returns the package-loaded syntax trees indexed by Info.
// Callers must treat the returned trees as immutable.
func (c *TypesContext) PackageSyntax() *PackageSyntax {
	if c == nil {
		return nil
	}
	return c.packageSyntax
}

func (c *TypesContext) memoized(key string, build func() any) any {
	if c == nil || build == nil {
		return nil
	}
	c.memoLock.Lock()
	defer c.memoLock.Unlock()
	if c.memo == nil {
		c.memo = make(map[string]any)
	}
	if value, found := c.memo[key]; found {
		return value
	}
	value := build()
	c.memo[key] = value
	return value
}

// Syntax returns the package-loaded syntax tree whose nodes are indexed by
// Info. Callers must treat it as immutable.
func (c *TypesContext) Syntax() *ast.File {
	if c == nil {
		return nil
	}
	return c.syntax
}

// IllTyped reports whether package loading encountered type errors.
func (c *TypesContext) IllTyped() bool {
	return c != nil && c.illTyped
}

// File returns the exact immutable source version for the current package AST.
func (c *TypesContext) File() *source.File {
	if c == nil {
		return nil
	}
	return c.file
}

// BooleanOption returns one configured boolean rule option.
func (c *TypesContext) BooleanOption(name string) (bool, bool) {
	if c == nil {
		return false, false
	}
	return c.options.Boolean(name)
}

// IntegerOption returns one configured integer rule option.
func (c *TypesContext) IntegerOption(name string) (int64, bool) {
	if c == nil {
		return 0, false
	}
	return c.options.Integer(name)
}

// StringOption returns one configured string rule option.
func (c *TypesContext) StringOption(name string) (string, bool) {
	if c == nil {
		return "", false
	}
	return c.options.String(name)
}

// StringsOption returns one independently owned string-list rule option.
func (c *TypesContext) StringsOption(name string) ([]string, bool) {
	if c == nil {
		return nil, false
	}
	return c.options.Strings(name)
}

// PackageID returns the opaque go/packages identity for the current package.
func (c *TypesContext) PackageID() string {
	if c == nil {
		return ""
	}
	return c.packageID
}

// Package returns the shared read-only go/types package.
func (c *TypesContext) Package() *types.Package {
	if c == nil {
		return nil
	}
	return c.package_
}

// Info returns the shared read-only type information for package AST nodes.
func (c *TypesContext) Info() *types.Info {
	if c == nil {
		return nil
	}
	return c.info
}

// Range maps a package AST node to its current physical source range.
func (c *TypesContext) Range(node ast.Node) (source.Range, error) {
	if node == nil {
		return source.Range{}, fmt.Errorf("typed range requires a syntax node")
	}
	range_, err := c.PositionRange(node.Pos(), node.End())
	if err != nil {
		return source.Range{}, err
	}
	range_.End = c.file.NodeEnd(range_.End)
	return range_, nil
}

// PositionRange maps package positions to the exact current physical source.
func (c *TypesContext) PositionRange(start, end token.Pos) (source.Range, error) {
	if c == nil || c.file == nil || c.fileSet == nil {
		return source.Range{}, fmt.Errorf(
			"typed range requires source and package positions",
		)
	}
	if !start.IsValid() || !end.IsValid() {
		return source.Range{}, fmt.Errorf("typed range positions are invalid")
	}
	physicalStart := c.fileSet.PositionFor(start, false)
	physicalEnd := c.fileSet.PositionFor(end, false)
	if physicalStart.Filename != c.file.Path() || physicalEnd.Filename != c.file.Path() {
		return source.Range{}, fmt.Errorf(
			"typed range positions belong to another source file",
		)
	}
	range_ := source.Range{Start: physicalStart.Offset, End: physicalEnd.Offset}
	if _, valid := c.file.Slice(range_); !valid {
		return source.Range{}, fmt.Errorf(
			"typed positions map to an invalid physical range",
		)
	}
	return range_, nil
}

// TokenRange maps a package position to the exact physical lexical token.
func (c *TypesContext) TokenRange(position token.Pos) (source.Range, error) {
	if c == nil || c.file == nil || c.fileSet == nil || !position.IsValid() {
		return source.Range{}, fmt.Errorf(
			"typed token range requires source and a package position",
		)
	}
	physical := c.fileSet.PositionFor(position, false)
	if physical.Filename != c.file.Path() {
		return source.Range{}, fmt.Errorf(
			"typed token position belongs to another source file",
		)
	}
	range_, found := c.file.TokenRangeAtOffset(physical.Offset)
	if !found {
		return source.Range{}, fmt.Errorf(
			"typed token position does not identify a physical token",
		)
	}
	return range_, nil
}

// Range maps an isolated syntax node to its exact physical byte range.
func (c *Context) Range(node ast.Node) (source.Range, error) {
	if c == nil || c.file == nil || node == nil {
		return source.Range{}, fmt.Errorf("range requires a source file and syntax node")
	}
	start, startFound := c.file.PhysicalOffset(node.Pos())
	end, endFound := c.file.PhysicalOffset(node.End())
	result := source.Range{Start: start, End: c.file.NodeEnd(end)}
	if !startFound || !endFound {
		return source.Range{}, fmt.Errorf(
			"syntax node positions do not map to physical source",
		)
	}
	if _, valid := c.file.Slice(result); !valid {
		return source.Range{}, fmt.Errorf("syntax node maps to an invalid physical range")
	}
	return result, nil
}

// Related identifies a secondary physical source range.
type Related struct {
	Range source.Range
	Message string
	// Label, when set, is a short phrase saying why this span matters, such
	// as "error assigned here". The text reporter writes it after the span's
	// markers in place of Message, so it must stand alone; Message remains
	// in the short and machine reporters.
	Label string
}

// Edit is one exact byte replacement proposed by a fix.
type Edit struct {
	Range source.Range
	NewText string
}

// ImportRequirement identifies one exact package binding required by a fix.
type ImportRequirement struct {
	Path string
	Name string
}

// Validate rejects package bindings that cannot be represented as an exact
// ordinary Go import.
func (r ImportRequirement) Validate() error {
	if err := module.CheckImportPath(r.Path); err != nil || r.Path == "C" {
		return fmt.Errorf("required import path %q is invalid", r.Path)
	}
	if !token.IsIdentifier(r.Name) || r.Name == "_" || r.Name == "." {
		return fmt.Errorf("required import name %q is invalid", r.Name)
	}
	return nil
}

// Fix is one named, safety-classified set of source edits.
type Fix struct {
	Name string
	Safety FixSafety
	Edits []Edit
	RequiredImports []ImportRequirement
}

// FixWithholdingReason classifies why a declared fix was not offered for one
// source-specific finding.
type FixWithholdingReason string

const (
	FixWithheldComments FixWithholdingReason = "comments"
	// FixWithheldSemantics means the rewrite would change what the code
	// means in this context, such as turning a constant into a non-constant.
	FixWithheldSemantics FixWithholdingReason = "semantics"
)

// WithheldFix records a declared fix that could not be offered safely for one
// source-specific finding.
type WithheldFix struct {
	Name string
	Reason FixWithholdingReason
	Message string
}

// Finding is the rule-owned portion of a diagnostic.
type Finding struct {
	MessageKey string
	Message string
	Range source.Range
	// Label, when set, is a short phrase saying why the primary span is at
	// fault, such as "returned here without context". The text reporter
	// writes it after the span's carets.
	Label string
	Related []Related
	Notes []string
	Help string
	Fixes []Fix
	WithheldFixes []WithheldFix
	// WidenedFromPoint reports that the source located the finding at its
	// start alone and Range was widened from there to underline the code at
	// fault. A baseline entry generated while it was a point still owns it.
	WidenedFromPoint bool
}

// Diagnostic is one source-versioned, reporter-ready lint diagnostic.
type Diagnostic struct {
	RuleID string
	Severity Severity
	Targets []string
	MessageKey string
	Message string
	Path string
	Digest source.Digest
	Range source.Range
	// Label is the primary span's label, as Finding.Label.
	Label string
	Related []Related
	Notes []string
	Help string
	Fixes []Fix
	WithheldFixes []WithheldFix
	// WidenedFromPoint reports that the source located the finding at its
	// start alone and Range was widened from there to underline the code at
	// fault. A baseline entry generated while it was a point still owns it.
	WidenedFromPoint bool
}

// LevelOriginKind is the kind of source that set a rule's level.
type LevelOriginKind string

const (
	// OriginProfile is a profile's groups or rules; Detail names the
	// profile.
	OriginProfile LevelOriginKind = "profile"
	// OriginPresets is the configured group list; Detail names the key,
	// lint.presets or lint.preset.
	OriginPresets LevelOriginKind = "presets"
	// OriginRules is a [lint.rules] entry.
	OriginRules LevelOriginKind = "rules"
	// OriginOverride is a [[lint.overrides]] entry; Paths lists its paths.
	OriginOverride LevelOriginKind = "override"
	// OriginCLI is a command-line lint level; Detail is the flag as written,
	// such as -D suspicious, with its Level and Targets.
	OriginCLI LevelOriginKind = "cli"
	// OriginOnly is a rule enabled by --only.
	OriginOnly LevelOriginKind = "only"
)

// LevelOrigin says where a rule's level was set. The zero value is unknown.
type LevelOrigin struct {
	Kind LevelOriginKind `json:"kind"`
	// Detail names the profile, presets key or command-line flag.
	Detail string `json:"detail,omitempty"`
	// Group is the group that enabled the rule for a profile or presets.
	Group string `json:"group,omitempty"`
	// Implicit reports a profile that applies because the configuration
	// chose none.
	Implicit bool `json:"implicit,omitempty"`
	// Paths are the path patterns of an OriginOverride entry.
	Paths []string `json:"paths,omitempty"`
	// Level and Targets are the lint level and its targets of an OriginCLI
	// origin.
	Level LintLevel `json:"level,omitempty"`
	Targets []string `json:"targets,omitempty"`
	// File is the configuration file that holds the setting, as a display
	// path: relative to the working directory, or absolute otherwise.
	File string `json:"file,omitempty"`
	// Raised reports that lint.warnings-as-errors raised the level to error.
	Raised bool `json:"raised,omitempty"`
	// Only reports that --only lists the rule, which keeps it enabled even
	// when the configuration turns it off.
	Only bool `json:"only,omitempty"`
}

// Selection is one enabled rule with its resolved severity and cost.
type Selection struct {
	ID string
	Severity Severity
	Requirement Requirement
	Options OptionSet
	// Origin says where the rule's level was set.
	Origin LevelOrigin
}

// File returns the exact immutable source version for the syntax rule.
func (c *Context) File() *source.File {
	if c == nil {
		return nil
	}
	return c.file
}

// BooleanOption returns one configured boolean rule option.
func (c *Context) BooleanOption(name string) (bool, bool) {
	if c == nil {
		return false, false
	}
	return c.options.Boolean(name)
}

// IntegerOption returns one configured integer rule option.
func (c *Context) IntegerOption(name string) (int64, bool) {
	if c == nil {
		return 0, false
	}
	return c.options.Integer(name)
}

// StringOption returns one configured string rule option.
func (c *Context) StringOption(name string) (string, bool) {
	if c == nil {
		return "", false
	}
	return c.options.String(name)
}

// StringsOption returns one independently owned string-list rule option.
func (c *Context) StringsOption(name string) ([]string, bool) {
	if c == nil {
		return nil, false
	}
	return c.options.Strings(name)
}

// PositionRange converts a token range when a caller already owns positions.
func (c *Context) PositionRange(start, end token.Pos) (source.Range, error) {
	if c == nil || c.file == nil {
		return source.Range{}, fmt.Errorf("range requires a source file")
	}
	physicalStart, startFound := c.file.PhysicalOffset(start)
	physicalEnd, endFound := c.file.PhysicalOffset(end)
	result := source.Range{Start: physicalStart, End: physicalEnd}
	if !startFound || !endFound {
		return source.Range{}, fmt.Errorf("positions do not map to physical source")
	}
	if _, valid := c.file.Slice(result); !valid {
		return source.Range{}, fmt.Errorf("positions map to an invalid physical range")
	}
	return result, nil
}

// PreviousSignificantToken returns the lexical token before a parsed position,
// ignoring comments and automatically inserted semicolons.
func (c *Context) PreviousSignificantToken(position token.Pos) (source.Token, bool) {
	if c == nil || c.file == nil {
		return source.Token{}, false
	}
	return c.file.PreviousSignificantToken(position)
}
