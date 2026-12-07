package cli

import (
	"testing"

	"github.com/faustbrian/glippy/internal/rulecatalog"
)

// whyLines returns the note and explain pointer the reporters print under a
// rule's first finding: framed with a gutter of the given width, or short.
func whyLines(t *testing.T, ruleID string, framed bool, width int) string {
	t.Helper()
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	metadata, found := registry.Metadata(ruleID)
	if !found || metadata.Why == "" {
		t.Fatalf("rule %q has no why line", ruleID)
	}
	lead := "  "
	if framed {
		lead = ""
		for range width + 2 {
			lead += " "
		}
		lead += "= "
	}
	return lead +
		"note: " +
		metadata.Why +
		"\n" +
		lead +
		"help: for details run `glippy explain " +
		ruleID +
		"`\n"
}
