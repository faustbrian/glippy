package rulecatalog

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"reflect"
	"strings"

	goanalysis "golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/modernize"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rules"
)

// modernizeAlternativeFixes names the suite analyzers that offer a second
// fix on one diagnostic, so the adapter can map it. The alternative is
// unsafe because it changes behavior, which keeps it in a different safety
// class from the first fix.
var modernizeAlternativeFixes = map[string]bool{"omitzero": true}

func modernizeRule() (rules.Rule, error) {
	suite := modernize.Suite
	composite, err := modernizeComposite(suite)
	if err != nil {
		return nil, err
	}
	fixes := make([]analysis.AnalyzerFixMapping, 0, len(suite) + len(modernizeAlternativeFixes))
	names := make([]string, 0, len(suite))
	for _, analyzer := range suite {
		names = append(names, analyzer.Name)
		fixes = append(
			fixes,
			analysis.AnalyzerFixMapping{
				Message: modernizeFixMessage(analyzer.Name, 0),
				Name: "modernize-" + analyzer.Name,
				Description: "apply the upstream " +
					analyzer.Name +
					" modernization",
				Safety: rules.FixSuggestion,
			},
		)
		if modernizeAlternativeFixes[analyzer.Name] {
			fixes = append(
				fixes,
				analysis.AnalyzerFixMapping{
					Message: modernizeFixMessage(analyzer.Name, 1),
					Name: "modernize-" + analyzer.Name + "-alternative",
					Description: "replace omitempty with omitzero, which changes JSON encoding of zero struct values",
					Safety: rules.FixUnsafe,
				},
			)
		}
	}
	return adaptStandardAnalyzerWithDependencyFactFilter(
		composite,
		rules.Metadata{
			ID: "modernize",
			Summary: "suggests modern Go forms that the source Go version allows",
			Documentation: "Newer Go releases add simpler forms for common code: range over an integer, sync.WaitGroup.Go, errors.AsType, slices.Sort, min and max, new(expr), any, strings.Cut, maps and slices helpers, and the removal of // +build lines and per-iteration loop variable copies. Glippy adapts the upstream golang.org/x/tools modernize suite as one migration rule. Each upstream analyzer reports only forms that the file's Go version supports, and its name is the diagnostic's message key: " +
				strings.Join(names, ", ") +
				".",
			DefaultSeverity: rules.SeverityWarn,
			Presets: []rules.Preset{rules.PresetMigration},
			MinimumGoVersion: "1.25",
			Requirement: rules.RequireTypes,
			NodeInterests: []rules.NodeKind{rules.NodeFile},
			Categories: []rules.Category{rules.CategoryMigration, rules.CategoryStyle},
			KnownLimitations: []string{
				"The rule runs the upstream modernize suite pinned by Glippy's golang.org/x/tools version, which leaves out bloop, fmtappendf, appendclipped, and slicesdelete because they can change behavior or results.",
				"Each fix is the upstream suggested edit, offered as a suggestion; the omitzero alternative that replaces omitempty with omitzero changes JSON encoding and is offered as an unsafe fix.",
				"A fix whose edits reach another file, such as an atomictypes change whose uses sit in other files, is dropped and the diagnostic is kept; a diagnostic with more fixes than the adapter declares keeps only the declared ones.",
				"Dependency packages run the suite only when their source may declare a new-like function, the one shape whose facts the newexpr analyzer exports.",
			},
			Examples: []rules.Example{
				{
					Title: "Range over an integer",
					Incorrect: "for i := 0; i < n; i++ {\n\tuse(i)\n}",
					Correct: "for i := range n {\n\tuse(i)\n}",
				},
			},
		},
		fixes,
		&analysis.AnalyzerDependencyFactFilter{
			Identity: "modernize-newexpr-shape-v1",
			PackageMayExport: func(
				sources []analysis.AnalyzerDependencyFactSource,
			) (bool, error) {
				for _, source := range sources {
					if modernizeMayDeclareNewLike(source) {
						return true, nil
					}
				}
				return false, nil
			},
			Audited: true,
		},
	)
}

// modernizeMayDeclareNewLike over-approximates the newexpr analyzer's fact
// condition from syntax alone: a function with one parameter, one result,
// and a body that is exactly return &x. A file that does not parse may
// declare one, so it counts.
func modernizeMayDeclareNewLike(source analysis.AnalyzerDependencyFactSource) bool {
	if !bytes.Contains(source.Bytes, []byte("&")) ||
		!bytes.Contains(source.Bytes, []byte("return")) {
		return false
	}
	file, err := parser.ParseFile(
		token.NewFileSet(),
		source.Path,
		source.Bytes,
		parser.SkipObjectResolution,
	)
	if err != nil {
		return true
	}
	for _, declaration := range file.Decls {
		function, _ := declaration.(*ast.FuncDecl)
		if function == nil || function.Body == nil || len(function.Body.List) != 1 {
			continue
		}
		statement, _ := function.Body.List[0].(*ast.ReturnStmt)
		if statement == nil || len(statement.Results) != 1 {
			continue
		}
		unary, _ := statement.Results[0].(*ast.UnaryExpr)
		if unary == nil || unary.Op != token.AND {
			continue
		}
		if _, identifier := unary.X.(*ast.Ident); identifier {
			return true
		}
	}
	return false
}

func modernizeEditsStayIn(
	pass *goanalysis.Pass,
	home *token.File,
	fix goanalysis.SuggestedFix,
) bool {
	for _, edit := range fix.TextEdits {
		if pass.Fset.File(edit.Pos) != home {
			return false
		}
	}
	return true
}

func modernizeFixMessage(analyzer string, index int) string {
	return fmt.Sprintf("modernize:%s:%d", analyzer, index)
}

// modernizeComposite builds one analyzer that runs every suite analyzer on
// the same pass. Each diagnostic carries its analyzer's name as the
// category, and each suggested fix gets a stable message the adapter maps,
// because upstream fix messages embed identifiers.
func modernizeComposite(suite []*goanalysis.Analyzer) (*goanalysis.Analyzer, error) {
	requires := make([]*goanalysis.Analyzer, 0)
	seenRequirement := make(map[*goanalysis.Analyzer]bool)
	factTypes := make([]goanalysis.Fact, 0)
	seenFact := make(map[reflect.Type]bool)
	for _, analyzer := range suite {
		if analyzer.ResultType != nil {
			return nil, fmt.Errorf(
				"modernize analyzer %s returns a result",
				analyzer.Name,
			)
		}
		for _, required := range analyzer.Requires {
			if !seenRequirement[required] {
				seenRequirement[required] = true
				requires = append(requires, required)
			}
		}
		for _, fact := range analyzer.FactTypes {
			if type_ := reflect.TypeOf(fact); !seenFact[type_] {
				seenFact[type_] = true
				factTypes = append(factTypes, fact)
			}
		}
	}
	return &goanalysis.Analyzer{
		Name: "modernize",
		Doc: "run the golang.org/x/tools modernize suite",
		URL: "https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize",
		Requires: requires,
		FactTypes: factTypes,
		Run: func(pass *goanalysis.Pass) (any, error) {
			for _, analyzer := range suite {
				subpass := *pass
				subpass.Analyzer = analyzer
				name := analyzer.Name
				declared := 1
				if modernizeAlternativeFixes[name] {
					declared = 2
				}
				url := analyzer.URL
				subpass.Report = func(diagnostic goanalysis.Diagnostic) {
					diagnostic.Category = name
					if diagnostic.URL == "" {
						diagnostic.URL = url
					}
					home := pass.Fset.File(diagnostic.Pos)
					fixes := make(
						[]goanalysis.SuggestedFix,
						0,
						len(diagnostic.SuggestedFixes),
					)
					for index, fix := range diagnostic.SuggestedFixes {
						if index >= declared {
							break
						}
						if !modernizeEditsStayIn(pass, home, fix) {
							// Native fixes edit one file; keep the
							// diagnostic without this fix.
							continue
						}
						fix.Message = modernizeFixMessage(name, index)
						fixes = append(fixes, fix)
					}
					diagnostic.SuggestedFixes = fixes
					pass.Report(diagnostic)
				}
				if _, err := analyzer.Run(&subpass); err != nil {
					return nil, fmt.Errorf("modernize %s: %w", name, err)
				}
			}
			return nil, nil
		},
	}, nil
}
