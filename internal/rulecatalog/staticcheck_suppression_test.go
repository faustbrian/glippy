package rulecatalog_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/suppressions"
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
	for check, ruleIDs := range suppressions.StaticcheckRules() {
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

//lint:ignore U1000 Staticcheck never reports this one as unused
func kept() {}
`
	result := runOnePedanticRule(t, "identical-operands", input)
	file := result.Files[0]
	if len(file.Suppressed) != 1 ||
		file.Suppressed[0].Directive.Reason != "comparing a value with itself on purpose" ||
		len(file.Diagnostics) != 1 ||
		file.Diagnostics[0].RuleID != "identical-operands" ||
		len(file.UnusedSuppressions) != 1 ||
		file.UnusedSuppressions[0].Reason != "nothing to suppress here" {
		t.Fatalf("identical-operands result = %#v", file)
	}
}
