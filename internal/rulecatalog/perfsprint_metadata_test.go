package rulecatalog_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestPerfsprintRulesMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range
		[]struct {
			id string
			preset rules.Preset
			nodes []rules.NodeKind
			fix string
			source string
		}{
			{
				id: "sprintf-for-conversion",
				preset: rules.PresetPerformance,
				nodes: []rules.NodeKind{rules.NodeCallExpr},
				fix: "call-conversion-function",
				source: "integer-format, bool-format and hex-format checks of perfsprint v0.10.1",
			},
			{
				id: "sprintf-concatenation",
				preset: rules.PresetRestriction,
				nodes: []rules.NodeKind{rules.NodeCallExpr},
				fix: "concatenate-strings",
				source: "perfsprint v0.10.1's strconcat check",
			},
			{
				id: "string-concat-in-loop",
				preset: rules.PresetPerformance,
				nodes: []rules.NodeKind{rules.NodeForStmt, rules.NodeRangeStmt},
				fix: "use-strings-builder",
				source: "perfsprint v0.10.1's concat-loop check",
			},
		} {
		metadata, found := registry.Metadata(want.id)
		if !found ||
			metadata.DefaultSeverity != rules.SeverityWarn ||
			!reflect.DeepEqual(metadata.Presets, []rules.Preset{want.preset}) ||
			metadata.MinimumGoVersion != "1.25" ||
			metadata.Requirement != rules.RequireTypes ||
			!reflect.DeepEqual(metadata.NodeInterests, want.nodes) ||
			!reflect.DeepEqual(
				metadata.Categories,
				[]rules.Category{rules.CategoryPerformance},
			) ||
			metadata.RunOnGenerated ||
			metadata.RunDespiteTypeErrors ||
			len(metadata.Fixes) != 1 ||
			metadata.Fixes[0].Name != want.fix ||
			metadata.Fixes[0].Safety != rules.FixSuggestion ||
			metadata.Why == "" ||
			!strings.Contains(metadata.Documentation, want.source) {
			t.Fatalf("%s metadata = %#v, found = %v", want.id, metadata, found)
		}
	}
}
