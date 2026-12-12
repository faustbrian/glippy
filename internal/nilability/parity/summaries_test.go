package parity

import (
	"encoding/csv"
	"context"
	"flag"
	"fmt"
	"go/types"
	"math/bits"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/nilability"
	"github.com/faustbrian/glippy/internal/rules"
)

var updateSummaries = flag.Bool(
	"update-summaries",
	false,
	"rewrite testdata/summaries.txt from the current engine",
)

const summariesFile = "testdata/summaries.csv"

// summaryRule records the solved summary of every function it visits.
type summaryRule struct {
	mu *sync.Mutex
	lines map[string]string
}

func (summaryRule) Metadata() rules.Metadata {
	return rules.Metadata{
		ID: "nilability-summaries",
		Summary: "records nilability summaries",
		Documentation: "Records the solved nilability summary of each function.",
		DefaultSeverity: rules.SeverityWarn,
		Presets: []rules.Preset{rules.PresetNursery},
		MinimumGoVersion: "1.22",
		Requirement: rules.RequireSSA,
		RequiresEffectFacts: true,
		RequiresNilabilityFacts: true,
		Categories: []rules.Category{rules.CategoryCorrectness},
		Examples: []rules.Example{{Incorrect: "bad()", Correct: "good()"}},
	}
}

func (r summaryRule) RunSSA(ctx *rules.SSAContext) ([]rules.Finding, error) {
	object, isFunc := ctx.Function().Object().(*types.Func)
	if !isFunc || object == nil {
		return nil, nil
	}
	summary, found := ctx.NilabilitySummary(object)
	if !found {
		return nil, nil
	}
	results := make([]string, len(summary.Results))
	for index, result := range summary.Results {
		results[index] = renderResult(result)
	}
	r.mu.Lock()
	r.lines[object.FullName()] = strings.Join(results, " ")
	r.mu.Unlock()
	return nil, nil
}

// fixtureSummaries returns one line per function of the fixtures: its
// name and each result's state, guards and reason.
func fixtureSummaries(t *testing.T) map[string]string {
	t.Helper()
	gopath, err := filepath.Abs(filepath.Dir(fixtureRoot))
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(gopath, "src")
	var patterns []string
	for _, directory := range fixtureDirectories(t) {
		patterns = append(patterns, directory + "/...")
	}
	loaded, err := analysis.LoadPackages(
		context.Background(),
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: patterns,
			Requirement: rules.RequireSSA,
			LoadEffectFacts: true,
			LoadNilabilityFacts: true,
			ModuleMode: analysis.ModuleGOPATH,
			Env: append(os.Environ(), "GOPATH=" + gopath, "GOFLAGS="),
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	rule := summaryRule{mu: &sync.Mutex{}, lines: map[string]string{}}
	registry, err := rules.NewRegistry(rule)
	if err != nil {
		t.Fatal(err)
	}
	selection, err := registry.ResolveOptions(
		rules.ResolveOptions{Presets: []rules.Preset{rules.PresetNursery}},
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := analysis.RunSSA(context.Background(), loaded, registry, selection);
		err != nil {
		t.Fatal(err)
	}
	return rule.lines
}

// TestSummariesOnlyExtend pins the solved summaries of every fixture
// function. A summary may differ from the recorded one only by turning a
// may-nil result into a nil-with-error one, which guard sets and their
// polarities add; any other change is a regression of today's summaries.
func TestSummariesOnlyExtend(t *testing.T) {
	current := fixtureSummaries(t)
	if *updateSummaries {
		names := slices.Sorted(
			func(yield func(string) bool) {
				for name := range current {
					if !yield(name) {
						return
					}
				}
			},
		)
		var builder strings.Builder
		writer := csv.NewWriter(&builder)
		for _, name := range names {
			if err := writer.Write([]string{name, current[name]}); err != nil {
				t.Fatal(err)
			}
		}
		writer.Flush()
		if err := writer.Error(); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(summariesFile, []byte(builder.String()), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	file, err := os.Open(summariesFile)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	records, err := csv.NewReader(file).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	for _, record := range records {
		name, before := record[0], record[1]
		after, found := current[name]
		if !found {
			t.Errorf("%s has no summary now", name)
			continue
		}
		if !extends(before, after) &&
			fixedFalsePositives[name] != [2]string{before, after} {
			t.Errorf("%s summary changed from %q to %q", name, before, after)
		}
	}
}

// fixedFalsePositives holds summaries that changed from a nil the function
// never returns to what it does return, each with the exact change.
var fixedFalsePositives = map[string][2]string{
	// v is returned only where ok1 is true, so v is the first read, which
	// ok1 checks, or the second, which the function returned past when ok2
	// was false; without either read ok1 is false and it returns new(int).
	// NilAway expects no report at its caller (contracts.go:655), and
	// correlating the merge's edges with the checked ok1 shows it
	// (DEVELOP-7022).
	"go.uber.org/contracts.testCheckOnlyInRightThenLeftSeries": {
		"may-nil/-/returns-map-miss",
		"unknown/-/none",
	},
}

// extends reports whether each result of after equals the one in before,
// or turned from may-nil into nil-with-error.
func extends(before, after string) bool {
	left, right := strings.Fields(before), strings.Fields(after)
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] == right[index] {
			continue
		}
		if !strings.HasPrefix(left[index], "may-nil") ||
			!strings.HasPrefix(right[index], "nil-with-error") {
			return false
		}
	}
	return true
}

func renderResult(result nilability.Result) string {
	return fmt.Sprintf("%s/%s/%s", result.State, renderGuards(result), result.Reason)
}

// renderGuards writes a nil-with-error result's guards as a bit per result
// index, with a ^ for one that fails when true.
func renderGuards(result nilability.Result) string {
	if result.State != nilability.ResultNilWithError {
		return "-"
	}
	return fmt.Sprintf("g%d", result.Guards) +
		strings.Repeat("^", bits.OnesCount64(result.Inverted))
}
