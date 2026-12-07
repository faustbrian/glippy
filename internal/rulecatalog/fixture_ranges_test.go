package rulecatalog_test

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

// fixtureRanges records the primary range of every diagnostic that a fixture
// in this package produces through the analysis engine, so TestMain can check
// them after every fixture ran.
var fixtureRanges = struct {
	sync.Mutex
	points map[string][]string
	checked map[string]bool
}{points: map[string][]string{}, checked: map[string]bool{}}

func recordFixtureDiagnostics(results ...analysis.Result) {
	fixtureRanges.Lock()
	defer fixtureRanges.Unlock()
	for _, result := range results {
		diagnostics := slices.Concat(
			result.Diagnostics,
			result.PreexistingDiagnostics,
			result.Baselined,
		)
		for _, suppressed := range result.Suppressed {
			diagnostics = append(diagnostics, suppressed.Diagnostic)
		}
		for _, diagnostic := range diagnostics {
			fixtureRanges.checked[diagnostic.RuleID] = true
			if diagnostic.Range.Start == diagnostic.Range.End {
				fixtureRanges.points[diagnostic.RuleID] = append(
					fixtureRanges.points[diagnostic.RuleID],
					fmt.Sprintf(
						"%s@%d",
						diagnostic.Path,
						diagnostic.Range.Start,
					),
				)
			}
		}
	}
}

// runFixturePackages runs analysis.RunPackages and records the fixture's
// diagnostic ranges.
func runFixturePackages(
	ctx context.Context,
	registry *rules.Registry,
	options analysis.RunOptions,
	loadOptions analysis.PackageLoadOptions,
) (analysis.PackageResult, error) {
	result, err := analysis.RunPackages(ctx, registry, options, loadOptions)
	recordFixtureDiagnostics(result.Files...)
	return result, err
}

// runFixtureFile runs analysis.Run and records the fixture's diagnostic
// ranges.
func runFixtureFile(
	ctx context.Context,
	file *source.File,
	registry *rules.Registry,
	options analysis.RunOptions,
) (analysis.Result, error) {
	result, err := analysis.Run(ctx, file, registry, options)
	recordFixtureDiagnostics(result)
	return result, err
}

// zeroWidthFixtureFindings lists every rule whose fixture findings have no
// span although the rule does not declare point positions intentional.
func zeroWidthFixtureFindings() ([]string, error) {
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		return nil, err
	}
	fixtureRanges.Lock()
	defer fixtureRanges.Unlock()
	problems := make([]string, 0)
	for ruleID, points := range fixtureRanges.points {
		metadata, found := registry.Metadata(ruleID)
		if found && metadata.PointPositions != "" {
			continue
		}
		slices.Sort(points)
		problems = append(
			problems,
			fmt.Sprintf(
				"%s: %d zero-width findings, first %s",
				ruleID,
				len(points),
				points[0],
			),
		)
	}
	slices.Sort(problems)
	return problems, nil
}

func TestMain(m *testing.M) {
	code := m.Run()
	if code == 0 {
		problems, err := zeroWidthFixtureFindings()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			code = 1
		} else if len(problems) > 0 {
			fmt.Fprintf(
				os.Stderr,
				"fixture findings must underline the code at fault, " +
					"or the rule must declare PointPositions:\n%s\n",
				strings.Join(problems, "\n"),
			)
			code = 1
		}
	}
	os.Exit(code)
}
