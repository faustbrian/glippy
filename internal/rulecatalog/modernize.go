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

const (
	modernizeAnalyzersOption = "analyzers"
	modernizeExcludeOption = "exclude-analyzers"
)

func modernizeRule() (rules.Rule, error) {
	suite := modernize.Suite
	composite, err := modernizeComposite(suite)
	if err != nil {
		return nil, err
	}
	fixes := make([]analysis.AnalyzerFixMapping, 0, len(suite))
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
		for index, alternative := range modernizeAlternativeFixes[analyzer.Name] {
			fixes = append(
				fixes,
				analysis.AnalyzerFixMapping{
					Message: modernizeFixMessage(analyzer.Name, index + 1),
					Name: "modernize-" +
						analyzer.Name +
						"-" +
						alternative.suffix,
					Description: alternative.description,
					Safety: alternative.safety,
				},
			)
		}
	}
	every := rules.StringsOption(names)
	none := rules.StringsOption([]string{})
	return analysis.AdaptAnalyzer(
		composite,
		analysis.AnalyzerAdapterOptions{
			Metadata: rules.Metadata{
				ID: "modernize",
				Summary: "suggests modern Go forms that the source Go version allows",
				Documentation: "Newer Go releases add simpler forms for common code: range over an integer, sync.WaitGroup.Go, errors.AsType, slices.Sort, min and max, new(expr), any, strings.Cut, maps and slices helpers, and the removal of // +build lines and per-iteration loop variable copies. Glippy adapts the upstream golang.org/x/tools modernize suite as one migration rule. Each upstream analyzer reports only forms that the file's Go version supports, and its name is the diagnostic's message key: " +
					strings.Join(names, ", ") +
					". The analyzers option lists the analyzers to run and exclude-analyzers lists analyzers to leave out of that list, so analyzers = [\"omitzero\"] under [lint.rule-options.\"modernize\"] runs omitzero alone. Both accept only the analyzer names above, each at most once, and configuration whose selection leaves no analyzer to run is rejected.",
				DefaultSeverity: rules.SeverityWarn,
				Presets: []rules.Preset{rules.PresetMigration},
				MinimumGoVersion: "1.25",
				Requirement: rules.RequireTypes,
				NodeInterests: []rules.NodeKind{rules.NodeFile},
				Categories: []rules.Category{
					rules.CategoryMigration,
					rules.CategoryStyle,
				},
				Options: []rules.OptionMetadata{
					{
						Name: modernizeAnalyzersOption,
						Summary: "suite analyzers to run, by name; the default is every analyzer",
						Kind: rules.OptionStrings,
						Default: &every,
						Choices: names,
					},
					{
						Name: modernizeExcludeOption,
						Summary: "suite analyzers to leave out of the analyzers list",
						Kind: rules.OptionStrings,
						Default: &none,
						Choices: names,
					},
				},
				KnownLimitations: []string{
					"The rule runs the upstream modernize suite pinned by Glippy's golang.org/x/tools version, which leaves out bloop, fmtappendf, appendclipped, and slicesdelete because they can change behavior or results.",
					"Each fix is the upstream suggested edit, and every upstream alternative fix is offered too. omitzero offers modernize-omitzero, a suggestion that removes omitempty, and modernize-omitzero-replace, an unsafe fix that switches the tag to omitzero and changes JSON encoding. --fix-suggestions alone applies the first and --fix-unsafe alone the second; with both flags the two fixes are ambiguous and a batch run applies neither. An editor offers each fix that its enabled fix classes allow.",
					"A fix whose edits reach another file, such as an atomictypes change whose uses sit in other files, is dropped and the diagnostic is kept.",
					"An atomictypes fix for a package-level variable or struct field is dropped, because files excluded by build constraints or the package's in-package test files are outside the pass and may use the variable in ways the conversion breaks; the diagnostic is kept.",
					"Upstream fixes add imports with their own text edits, so two fixes in one file that each add an import insert at the same offset and conflict, so neither applies until one is applied by hand.",
					"Dependency packages run the suite only when their source may declare a new-like function, the one shape whose facts the newexpr analyzer exports.",
					"An analyzer left out by the analyzers or exclude-analyzers option still runs when it exports facts, as newexpr does, so dependency facts do not depend on the selection; only its findings are dropped.",
				},
				Examples: []rules.Example{
					{
						Title: "Range over an integer",
						Incorrect: "for i := 0; i < n; i++ {\n\tuse(i)\n}",
						Correct: "for i := range n {\n\tuse(i)\n}",
					},
				},
			},
			SuggestedFixes: fixes,
			ReadOnlyAudited: true,
			DependencyFactFilter: &analysis.AnalyzerDependencyFactFilter{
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
			RunBinding: &analysis.AnalyzerRunBinding{
				Options: []string{modernizeAnalyzersOption, modernizeExcludeOption},
				Build: func(
					options rules.OptionSet,
				) (func(*goanalysis.Pass) (any, error), error) {
					return modernizeSelectedRun(suite, options)
				},
			},
		},
	)
}

// modernizeSelectedRun builds the composite's Run for the analyzers that the
// analyzers option names and exclude-analyzers does not.
func modernizeSelectedRun(
	suite []*goanalysis.Analyzer,
	options rules.OptionSet,
) (func(*goanalysis.Pass) (any, error), error) {
	analyzers, _ := options.Strings(modernizeAnalyzersOption)
	excluded, _ := options.Strings(modernizeExcludeOption)
	selected := make(map[string]bool, len(analyzers))
	for _, name := range analyzers {
		selected[name] = true
	}
	for _, name := range excluded {
		delete(selected, name)
	}
	if len(selected) == 0 {
		return nil, fmt.Errorf(
			"modernize %s and %s leave no analyzer to run",
			modernizeAnalyzersOption,
			modernizeExcludeOption,
		)
	}
	return modernizeRun(suite, selected), nil
}

// modernizeLocalVariable reports whether the variable declared at the
// position lives in a function scope, as upstream's isLocal decides it.
func modernizeLocalVariable(pass *goanalysis.Pass, position token.Pos) bool {
	for identifier, object := range pass.TypesInfo.Defs {
		if identifier.Pos() != position || object == nil {
			continue
		}
		depth := 0
		for scope := object.Parent(); scope != nil; scope = scope.Parent() {
			depth++
		}
		return depth >= 4
	}
	return false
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

// modernizeAlternative declares an upstream fix after a diagnostic's first,
// in upstream order. Every alternative an upstream analyzer offers must be
// declared here; an undeclared one fails the run.
type modernizeAlternative struct {
	suffix string
	description string
	safety rules.FixSafety
}

// modernizeAlternativeFixes holds the pinned suite's alternative fixes.
// omitzero's second fix switches the tag to omitzero, which upstream marks
// as a behavior change: encoding/json then omits zero values it used to
// encode, so the fix is unsafe.
var modernizeAlternativeFixes = map[string][]modernizeAlternative{
	"omitzero": {
		{
			suffix: "replace",
			description: "replace omitempty with omitzero, which changes JSON encoding by omitting zero values",
			safety: rules.FixUnsafe,
		},
	},
}

func modernizeFixMessage(analyzer string, index int) string {
	return fmt.Sprintf("modernize:%s:%d", analyzer, index)
}

// modernizeComposite builds one analyzer that runs every suite analyzer on
// the same pass; the rule's run binding narrows it to the configured
// selection.
func modernizeComposite(suite []*goanalysis.Analyzer) (*goanalysis.Analyzer, error) {
	every := make(map[string]bool, len(suite))
	requires := make([]*goanalysis.Analyzer, 0)
	seenRequirement := make(map[*goanalysis.Analyzer]bool)
	factTypes := make([]goanalysis.Fact, 0)
	seenFact := make(map[reflect.Type]bool)
	for _, analyzer := range suite {
		every[analyzer.Name] = true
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
		Run: modernizeRun(suite, every),
	}, nil
}

// modernizeRun runs every selected suite analyzer on the same pass. Each
// diagnostic carries its analyzer's name as the category, and each
// suggested fix, in upstream order, gets a stable message from its analyzer
// and upstream index that the adapter maps, because upstream fix messages
// embed identifiers. An analyzer that is not selected still runs
// when it exports facts, so the facts never depend on the selection, but its
// diagnostics are dropped.
func modernizeRun(
	suite []*goanalysis.Analyzer,
	selected map[string]bool,
) func(*goanalysis.Pass) (any, error) {
	return func(pass *goanalysis.Pass) (any, error) {
		for _, analyzer := range suite {
			reports := selected[analyzer.Name]
			if !reports && len(analyzer.FactTypes) == 0 {
				continue
			}
			subpass := *pass
			subpass.Analyzer = analyzer
			name := analyzer.Name
			url := analyzer.URL
			subpass.Report = func(diagnostic goanalysis.Diagnostic) {
				if !reports {
					return
				}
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
				if name == "atomictypes" &&
					!modernizeLocalVariable(pass, diagnostic.Pos) {
					// Upstream skips non-local variables when the package
					// has ignored files. The pass sees neither those nor
					// the package's in-package test files, either of which
					// may use the variable in a way the conversion breaks,
					// so the conversion is never offered for package state.
					diagnostic.SuggestedFixes = nil
				}
				for index, fix := range diagnostic.SuggestedFixes {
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
	}
}
