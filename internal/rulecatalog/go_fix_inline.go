package rulecatalog

import (
	"go/token"
	"regexp"
	"flag"

	goanalysis "golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inline"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rules"
)

const goFixInlineFixMessage = "go-fix-inline"

func goFixInlineRule() (rules.Rule, error) {
	return analysis.AdaptAnalyzer(
		goFixInlineAnalyzer(),
		analysis.AnalyzerAdapterOptions{
			Metadata: rules.Metadata{
				ID: "go-fix-inline",
				Summary: "suggests inlining calls, constants and aliases marked //go:fix inline",
				Documentation: "A //go:fix inline directive on a function, constant or type alias asks callers to replace each use with its body or value, usually because the symbol is deprecated in favor of the one it forwards to. Glippy adapts the upstream golang.org/x/tools inline analyzer as a migration rule: it reports each use of a marked symbol, in the current package or any dependency, and offers the inlining as a suggested fix. golangci-lint's govet runs the same analyzer.",
				DefaultSeverity: rules.SeverityWarn,
				Presets: []rules.Preset{rules.PresetMigration},
				MinimumGoVersion: "1.25",
				Requirement: rules.RequireTypes,
				NodeInterests: []rules.NodeKind{rules.NodeFile},
				Categories: []rules.Category{rules.CategoryMigration},
				KnownLimitations: []string{
					"The rule runs the upstream inline analyzer pinned by Glippy's golang.org/x/tools version, with its default of refusing inlinings that need a var declaration for the arguments.",
					"A fix whose edits reach another file is dropped and the diagnostic is kept, because Glippy fixes edit one file.",
					"Dependency packages run the analyzer only when their source contains //go:fix inline, the directive whose facts it exports.",
					"A use inside the marked symbol's own test function is not reported, as upstream, nor is any use in x_test.go of a symbol declared in x.go.",
					"When two fixes in one file each add an import at the same offset, their edits can conflict, and applying both at once may fail.",
				},
				Examples: []rules.Example{
					{
						Title: "Inline a forwarding function",
						Incorrect: "//go:fix inline\nfunc Old(x int) int { return New(x) }\n\n_ = Old(1)",
						Correct: "//go:fix inline\nfunc Old(x int) int { return New(x) }\n\n_ = New(1)",
					},
				},
			},
			SuggestedFixes: []analysis.AnalyzerFixMapping{
				{
					Message: goFixInlineFixMessage,
					Name: "go-fix-inline",
					Description: "inline the use marked //go:fix inline",
					Safety: rules.FixSuggestion,
				},
			},
			ReadOnlyAudited: true,
			ExternalFactExecution: &analysis.AnalyzerExternalFactExecution{
				Identity: analysis.UnitcheckerAnalyzersIdentity,
				Analyzer: "inline",
				Audited: true,
			},
			DependencyFactFilter: &analysis.AnalyzerDependencyFactFilter{
				Identity: "go-fix-inline-directive-v1",
				PackageMayExport: sourcesMarkGoFixInline,
				Audited: true,
			},
		},
	)
}

// goFixInlineAnalyzer runs the upstream inline analyzer with a stable
// category and fix message, because upstream messages embed identifiers, and
// keeps only a first fix whose edits stay in the diagnostic's file.
func goFixInlineAnalyzer() *goanalysis.Analyzer {
	wrapped := *inline.Analyzer
	// The upstream flags stay at their defaults: inlinings that need a var
	// declaration are refused, and edits are computed eagerly. Dropping the
	// flag set keeps the analyzer free of shared flag state.
	wrapped.Flags = flag.FlagSet{}
	wrapped.Run = func(pass *goanalysis.Pass) (any, error) {
		subpass := *pass
		subpass.Report = func(diagnostic goanalysis.Diagnostic) {
			diagnostic.Category = "go-fix-inline"
			if diagnostic.URL == "" {
				diagnostic.URL = inline.Analyzer.URL
			}
			diagnostic.SuggestedFixes = goFixInlineFixes(
				pass,
				pass.Fset.File(diagnostic.Pos),
				diagnostic.SuggestedFixes,
			)
			pass.Report(diagnostic)
		}
		return inline.Analyzer.Run(&subpass)
	}
	return &wrapped
}

// goFixInlineDirective matches the directive with any run of spaces or tabs
// between its words, as directive parsing accepts.
var goFixInlineDirective = regexp.MustCompile(`//go:fix[ \t]+inline`)

// sourcesMarkGoFixInline reports whether a package's sources contain a
// //go:fix inline directive, the only way it can export inline facts.
func sourcesMarkGoFixInline(sources []analysis.AnalyzerDependencyFactSource) (bool, error) {
	for _, source := range sources {
		if goFixInlineDirective.Match(source.Bytes) {
			return true, nil
		}
	}
	return false, nil
}

// goFixInlineFixes keeps the first upstream fix, with the stable message,
// when all its edits stay in the diagnostic's file.
func goFixInlineFixes(
	pass *goanalysis.Pass,
	home *token.File,
	fixes []goanalysis.SuggestedFix,
) []goanalysis.SuggestedFix {
	if len(fixes) == 0 || !modernizeEditsStayIn(pass, home, fixes[0]) {
		return nil
	}
	fix := fixes[0]
	fix.Message = goFixInlineFixMessage
	return []goanalysis.SuggestedFix{fix}
}
