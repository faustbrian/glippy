package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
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

// whyNote returns only the short note line, for a rule whose help already
// points at glippy explain.
func whyNote(t *testing.T, ruleID string) string {
	t.Helper()
	lines := whyLines(t, ruleID, false, 0)
	return lines[:strings.Index(lines, "\n") + 1]
}

func TestRunCheckSaysWhyOncePerRuleAcrossFiles(t *testing.T) {
	t.Parallel()

	// duplicate-condition is a syntax rule, so check renders file by file
	// and the files share one set of notes.
	root := t.TempDir()
	files := map[string]string{
		"go.mod": "module example.com/sample\n\ngo 1.25.0\n",
		".glippy.toml": "version = 1\n\n[lint]\npresets = []\n\n[lint.rules]\nduplicate-condition = \"warn\"\n",
		"a.go": "package sample\n\nfunc a(ready bool) {\n\tif ready {\n\t} else if ready {\n\t}\n}\n",
		"b.go": "package sample\n\nfunc b(ready bool) {\n\tif ready {\n\t} else if ready {\n\t}\n}\n",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o600);
			err != nil {
			t.Fatal(err)
		}
	}
	for _, reporter := range []string{"text", "short"} {
		var stdout, stderr bytes.Buffer
		Run(
			[]string{"check", "--reporter=" + reporter, filepath.Join(root, "...")},
			bytes.NewReader(nil),
			&stdout,
			&stderr,
		)
		output := stdout.String()
		if strings.Count(output, "warn[duplicate-condition]") != 2 ||
			strings.Count(output, whyNote(t, "duplicate-condition")[len("  "):]) != 1 ||
			strings.Count(output, "glippy explain duplicate-condition") != 1 {
			t.Fatalf(
				"check --reporter=%s stdout = %q, stderr = %q",
				reporter,
				output,
				stderr.String(),
			)
		}
	}
}
