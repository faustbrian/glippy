package rulecatalog

import (
	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/sumtype"
)

// missingSumTypeCaseRule adapts Glippy's own sum-type analyzer. Its package
// fact carries //sumtype:decl declarations across packages, and the
// dependency filter limits fact computation to packages that contain the
// directive.
func missingSumTypeCaseRule() (rules.Rule, error) {
	disabled := rules.BooleanOption(false)
	return analysis.AdaptAnalyzerFactory(
		sumtype.New,
		analysis.AnalyzerAdapterOptions{
			Metadata: rules.Metadata{
				ID: "missing-sum-type-case",
				Summary: "detects type switches that do not name every variant of a sealed sum type",
				Documentation: "Go has no closed sum type, but an interface with an unexported method can only be implemented in its own package. A //sumtype:decl comment on such a sealed interface declares its variants to be every named type in that package implementing it. This restriction rule requires a type switch on the interface to name every variant, so adding one fails each switch that does not handle it. A default clause does not count unless default-signifies-exhaustive is enabled, and then not when its only statement is a panic call. It follows alecthomas/go-check-sumtype and also reports //sumtype:decl comments on declarations that cannot be sum types.",
				DefaultSeverity: rules.SeverityWarn,
				Presets: []rules.Preset{rules.PresetRestriction},
				MinimumGoVersion: "1.25",
				Requirement: rules.RequireTypes,
				NodeInterests: []rules.NodeKind{rules.NodeFile},
				Categories: []rules.Category{
					rules.CategoryCorrectness,
					rules.CategoryMaintainability,
				},
				Options: []rules.OptionMetadata{
					{
						Name: sumtype.DefaultSignifiesExhaustiveFlag,
						Summary: "treat a type switch with a non-panicking default clause as exhaustive",
						Kind: rules.OptionBoolean,
						Default: &disabled,
					},
					{
						Name: sumtype.IncludeSharedInterfacesFlag,
						Summary: "let a case on an interface cover every variant that implements it",
						Kind: rules.OptionBoolean,
						Default: &disabled,
					},
				},
				KnownLimitations: []string{
					"A sum type declared in another package is known only through a direct import of that package, as upstream.",
					"Variants are the non-generic named types of the declaring package; interface variants are never required.",
					"Findings in generated files and packages with type errors are excluded. Declarations in generated files still count, including those of a package made only of generated files.",
				},
				Examples: []rules.Example{
					{
						Title: "Name every variant of a sealed interface",
						Incorrect: "//sumtype:decl\ntype Shape interface{ isShape() }\n\nswitch shape.(type) {\ncase Circle:\n}",
						Correct: "switch shape.(type) {\ncase Circle:\ncase Square:\n}",
					},
				},
			},
			FlagBindings: []analysis.AnalyzerFlagBinding{
				{
					Option: sumtype.DefaultSignifiesExhaustiveFlag,
					Analyzer: "sumtype",
					Flag: sumtype.DefaultSignifiesExhaustiveFlag,
				},
				{
					Option: sumtype.IncludeSharedInterfacesFlag,
					Analyzer: "sumtype",
					Flag: sumtype.IncludeSharedInterfacesFlag,
				},
			},
			ReadOnlyAudited: true,
			ExternalFactExecution: &analysis.AnalyzerExternalFactExecution{
				Identity: analysis.UnitcheckerAnalyzersIdentity,
				Analyzer: "sumtype",
				Audited: true,
			},
			DependencyFactFilter: &analysis.AnalyzerDependencyFactFilter{
				Identity: "sumtype-decl-directive-v1",
				PackageMayExport: func(
					sources []analysis.AnalyzerDependencyFactSource,
				) (bool, error) {
					for _, source := range sources {
						if sumtype.PackageMayDeclare(source.Bytes) {
							return true, nil
						}
					}
					return false, nil
				},
				Audited: true,
			},
		},
	)
}
