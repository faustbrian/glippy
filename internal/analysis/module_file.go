package analysis

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"golang.org/x/mod/modfile"
	"golang.org/x/tools/go/packages"

	"github.com/faustbrian/glippy/internal/policy"
	"github.com/faustbrian/glippy/internal/policy/modulefile"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
	"github.com/faustbrian/glippy/internal/suppressions"
)

// ModuleFileCheckFactory constructs a check of main modules' go.mod files from
// the resolved [lint.policy] table. An error means the policy is invalid for
// the rule.
type ModuleFileCheckFactory func(policy.Policy) (modulefile.Check, error)

// moduleFileRule is a policy rule whose findings anchor in the go.mod file of
// each main module that owns an analyzed package, rather than in Go source.
type moduleFileRule struct {
	metadata rules.Metadata
	factory ModuleFileCheckFactory
}

func (r *moduleFileRule) Metadata() rules.Metadata {
	return rules.CloneMetadata(r.metadata)
}

// AdaptModuleFileRule adapts one go.mod policy check. Like a policy analyzer,
// the rule belongs only to the policy preset, runs at the types tier, whose
// package load names the main modules, and must accept the empty policy.
func AdaptModuleFileRule(
	factory ModuleFileCheckFactory,
	metadata rules.Metadata,
) (rules.Rule, error) {
	if factory == nil {
		return nil, fmt.Errorf("adapt go.mod rule: nil factory")
	}
	if !slices.Equal(metadata.Presets, []rules.Preset{rules.PresetPolicy}) {
		return nil, fmt.Errorf(
			"adapt go.mod rule %q: metadata must belong only to the policy preset",
			metadata.ID,
		)
	}
	if metadata.Requirement != rules.RequireTypes {
		return nil, fmt.Errorf(
			"adapt go.mod rule %q: go.mod rules run at the types tier",
			metadata.ID,
		)
	}
	if len(metadata.Options) != 0 || len(metadata.Fixes) != 0 {
		return nil, fmt.Errorf(
			"adapt go.mod rule %q: go.mod rules take [lint.policy] and offer no fixes",
			metadata.ID,
		)
	}
	rule := &moduleFileRule{metadata: rules.CloneMetadata(metadata), factory: factory}
	if _, err := rule.check(policy.Policy{}); err != nil {
		return nil, fmt.Errorf(
			"adapt go.mod rule %q: the empty policy must be valid: %w",
			metadata.ID,
			err,
		)
	}
	return rule, nil
}

// check constructs the rule's check for configured.
func (r *moduleFileRule) check(configured policy.Policy) (modulefile.Check, error) {
	check, err := r.factory(configured.Clone())
	if err != nil {
		return nil, &PolicyError{RuleID: r.metadata.ID, Err: err}
	}
	return check, nil
}

// partitionModuleFileRules separates go.mod rules from the native types rules.
func partitionModuleFileRules(
	registry *rules.Registry,
	selection []rules.Selection,
) ([]rules.Selection, []rules.Selection) {
	native := make([]rules.Selection, 0, len(selection))
	moduleFiles := make([]rules.Selection, 0)
	for _, selected := range selection {
		rule, _ := registry.Lookup(selected.ID)
		if _, found := rule.(*moduleFileRule); found {
			moduleFiles = append(moduleFiles, selected)
		} else {
			native = append(native, selected)
		}
	}
	return native, moduleFiles
}

// moduleFileSource is one parsed main module go.mod file.
type moduleFileSource struct {
	source *source.File
	syntax *modfile.File
}

// mainModuleFiles returns the go.mod file of every main module that owns one
// of the analyzed packages, in path order.
func mainModuleFiles(owners []*packages.Package) []string {
	paths := make([]string, 0)
	seen := make(map[string]bool)
	for _, owner := range owners {
		module := owner.Module
		if module == nil || !module.Main || module.GoMod == "" || seen[module.GoMod] {
			continue
		}
		seen[module.GoMod] = true
		paths = append(paths, module.GoMod)
	}
	slices.Sort(paths)
	return paths
}

// loadModuleFile reads and parses one go.mod file. Overlay content wins over
// the disk, as it does for the package load.
func loadModuleFile(path string, overlay map[string][]byte) (moduleFileSource, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return moduleFileSource{}, fmt.Errorf(
			"go.mod path %q is not normalized absolute",
			path,
		)
	}
	data, overlaid := overlay[path]
	if !overlaid {
		var err error
		data, err = os.ReadFile(path)
		if err != nil {
			return moduleFileSource{}, fmt.Errorf("read go.mod: %w", err)
		}
	}
	syntax, err := modfile.Parse(path, data, nil)
	if err != nil {
		return moduleFileSource{}, fmt.Errorf("parse go.mod: %w", err)
	}
	file, err := source.LoadModuleFile(path, data, moduleFileComments(syntax.Syntax))
	if err != nil {
		return moduleFileSource{}, fmt.Errorf("load go.mod %q: %w", path, err)
	}
	return moduleFileSource{source: file, syntax: syntax}, nil
}

// moduleFileComments returns the physical ranges of every comment in a parsed
// go.mod file in source order.
func moduleFileComments(syntax *modfile.FileSyntax) []source.Range {
	var ranges []source.Range
	add := func(comments *modfile.Comments) {
		for _, group := range
			[][]modfile.Comment{comments.Before, comments.Suffix, comments.After} {
			for _, comment := range group {
				// modfile records a blank line inside a block as an empty
				// comment placeholder.
				if comment.Token == "" {
					continue
				}
				ranges = append(
					ranges,
					source.Range{
						Start: comment.Start.Byte,
						End: comment.Start.Byte + len(comment.Token),
					},
				)
			}
		}
	}
	add(syntax.Comment())
	for _, statement := range syntax.Stmt {
		add(statement.Comment())
		if block, found := statement.(*modfile.LineBlock); found {
			add(block.LParen.Comment())
			for _, line := range block.Line {
				add(line.Comment())
			}
			add(block.RParen.Comment())
		}
	}
	slices.SortFunc(
		ranges,
		func(left, right source.Range) int {
			return left.Start - right.Start
		},
	)
	return ranges
}

// moduleFileDiagnostics runs the selected go.mod rules over one go.mod file.
func moduleFileDiagnostics(
	registry *rules.Registry,
	selection []rules.Selection,
	configured policy.Policy,
	file moduleFileSource,
) ([]rules.Diagnostic, []string, error) {
	var diagnostics []rules.Diagnostic
	var wholeFileRules []string
	for _, selected := range selection {
		rule, _ := registry.Lookup(selected.ID)
		check, err := rule.(*moduleFileRule).check(configured)
		if err != nil {
			return nil, nil, err
		}
		findings, err := check(file.syntax)
		if err != nil {
			return nil, nil, fmt.Errorf(
				"%s: check %s: %w",
				selected.ID,
				file.source.Path(),
				err,
			)
		}
		for _, finding := range findings {
			messageKey := selected.ID
			if finding.Key != "" {
				messageKey += ":" + finding.Key
			}
			if finding.WholeFile && !slices.Contains(wholeFileRules, selected.ID) {
				wholeFileRules = append(wholeFileRules, selected.ID)
			}
			diagnostics = append(
				diagnostics,
				rules.Diagnostic{
					RuleID: selected.ID,
					Severity: selected.Severity,
					MessageKey: messageKey,
					Message: finding.Message,
					Path: file.source.Path(),
					Digest: file.source.Digest(),
					Range: source.Range{Start: finding.Start, End: finding.End},
				},
			)
		}
	}
	return diagnostics, wholeFileRules, nil
}

// appendModuleFileResults adds one result for each main module go.mod file,
// with the go.mod rules' diagnostics suppressed as in Go files, and adds the
// files to the result's sources. Without a selected go.mod rule it adds
// nothing.
func appendModuleFileResults(
	ctx context.Context,
	result *PackageResult,
	registry *rules.Registry,
	options RunOptions,
	selection []rules.Selection,
	paths []string,
	overlay map[string][]byte,
) error {
	if len(selection) == 0 {
		return nil
	}
	added := PackageSourceSet{files: make(map[string]*source.File, len(paths))}
	for _, path := range paths {
		fileResult, file, err := moduleFileResult(
			ctx,
			registry,
			options,
			selection,
			path,
			overlay,
		)
		if err != nil {
			return err
		}
		result.Files = append(result.Files, fileResult)
		added.paths = append(added.paths, path)
		added.files[path] = file
	}
	merged, err := MergePackageSourceSets(result.Sources, added)
	if err != nil {
		return err
	}
	result.Sources = merged
	return nil
}

// moduleFileResult checks one go.mod file and returns its result and the
// source it was read from.
func moduleFileResult(
	ctx context.Context,
	registry *rules.Registry,
	options RunOptions,
	selection []rules.Selection,
	path string,
	overlay map[string][]byte,
) (Result, *source.File, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, nil, err
	}
	file, err := loadModuleFile(path, overlay)
	if err != nil {
		return Result{}, nil, err
	}
	diagnostics, wholeFileRules, err := moduleFileDiagnostics(
		registry,
		selection,
		options.Policy,
		file,
	)
	if err != nil {
		return Result{}, nil, err
	}
	fileResolution, err := options.RuleResolutionForPath(path)
	if err != nil {
		return Result{}, nil, fmt.Errorf("resolve go.mod policy: %w", err)
	}
	fileSelection, err := registry.ResolveOptions(fileResolution)
	if err != nil {
		return Result{}, nil, fmt.Errorf("resolve go.mod policy: %w", err)
	}
	diagnostics = OrderDiagnostics(selectFileDiagnostics(diagnostics, fileSelection))
	index, problems := suppressions.Parse(
		file.source,
		suppressions.ParseOptions{
			KnownRules: registry.IDs(),
			RequireReason: options.RequireSuppressionReason,
			ExpiryCutoff: options.SuppressionExpiryCutoff,
			SelectedRules: selectedRuleIDs(fileSelection),
		},
	)
	application := index.Apply(diagnostics)
	return Result{
		Path: path,
		Digest: file.source.Digest(),
		ModuleFile: true,
		WholeFileRules: wholeFileRules,
		Requirement: rules.MaximumRequirement(fileSelection),
		Selection: slices.Clone(fileSelection),
		Diagnostics: application.Diagnostics,
		Suppressed: application.Suppressed,
		UnusedSuppressions: application.Unused,
		SuppressionProblems: problems,
		Abstentions: []RuleAbstention{},
		AdvisoryWarnings: options.AdvisoryWarnings,
	}, file.source, nil
}

// RunModuleFile analyzes one go.mod file with the go.mod rules of selection,
// as a package run analyzes the go.mod file of a main module, with text in
// place of the file on disk. Without a selected go.mod rule the result has no
// files and no source.
func RunModuleFile(
	ctx context.Context,
	registry *rules.Registry,
	options RunOptions,
	selection []rules.Selection,
	path string,
	text []byte,
) (PackageResult, *source.File, error) {
	_, moduleFileSelection := partitionModuleFileRules(registry, selection)
	if len(moduleFileSelection) == 0 {
		return PackageResult{Files: []Result{}}, nil, nil
	}
	result, file, err := moduleFileResult(
		ctx,
		registry,
		options,
		moduleFileSelection,
		path,
		map[string][]byte{path: text},
	)
	if err != nil {
		return PackageResult{}, nil, err
	}
	return PackageResult{
		Files: []Result{result},
		Sources: PackageSourceSet{
			paths: []string{path},
			files: map[string]*source.File{path: file},
		},
	}, file, nil
}
