package rulecatalog_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/suppressions"
	"context"
	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestStaticcheckSuppressionRulesAreRegistered(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	documentation, err := os.ReadFile(filepath.Join("..", "..", "docs", "suppressions.md"))
	if err != nil {
		t.Fatal(err)
	}
	mapping := suppressions.StaticcheckRules()
	tableRows := 0
	for _, line := range strings.Split(string(documentation), "\n") {
		if strings.HasPrefix(line, "| ") && strings.Contains(line, "](lint-rules.md#") {
			tableRows++
		}
	}
	if tableRows != len(mapping) {
		t.Fatalf(
			"docs/suppressions.md has %d mapping rows, want %d",
			tableRows,
			len(mapping),
		)
	}
	for check, ruleIDs := range mapping {
		links := make([]string, 0, len(ruleIDs))
		for _, ruleID := range ruleIDs {
			if _, found := registry.Metadata(ruleID); !found {
				t.Errorf("%s maps to unregistered rule %q", check, ruleID)
			}
			links = append(links, "[`" + ruleID + "`](lint-rules.md#" + ruleID + ")")
		}
		row := "| " + check + " | " + strings.Join(links, ", ") + " |"
		if !strings.Contains(string(documentation), row) {
			t.Errorf("docs/suppressions.md lacks the row %q", row)
		}
	}
}

func TestStaticcheckLineIgnoreSuppressesTheMappedRule(t *testing.T) {
	t.Parallel()

	input := `package sample

func same(a int) bool {
	//lint:ignore SA4000 comparing a value with itself on purpose
	return a == a
}

func other(a int) bool {
	return a != a //lint:ignore S1000 a check this run does not select
}

func clean(a, b int) bool {
	//lint:ignore SA4000 nothing to suppress here
	return a == b
}

//lint:ignore U1000 a Staticcheck directive is never reported as unused
func kept() {}
`
	result := runOnePedanticRule(t, "identical-operands", input)
	file := result.Files[0]
	if len(file.Suppressed) != 1 ||
		file.Suppressed[0].Directive.Reason != "comparing a value with itself on purpose" ||
		len(file.Diagnostics) != 1 ||
		file.Diagnostics[0].RuleID != "identical-operands" ||
		len(file.UnusedSuppressions) != 0 {
		t.Fatalf("identical-operands result = %#v", file)
	}
}

func TestStaticcheckUnusedReportingFollowsPackageSelection(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/unusedstaticcheck\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "sample.go"),
		"package sample\n\nfunc clean(a, b int) bool {\n\t//lint:ignore SA4000 nothing to suppress\n\treturn a == b\n}\n\nfunc other(a, b int) bool {\n\t//lint:ignore S1000 single-case-select is not selected\n\treturn a != b\n}\n",
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"identical-operands": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
			ReportUnusedStaticcheckSuppressions: true,
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	unused := result.Files[0].UnusedSuppressions
	if len(unused) != 1 || unused[0].Reason != "nothing to suppress" {
		t.Fatalf("unused = %#v", unused)
	}
}
