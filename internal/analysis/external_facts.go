package analysis

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	goanalysis "golang.org/x/tools/go/analysis"

	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

// AnalyzerExternalFactExecution declares one audited exact external execution
// mode for a fact-bearing analyzer.
type AnalyzerExternalFactExecution struct {
	Identity string
	Analyzer string
	Audited bool
}

// PackageFactAnalyzerRequest describes one exact external execution of one or
// more analyzers.
type PackageFactAnalyzerRequest struct {
	Identity string
	Analyzers []PackageFactAnalyzerSelection
	PackageErrors bool
	LoadOptions PackageLoadOptions
	Sources PackageSourceSet
}

// PackageFactAnalyzerSelection is one rule an external execution runs, with
// the analyzer name its diagnostics carry and the resolved rule options the
// external process must rebuild it from.
type PackageFactAnalyzerSelection struct {
	Rule string `json:"rule"`
	Analyzer string `json:"analyzer"`
	Options rules.OptionSet `json:"options"`
}

// PackageFactAnalyzerSuggestedFix is one external analyzer suggestion.
type PackageFactAnalyzerSuggestedFix struct {
	Message string
	Edits []PackageFactAnalyzerEdit
}

// PackageFactAnalyzerEdit is one exact source edit from an external analyzer.
type PackageFactAnalyzerEdit struct {
	Path string
	Range source.Range
	NewText string
}

// PackageFactAnalyzerDiagnostic is one external analyzer diagnostic over an
// exact retained source version.
type PackageFactAnalyzerDiagnostic struct {
	Analyzer string
	Category string
	URL string
	Path string
	Range source.Range
	Message string
	SuggestedFixes []PackageFactAnalyzerSuggestedFix
	Related []PackageFactAnalyzerRelated
}

// PackageFactAnalyzerRelated is one related location in the diagnostic's file.
type PackageFactAnalyzerRelated struct {
	Range source.Range
	Message string
}

// PackageFactAnalyzerRunner executes one audited fact-bearing analyzer without
// retaining its complete dependency type graph in the Glippy process.
type PackageFactAnalyzerRunner interface {
	RunPackageFactAnalyzer(
		context.Context,
		PackageFactAnalyzerRequest,
	) ([]PackageFactAnalyzerDiagnostic, error)
}

type packageFactAnalyzerRunnerContextKey struct{}

// WithPackageFactAnalyzerRunner installs one run-owned external analyzer
// boundary. A nil runner leaves the existing in-process adapter active.
func WithPackageFactAnalyzerRunner(
	ctx context.Context,
	runner PackageFactAnalyzerRunner,
) context.Context {
	if ctx == nil {
		panic("package fact analyzer runner requires a context")
	}
	if runner == nil {
		return ctx
	}
	return context.WithValue(ctx, packageFactAnalyzerRunnerContextKey{}, runner)
}

func packageFactAnalyzerRunnerFromContext(ctx context.Context) PackageFactAnalyzerRunner {
	if ctx == nil {
		return nil
	}
	runner, _ := ctx.Value(packageFactAnalyzerRunnerContextKey{}).(PackageFactAnalyzerRunner)
	return runner
}

// runExternalFactAnalyzers runs every external analyzer in one execution and
// maps each rule's diagnostics to retained sources.
func runExternalFactAnalyzers(
	ctx context.Context,
	runner PackageFactAnalyzerRunner,
	active []activePackageAnalyzer,
	retainedSources PackageSourceSet,
	loadOptions PackageLoadOptions,
	packageErrors bool,
) ([]rules.Diagnostic, error) {
	// A load with no source files, such as a module without Go packages,
	// leaves go vet nothing to vet, and it then fails instead of reporting
	// nothing. No diagnostic could map to a retained source anyway.
	if len(retainedSources.Paths()) == 0 {
		return []rules.Diagnostic{}, nil
	}
	identities := make([]string, 0, 1)
	byIdentity := make(map[string][]activePackageAnalyzer)
	for _, analyzer := range active {
		identity := analyzer.rule.externalFactExecution.Identity
		if _, found := byIdentity[identity]; !found {
			identities = append(identities, identity)
		}
		byIdentity[identity] = append(byIdentity[identity], analyzer)
	}
	diagnostics := make([]rules.Diagnostic, 0)
	for _, identity := range identities {
		produced, err := runExternalFactExecution(
			ctx,
			runner,
			identity,
			byIdentity[identity],
			retainedSources,
			loadOptions,
			packageErrors,
		)
		if err != nil {
			return nil, err
		}
		diagnostics = append(diagnostics, produced...)
	}
	return diagnostics, nil
}

// runExternalFactExecution runs the analyzers that share one external
// execution identity in a single request.
func runExternalFactExecution(
	ctx context.Context,
	runner PackageFactAnalyzerRunner,
	identity string,
	active []activePackageAnalyzer,
	retainedSources PackageSourceSet,
	loadOptions PackageLoadOptions,
	packageErrors bool,
) ([]rules.Diagnostic, error) {
	selections := make([]PackageFactAnalyzerSelection, len(active))
	byAnalyzer := make(map[string]activePackageAnalyzer, len(active))
	for index, analyzer := range active {
		execution := analyzer.rule.externalFactExecution
		if _, duplicate := byAnalyzer[execution.Analyzer]; duplicate {
			return nil, fmt.Errorf(
				"%s: external analyzer name %q is not unique",
				analyzer.metadata.ID,
				execution.Analyzer,
			)
		}
		byAnalyzer[execution.Analyzer] = analyzer
		selections[index] = PackageFactAnalyzerSelection{
			Rule: analyzer.metadata.ID,
			Analyzer: execution.Analyzer,
			Options: analyzer.options,
		}
	}
	upstream, err := runner.RunPackageFactAnalyzer(
		ctx,
		PackageFactAnalyzerRequest{
			Identity: identity,
			Analyzers: selections,
			PackageErrors: packageErrors,
			LoadOptions: clonePackageLoadOptions(loadOptions),
			Sources: retainedSources,
		},
	)
	if err != nil {
		return nil, err
	}
	byRule := make(map[string][]PackageFactAnalyzerDiagnostic, len(active))
	for index, diagnostic := range upstream {
		analyzer, found := byAnalyzer[diagnostic.Analyzer]
		if !found {
			return nil, fmt.Errorf(
				"external diagnostic %d belongs to unselected analyzer %q",
				index,
				diagnostic.Analyzer,
			)
		}
		byRule[analyzer.metadata.ID] = append(byRule[analyzer.metadata.ID], diagnostic)
	}
	diagnostics := make([]rules.Diagnostic, 0, len(upstream))
	for _, analyzer := range active {
		mapped, err := analyzer.rule.mapExternalDiagnostics(
			byRule[analyzer.metadata.ID],
			retainedSources,
			analyzer.metadata,
			analyzer.severity,
		)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", analyzer.metadata.ID, err)
		}
		diagnostics = append(diagnostics, mapped...)
	}
	return diagnostics, nil
}

// mapExternalDiagnostics maps one rule's external diagnostics to retained
// sources the way the in-process adapter maps its own.
func (r *packageAnalyzerRule) mapExternalDiagnostics(
	upstream []PackageFactAnalyzerDiagnostic,
	retainedSources PackageSourceSet,
	metadata rules.Metadata,
	severity rules.Severity,
) ([]rules.Diagnostic, error) {
	diagnostics := make([]rules.Diagnostic, 0, len(upstream))
	syntaxes := pointSyntaxes{}
	for index, diagnostic := range upstream {
		if diagnostic.Analyzer != r.externalFactExecution.Analyzer {
			return nil, fmt.Errorf(
				"external diagnostic %d belongs to analyzer %q; want %q",
				index,
				diagnostic.Analyzer,
				r.externalFactExecution.Analyzer,
			)
		}
		path := filepath.Clean(diagnostic.Path)
		if path == "" || !filepath.IsAbs(path) || path != diagnostic.Path {
			return nil, fmt.Errorf(
				"external diagnostic %d has invalid source path %q",
				index,
				diagnostic.Path,
			)
		}
		file, found := retainedSources.Lookup(path)
		if !found {
			continue
		}
		if strings.TrimSpace(diagnostic.Message) == "" {
			return nil, fmt.Errorf("external diagnostic %d has an empty message", index)
		}
		if _, valid := file.Slice(diagnostic.Range); !valid {
			return nil, fmt.Errorf(
				"external diagnostic %d maps to an invalid physical range",
				index,
			)
		}
		if file.Metadata().Generated && !metadata.RunOnGenerated {
			continue
		}
		var widened bool
		diagnostic.Range, widened = syntaxes.widen(file, diagnostic.Range)
		fixes := make([]rules.Fix, len(diagnostic.SuggestedFixes))
		for fixIndex, suggested := range diagnostic.SuggestedFixes {
			mapped, found := r.fixes[suggested.Message]
			if !found {
				return nil, fmt.Errorf(
					"undeclared suggested fix %q",
					suggested.Message,
				)
			}
			edits := make([]rules.Edit, len(suggested.Edits))
			for editIndex, edit := range suggested.Edits {
				if filepath.Clean(edit.Path) != path {
					return nil, fmt.Errorf(
						"suggested fix %q edit %d belongs to another source file",
						suggested.Message,
						editIndex,
					)
				}
				if _, valid := file.Slice(edit.Range); !valid {
					return nil, fmt.Errorf(
						"suggested fix %q edit %d maps to an invalid physical range",
						suggested.Message,
						editIndex,
					)
				}
				edits[editIndex] = rules.Edit{
					Range: edit.Range,
					NewText: edit.NewText,
				}
			}
			fixes[fixIndex] = rules.Fix{
				Name: mapped.name,
				Safety: mapped.safety,
				Edits: edits,
				RequiredImports: slices.Clone(mapped.requiredImports),
			}
		}
		help, err := analyzerDiagnosticURL(
			&r.analyzer,
			goanalysis.Diagnostic{Category: diagnostic.Category, URL: diagnostic.URL},
		)
		if err != nil {
			return nil, err
		}
		messageKey := diagnostic.Category
		if messageKey == "" {
			messageKey = diagnostic.Analyzer
		}
		related := make([]rules.Related, len(diagnostic.Related))
		for relatedIndex, item := range diagnostic.Related {
			related[relatedIndex] = rules.Related{
				Range: item.Range,
				Message: item.Message,
			}
		}
		mapped, err := diagnosticForFinding(
			file,
			metadata,
			severity,
			rules.Finding{
				MessageKey: messageKey,
				Message: diagnostic.Message,
				Range: diagnostic.Range,
				Related: related,
				Help: help,
				Fixes: fixes,
				WidenedFromPoint: widened,
			},
		)
		if err != nil {
			return nil, err
		}
		diagnostics = append(diagnostics, mapped)
	}
	return OrderDiagnostics(diagnostics), nil
}
