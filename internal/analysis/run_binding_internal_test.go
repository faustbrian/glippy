package analysis

import (
	"errors"
	"strings"
	"testing"

	goanalysis "golang.org/x/tools/go/analysis"

	"github.com/faustbrian/glippy/internal/policy"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestRunBindingForRunReportsBuildErrors(t *testing.T) {
	t.Parallel()

	keys := rules.StringsOption([]string{"first"})
	adapted, err := AdaptAnalyzer(
		&goanalysis.Analyzer{
			Name: "keyed",
			Doc: "reports configured keys",
			Run: func(*goanalysis.Pass) (any, error) {
				return nil, nil
			},
		},
		AnalyzerAdapterOptions{
			Metadata: rules.Metadata{
				ID: "keyed-internal",
				Summary: "reports configured keys",
				Documentation: "Reports configured keys.",
				DefaultSeverity: rules.SeverityWarn,
				Presets: []rules.Preset{rules.PresetCorrectness},
				MinimumGoVersion: "1.22",
				Requirement: rules.RequireTypes,
				NodeInterests: []rules.NodeKind{rules.NodeFile},
				Categories: []rules.Category{rules.CategoryCorrectness},
				Options: []rules.OptionMetadata{
					{
						Name: "keys",
						Summary: "keys to report",
						Kind: rules.OptionStrings,
						Default: &keys,
					},
				},
				Examples: []rules.Example{{Incorrect: "old()", Correct: "new()"}},
			},
			ReadOnlyAudited: true,
			RunBinding: &AnalyzerRunBinding{
				Options: []string{"keys"},
				Build: func(
					options rules.OptionSet,
				) (func(*goanalysis.Pass) (any, error), error) {
					if values, _ := options.Strings("keys"); len(values) == 0 {
						return nil, errors.New("keys select nothing")
					}
					return func(*goanalysis.Pass) (any, error) {
						return nil, nil
					}, nil
				},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	_, err = adapted.(*packageAnalyzerRule).forRun(rules.OptionSet{}, policy.Policy{})
	if err == nil ||
		!strings.Contains(err.Error(), `adapt go/analysis "keyed": keys select nothing`) {
		t.Fatalf("forRun() error = %v", err)
	}
}
