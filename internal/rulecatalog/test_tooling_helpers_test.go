package rulecatalog_test

import (
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

// toolingFinding is one reported diagnostic of an annotated fixture.
type toolingFinding struct {
	diagnostic rules.Diagnostic
	text string
}

// runToolingFixture loads a module of files, test files included, runs one
// rule over it, and checks that the reported file:line pairs are exactly
// the lines that carry a "//@ diag" comment. files must contain go.mod. It
// returns the findings by file:line.
func runToolingFixture(
	t *testing.T,
	ruleID string,
	files map[string]string,
) map[string]toolingFinding {
	t.Helper()
	root := t.TempDir()
	want := make([]string, 0)
	for name, content := range files {
		writeFixture(t, filepath.Join(root, name), content)
		for index, line := range strings.Split(content, "\n") {
			if strings.Contains(line, "//@ diag") {
				want = append(want, fmt.Sprintf("%s:%d", name, index + 1))
			}
		}
	}
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := runFixturePackages(
		t.Context(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{ruleID: rules.SeverityWarn},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			ModuleMode: analysis.ModuleReadonly,
			Tests: true,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.LoadDiagnostics) != 0 || len(result.SourceProblems) != 0 {
		t.Fatalf(
			"%s fixture load = %v, %v",
			ruleID,
			result.LoadDiagnostics,
			result.SourceProblems,
		)
	}
	got := make([]string, 0)
	findings := make(map[string]toolingFinding)
	for _, file := range result.Files {
		name := filepath.ToSlash(strings.TrimPrefix(file.Path, root + "/"))
		content := files[name]
		for _, diagnostic := range file.Diagnostics {
			if diagnostic.RuleID != ruleID {
				t.Fatalf("%s fixture diagnostic = %#v", ruleID, diagnostic)
			}
			key := fmt.Sprintf(
				"%s:%d",
				name,
				strings.Count(content[:diagnostic.Range.Start], "\n") + 1,
			)
			got = append(got, key)
			findings[key] = toolingFinding{
				diagnostic: diagnostic,
				text: content[diagnostic.Range.Start:diagnostic.Range.End],
			}
		}
	}
	slices.Sort(got)
	slices.Sort(want)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s lines = %v, want %v", ruleID, got, want)
	}
	return findings
}

// requireToolingFinding checks one finding's message and underlined text.
func requireToolingFinding(
	t *testing.T,
	findings map[string]toolingFinding,
	key, message, text string,
) {
	t.Helper()
	finding, found := findings[key]
	if !found || finding.diagnostic.Message != message || finding.text != text {
		t.Fatalf(
			"finding %s = %q over %q, want %q over %q",
			key,
			finding.diagnostic.Message,
			finding.text,
			message,
			text,
		)
	}
}
