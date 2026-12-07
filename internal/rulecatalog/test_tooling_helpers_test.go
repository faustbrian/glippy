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
	want := make([]string, 0)
	for name, content := range files {
		for index, line := range strings.Split(content, "\n") {
			if strings.Contains(line, "//@ diag") {
				want = append(want, fmt.Sprintf("%s:%d", name, index + 1))
			}
		}
	}
	root, result := runToolingRule(t, ruleID, files)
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

// runToolingRule writes a module of files and runs one rule over it with
// its test variants loaded. It returns the module root and the result.
func runToolingRule(
	t *testing.T,
	ruleID string,
	files map[string]string,
) (string, analysis.PackageResult) {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		writeFixture(t, filepath.Join(root, name), content)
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
	return root, result
}

// applyToolingFixes runs one rule over a module whose only Go file is
// fix_test.go and returns that file with every offered edit applied.
func applyToolingFixes(t *testing.T, ruleID, source string) string {
	t.Helper()
	_, result := runToolingRule(
		t,
		ruleID,
		map[string]string{
			"go.mod": "module example.com/fix\n\ngo 1.25.0\n",
			"fix_test.go": source,
		},
	)
	edits := make([]rules.Edit, 0)
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			for _, fix := range diagnostic.Fixes {
				edits = append(edits, fix.Edits...)
			}
		}
	}
	if len(edits) == 0 {
		t.Fatalf("%s offered no edits for %q", ruleID, source)
	}
	slices.SortFunc(
		edits,
		func(a, b rules.Edit) int {
			return b.Range.Start - a.Range.Start
		},
	)
	for _, edit := range edits {
		source = source[:edit.Range.Start] + edit.NewText + source[edit.Range.End:]
	}
	return source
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
