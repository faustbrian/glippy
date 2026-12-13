package rulecatalog

import (
	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rules"
)

func missingEnumSwitchCaseRule() (rules.Rule, error) {
	return adaptEnumRule(rules.NewMissingEnumSwitchCaseRule())
}

func missingEnumMapKeyRule() (rules.Rule, error) {
	return adaptEnumRule(rules.NewMissingEnumMapKeyRule())
}

// adaptEnumRule runs an enum rule through the typed adapter. Its package
// fact carries //exhaustive:ignore declarations across packages, and the
// dependency filter limits fact computation to packages that contain the
// directive.
func adaptEnumRule(rule rules.EnumRule) (rules.Rule, error) {
	return analysis.AdaptAnalyzer(
		rule.Analyzer,
		analysis.AnalyzerAdapterOptions{
			Metadata: rule.Metadata,
			ReadOnlyAudited: true,
			DependencyFactFilter: &analysis.AnalyzerDependencyFactFilter{
				Identity: "exhaustive-ignore-directive-v1",
				PackageMayExport: func(
					sources []analysis.AnalyzerDependencyFactSource,
				) (bool, error) {
					for _, source := range sources {
						if rules.EnumSourceMayExport(source.Bytes) {
							return true, nil
						}
					}
					return false, nil
				},
				Audited: true,
			},
			RunBinding: &analysis.AnalyzerRunBinding{
				Options: rule.Options,
				Build: rule.Run,
			},
		},
	)
}
