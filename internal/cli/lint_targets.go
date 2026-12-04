package cli

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sort"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/config"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
	"github.com/faustbrian/glippy/internal/suppressions"
)

func runLintTargetMatrix(
	ctx context.Context,
	registry *rules.Registry,
	task lintPackageTask,
) (analysis.PackageResult, error) {
	combined, err := runLintTargets(ctx, registry, task)
	intersectTargetMatrixFindings(&combined, registry)
	return combined, err
}

func runLintTargets(
	ctx context.Context,
	registry *rules.Registry,
	task lintPackageTask,
) (analysis.PackageResult, error) {
	targets := slices.Clone(task.options.buildSelection.Targets)
	sort.Slice(
		targets,
		func(left, right int) bool {
			return targets[left].ID() < targets[right].ID()
		},
	)
	var combined analysis.PackageResult
	var matrixErr error
	for _, target := range targets {
		selected := task
		selected.options.buildSelection = config.Analysis{
			BuildTags: slices.Clone(target.BuildTags),
			GOOS: target.GOOS,
			GOARCH: target.GOARCH,
			CGOEnabled: target.CGOEnabled,
			ContractFiles: slices.Clone(task.options.buildSelection.ContractFiles),
			Contracts: task.options.buildSelection.Contracts,
		}
		result, analysisErr := runPackageAnalysis(ctx, registry, selected)
		var targetErr error
		combined, targetErr = mergeLintTargetResult(
			combined,
			result,
			target.ID(),
			analysisErr,
		)
		matrixErr = errors.Join(matrixErr, targetErr)
		if errors.Is(targetErr, context.Canceled) ||
			errors.Is(targetErr, context.DeadlineExceeded) {
			omitUnprovenMatrixUnusedSuppressions(&combined)
			return combined, matrixErr
		}
		if contextErr := ctx.Err(); contextErr != nil {
			omitUnprovenMatrixUnusedSuppressions(&combined)
			return combined, errors.Join(matrixErr, contextErr)
		}
	}
	if matrixErr != nil {
		omitUnprovenMatrixUnusedSuppressions(&combined)
	}
	return combined, matrixErr
}

// intersectTargetMatrixFindings drops the findings of rules that merge a
// target matrix by intersection unless every target that compiled the
// finding's file reported it. A finding under one of the rule's package
// message keys must instead be reported by every target that compiled its
// package, in any of the package's files. It is then kept once, preferably in
// a file every such target compiled, and attributed to all of them.
func intersectTargetMatrixFindings(result *analysis.PackageResult, registry *rules.Registry) {
	type packageFinding struct {
		packageID string
		ruleID string
		messageKey string
		message string
	}
	type anchor struct {
		path string
		range_ source.Range
		complete bool
	}
	merges := make(map[string]rules.TargetMatrixMerge)
	mergeFor := func(ruleID string) rules.TargetMatrixMerge {
		merge, found := merges[ruleID]
		if !found {
			metadata, _ := registry.Metadata(ruleID)
			merge = metadata.TargetMatrix
			merges[ruleID] = merge
		}
		return merge
	}
	packageScoped := func(diagnostic rules.Diagnostic) bool {
		merge := mergeFor(diagnostic.RuleID)
		return merge.Intersect &&
			slices.Contains(merge.PackageMessageKeys, diagnostic.MessageKey)
	}
	packageTargets := make(map[string][]string)
	for _, file := range result.Files {
		packageTargets[file.PackageID] = mergeTargetNames(
			packageTargets[file.PackageID],
			file.Targets,
		)
	}
	packageReporters := make(map[packageFinding][]string)
	anchors := make(map[packageFinding]anchor)
	for _, file := range result.Files {
		complete := slices.Equal(file.Targets, packageTargets[file.PackageID])
		for _, diagnostic := range targetMatrixFileDiagnostics(file) {
			if !packageScoped(diagnostic) {
				continue
			}
			key := packageFinding{
				file.PackageID,
				diagnostic.RuleID,
				diagnostic.MessageKey,
				diagnostic.Message,
			}
			packageReporters[key] = mergeTargetNames(
				packageReporters[key],
				diagnostic.Targets,
			)
			if current, found := anchors[key];
				!found || (complete && !current.complete) {
				anchors[key] = anchor{file.Path, diagnostic.Range, complete}
			}
		}
	}
	for index := range result.Files {
		file := &result.Files[index]
		filter := func(diagnostic *rules.Diagnostic) bool {
			if !packageScoped(*diagnostic) {
				return mergeFor(diagnostic.RuleID).Intersect &&
					!slices.Equal(diagnostic.Targets, file.Targets)
			}
			key := packageFinding{
				file.PackageID,
				diagnostic.RuleID,
				diagnostic.MessageKey,
				diagnostic.Message,
			}
			kept := anchors[key]
			if !slices.Equal(packageReporters[key], packageTargets[file.PackageID]) ||
				kept.path != file.Path ||
				kept.range_ != diagnostic.Range {
				return true
			}
			diagnostic.Targets = slices.Clone(packageReporters[key])
			return false
		}
		file.Diagnostics = filterTargetMatrixDiagnostics(file.Diagnostics, filter)
		file.PreexistingDiagnostics = filterTargetMatrixDiagnostics(
			file.PreexistingDiagnostics,
			filter,
		)
		file.Baselined = filterTargetMatrixDiagnostics(file.Baselined, filter)
		suppressed := file.Suppressed[:0]
		for index := range file.Suppressed {
			if !filter(&file.Suppressed[index].Diagnostic) {
				suppressed = append(suppressed, file.Suppressed[index])
			}
		}
		file.Suppressed = suppressed
	}
}

// filterTargetMatrixDiagnostics removes the diagnostics drop reports, which
// may also update the diagnostics it keeps.
func filterTargetMatrixDiagnostics(
	diagnostics []rules.Diagnostic,
	drop func(*rules.Diagnostic) bool,
) []rules.Diagnostic {
	kept := diagnostics[:0]
	for index := range diagnostics {
		if !drop(&diagnostics[index]) {
			kept = append(kept, diagnostics[index])
		}
	}
	return kept
}

func targetMatrixFileDiagnostics(file analysis.Result) []rules.Diagnostic {
	result := make(
		[]rules.Diagnostic,
		0,
		len(file.Diagnostics) +
			len(file.PreexistingDiagnostics) +
			len(file.Baselined) +
			len(file.Suppressed),
	)
	result = append(result, file.Diagnostics...)
	result = append(result, file.PreexistingDiagnostics...)
	result = append(result, file.Baselined...)
	for _, suppressed := range file.Suppressed {
		result = append(result, suppressed.Diagnostic)
	}
	return result
}

func omitUnprovenMatrixUnusedSuppressions(result *analysis.PackageResult) {
	if result == nil {
		return
	}
	for index := range result.Files {
		result.Files[index].UnusedSuppressions = nil
	}
}

func mergeLintTargetResult(
	combined analysis.PackageResult,
	result analysis.PackageResult,
	target string,
	analysisErr error,
) (analysis.PackageResult, error) {
	var resultErr error
	if analysisErr != nil {
		resultErr = fmt.Errorf("analyze target %s: %w", target, analysisErr)
	}
	if err := tagPackageResult(&result, target); err != nil {
		return combined, errors.Join(
			resultErr,
			fmt.Errorf("tag target %s: %w", target, err),
		)
	}
	merged, err := mergeTargetPackageResults(combined, result)
	if err != nil {
		return merged, errors.Join(resultErr, err)
	}
	return merged, resultErr
}

func tagPackageResult(result *analysis.PackageResult, target string) error {
	targetedSources, err := result.Sources.WithProblemTargets([]string{target})
	if err != nil {
		return err
	}
	result.Sources = targetedSources
	for index := range result.LoadDiagnostics {
		result.LoadDiagnostics[index].Targets = []string{target}
	}
	for index := range result.SourceProblems {
		result.SourceProblems[index].Targets = []string{target}
	}
	for index := range result.Files {
		file := &result.Files[index]
		file.Targets = []string{target}
		tagDiagnostics(file.Diagnostics, target)
		tagDiagnostics(file.PreexistingDiagnostics, target)
		tagDiagnostics(file.Baselined, target)
		for suppressedIndex := range file.Suppressed {
			file.Suppressed[suppressedIndex].Diagnostic.Targets = []string{target}
		}
	}
	return nil
}

func tagDiagnostics(diagnostics []rules.Diagnostic, target string) {
	for index := range diagnostics {
		diagnostics[index].Targets = []string{target}
	}
}

func mergeTargetPackageResults(
	left analysis.PackageResult,
	right analysis.PackageResult,
) (analysis.PackageResult, error) {
	if len(left.Files) == 0 &&
		len(left.LoadDiagnostics) == 0 &&
		len(left.SourceProblems) == 0 &&
		len(left.RootPackagePaths) == 0 &&
		len(left.DependencyPackagePaths) == 0 &&
		len(left.Sources.Paths()) == 0 {
		return right, nil
	}
	partial := left
	left.Files = slices.Clone(left.Files)
	mergedSources, err := analysis.MergePackageSourceSets(left.Sources, right.Sources)
	if err != nil {
		return partial, err
	}
	left.Sources = mergedSources
	left.RootPackagePaths = mergeTargetNames(left.RootPackagePaths, right.RootPackagePaths)
	left.DependencyPackagePaths = mergeTargetNames(
		left.DependencyPackagePaths,
		right.DependencyPackagePaths,
	)
	if right.Requirement > left.Requirement {
		left.Requirement = right.Requirement
	}
	if len(left.Selection) == 0 {
		left.Selection = slices.Clone(right.Selection)
	} else if !reflect.DeepEqual(left.Selection, right.Selection) {
		return partial, fmt.Errorf("target matrix resolved incompatible lint selections")
	}
	left.LoadDiagnostics = mergePackageDiagnostics(left.LoadDiagnostics, right.LoadDiagnostics)
	left.SourceProblems = mergeSourceProblems(left.SourceProblems, right.SourceProblems)
	byPath := make(map[string]int, len(left.Files))
	for index := range left.Files {
		byPath[left.Files[index].Path] = index
	}
	for _, candidate := range right.Files {
		index, found := byPath[candidate.Path]
		if !found {
			left.Files = append(left.Files, candidate)
			byPath[candidate.Path] = len(left.Files) - 1
			continue
		}
		merged, err := mergeTargetFileResults(left.Files[index], candidate)
		if err != nil {
			return partial, err
		}
		left.Files[index] = merged
	}
	sort.Slice(
		left.Files,
		func(first, second int) bool {
			return left.Files[first].Path < left.Files[second].Path
		},
	)
	return left, nil
}

func mergeTargetFileResults(left, right analysis.Result) (analysis.Result, error) {
	if left.Path != right.Path ||
		left.Digest != right.Digest ||
		left.PackageID != right.PackageID {
		return analysis.Result{}, fmt.Errorf(
			"target matrix source identity changed for %q",
			right.Path,
		)
	}
	left.Targets = mergeTargetNames(left.Targets, right.Targets)
	if right.Requirement > left.Requirement {
		left.Requirement = right.Requirement
	}
	if !reflect.DeepEqual(left.Selection, right.Selection) {
		return analysis.Result{}, fmt.Errorf(
			"target matrix selection changed for %q",
			right.Path,
		)
	}
	left.Diagnostics = mergeRuleDiagnostics(left.Diagnostics, right.Diagnostics)
	left.PreexistingDiagnostics = mergeRuleDiagnostics(
		left.PreexistingDiagnostics,
		right.PreexistingDiagnostics,
	)
	left.Baselined = mergeRuleDiagnostics(left.Baselined, right.Baselined)
	left.BaselineProblems = mergeComparableValues(left.BaselineProblems, right.BaselineProblems)
	left.Suppressed = mergeSuppressedDiagnostics(left.Suppressed, right.Suppressed)
	left.UnusedSuppressions = intersectComparableValues(
		left.UnusedSuppressions,
		right.UnusedSuppressions,
	)
	left.SuppressionProblems = mergeComparableValues(
		left.SuppressionProblems,
		right.SuppressionProblems,
	)
	return left, nil
}

func mergeRuleDiagnostics(left, right []rules.Diagnostic) []rules.Diagnostic {
	result := slices.Clone(left)
	for _, candidate := range right {
		found := false
		for index := range result {
			currentTargets := result[index].Targets
			candidateTargets := candidate.Targets
			result[index].Targets = nil
			candidate.Targets = nil
			equal := reflect.DeepEqual(result[index], candidate)
			result[index].Targets = currentTargets
			candidate.Targets = candidateTargets
			if equal {
				result[index].Targets = mergeTargetNames(
					currentTargets,
					candidateTargets,
				)
				found = true
				break
			}
		}
		if !found {
			result = append(result, candidate)
		}
	}
	return analysis.OrderDiagnostics(result)
}

func mergeSuppressedDiagnostics(
	left, right []suppressions.SuppressedDiagnostic,
) []suppressions.SuppressedDiagnostic {
	result := slices.Clone(left)
	for _, candidate := range right {
		found := false
		for index := range result {
			currentTargets := result[index].Diagnostic.Targets
			candidateTargets := candidate.Diagnostic.Targets
			result[index].Diagnostic.Targets = nil
			candidate.Diagnostic.Targets = nil
			equal := reflect.DeepEqual(result[index], candidate)
			result[index].Diagnostic.Targets = currentTargets
			candidate.Diagnostic.Targets = candidateTargets
			if equal {
				result[index].Diagnostic.Targets = mergeTargetNames(
					currentTargets,
					candidateTargets,
				)
				found = true
				break
			}
		}
		if !found {
			result = append(result, candidate)
		}
	}
	return result
}

func mergePackageDiagnostics(
	left, right []analysis.PackageDiagnostic,
) []analysis.PackageDiagnostic {
	result := slices.Clone(left)
	for _, candidate := range right {
		found := false
		for index := range result {
			if result[index].PackageID == candidate.PackageID &&
				result[index].Position == candidate.Position &&
				result[index].Message == candidate.Message &&
				result[index].Kind == candidate.Kind &&
				result[index].Cause == candidate.Cause {
				result[index].Targets = mergeTargetNames(
					result[index].Targets,
					candidate.Targets,
				)
				found = true
				break
			}
		}
		if !found {
			result = append(result, candidate)
		}
	}
	return result
}

func mergeSourceProblems(
	left, right []analysis.PackageSourceProblem,
) []analysis.PackageSourceProblem {
	result := slices.Clone(left)
	for _, candidate := range right {
		found := false
		for index := range result {
			if result[index].Path == candidate.Path &&
				result[index].Digest == candidate.Digest &&
				result[index].Message == candidate.Message {
				result[index].Targets = mergeTargetNames(
					result[index].Targets,
					candidate.Targets,
				)
				found = true
				break
			}
		}
		if !found {
			result = append(result, candidate)
		}
	}
	return result
}

func mergeTargetNames(left, right []string) []string {
	result := append(slices.Clone(left), right...)
	sort.Strings(result)
	return slices.Compact(result)
}

func mergeComparableValues[T any](left, right []T) []T {
	result := slices.Clone(left)
	for _, candidate := range right {
		found := false
		for _, existing := range result {
			if reflect.DeepEqual(existing, candidate) {
				found = true
				break
			}
		}
		if !found {
			result = append(result, candidate)
		}
	}
	return result
}

func intersectComparableValues[T any](left, right []T) []T {
	result := make([]T, 0, min(len(left), len(right)))
	for _, candidate := range left {
		for _, existing := range right {
			if reflect.DeepEqual(existing, candidate) {
				result = append(result, candidate)
				break
			}
		}
	}
	return result
}
