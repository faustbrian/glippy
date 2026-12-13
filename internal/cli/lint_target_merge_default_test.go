package cli

import (
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestIntersectTargetMatrixFindingsIntersectsFactRulesByDefault(t *testing.T) {
	t.Parallel()

	registry := newDeadCodeMatrixRegistry(t)
	both := []string{"linux/amd64", "windows/amd64"}
	finding := func(ruleID, key string, targets ...string) rules.Diagnostic {
		return rules.Diagnostic{RuleID: ruleID, MessageKey: key, Targets: targets}
	}
	result := analysis.PackageResult{
		Files: []analysis.Result{
			{
				Path: "/module/shared.go",
				Targets: both,
				Diagnostics: []rules.Diagnostic{
					// Control-flow and SSA rules intersect unless union-safe.
					finding("discarded-pure-result", "", "windows/amd64"),
					finding("nilness", "cond", "windows/amd64"),
					finding("nilness", "nilderef", "windows/amd64"),
					finding(
						"http-response-body-not-closed",
						"",
						"windows/amd64",
					),
					finding("exec-cmd-reused", "cmd-reused", "windows/amd64"),
					finding("nilness", "cond", both...),
				},
			},
		},
	}
	intersectTargetMatrixFindings(&result, registry)
	kept := make(map[string]bool)
	for _, diagnostic := range result.Files[0].Diagnostics {
		kept[diagnostic.RuleID +
			"/" +
			diagnostic.MessageKey +
			"/" +
			diagnostic.Targets[0] +
			"/" +
			string(rune('0' + len(diagnostic.Targets)))] = true
	}
	for name, want := range
		map[string]bool{
			"discarded-pure-result//windows/amd64/1": false,
			"nilness/cond/windows/amd64/1": false,
			"nilness/nilderef/windows/amd64/1": true,
			"http-response-body-not-closed//windows/amd64/1": true,
			"exec-cmd-reused/cmd-reused/windows/amd64/1": true,
			"nilness/cond/linux/amd64/2": true,
		} {
		if kept[name] != want {
			t.Errorf("%s kept = %t, want %t (kept %v)", name, kept[name], want, kept)
		}
	}
}
