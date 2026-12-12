package rulecatalog_test

import (
	"context"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

const duplicateWordInput = `package sample

import "fmt"

// Load reads the the configuration.
func Load() {}

/* Save writes the
   the file. */
func Save() {}

type options struct {
	Name string ` +
	"`json:\"name\" desc:\"show the the value\"`" +
	`
}

func messages() {
	fmt.Println("could not not open")
	fmt.Println("go go")
	// See https://example.com/the the docs.
	// The the capitals differ, and is is repeated.
	// Example: ` +
	"`x a a y`" +
	` in code.
	//go:generate echo echo
	_ = "ok"
	_ = "gosec-findings findings=1 read:user user:email"
	_ = ` +
	"`x AND\nAND y`" +
	`
	// end of the the.
	// Done done.
	// Index the the[0] slot, and x.the the.
	_ = "pick the the[0] item"
	// A slot index follows the
	// the[0] slot.
	// A cut word ends [x]the
	// the rest.
	// See [the the Load].
	/* paragraph the

	   the next. */
	_ = "very very very"
	_ = "\xff\xff, No / No, AND i.kind AND, FuzzParse\nFuzzParse"
	// Wrap reads the
	// the wrapped line.
	// Close ends with word
	// word
	// A blank line follows this
	//
	// this paragraph, and the.
	// the punctuation keeps them apart.
	// A sentence ends with stop
	// stop. Then another starts.
	// A directive follows go
	//go:noinline
	// go on.
	// A block comment follows again
	/* block */
	// again it is a new comment.
	// A doc link ends the [Config]
	// the caller reads.
	// A code span follows the
	// ` +
	"`x`" +
	` the rest.
	// Parse loads the
	// the [Config] file.
	// A wide gap ends the
	// the  wide gap.
	// Then ends the
	// the the end.
	// Last ends so
	// so it is very very clear.
}

func ExampleLoad() {
	fmt.Println("done done")
	// Output: done done
}
`

func TestDuplicateWordReportsRepeatedWords(t *testing.T) {
	t.Parallel()

	result := runDuplicateWord(t, duplicateWordInput)
	want := []struct {
		after string
		word string
		fix bool
	}{
		{"reads the ", "the", true},
		{"writes the\n   ", "the", true},
		{"could not ", "not", false},
		{"\"go ", "go", false},
		{"and is ", "is", true},
		{"of the ", "the", true},
		{"\"very ", "very", false},
		{"reads the\n\t// ", "the", true},
		{"word\n\t// ", "word", false},
		{"with stop\n\t// ", "stop", false},
		{"loads the\n\t// ", "the", true},
		{"gap ends the\n\t// ", "the", true},
		{"Then ends the\n\t// ", "the", true},
		{"Last ends so\n\t// ", "so", true},
		{"is very ", "very", true},
		{"\"done ", "done", false},
	}
	if len(result.Diagnostics) != len(want) {
		t.Fatalf("diagnostics = %#v", result.Diagnostics)
	}
	for index, diagnostic := range result.Diagnostics {
		start := strings.Index(duplicateWordInput, want[index].after) +
			len(want[index].after)
		if diagnostic.RuleID != "duplicate-word" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(want[index].word) ||
			diagnostic.Message != "`" + want[index].word + "` is repeated" ||
			diagnostic.Help != "remove one `" + want[index].word + "`" ||
			(len(diagnostic.Fixes) == 1) != want[index].fix {
			t.Fatalf("diagnostic[%d] = %#v, want start %d", index, diagnostic, start)
		}
	}
	for index, removed := range map[int]string{7: "the ", 10: "the ", 11: "the  ", 12: "the "} {
		wrapped := result.Diagnostics[index].Fixes[0].Edits[0].Range
		if duplicateWordInput[wrapped.Start:wrapped.End] != removed {
			t.Fatalf("diagnostic[%d] fix range = %#v", index, wrapped)
		}
	}
	fix := result.Diagnostics[0].Fixes[0]
	if fix.Name != "remove-duplicate-word" ||
		fix.Safety != rules.FixSafe ||
		len(fix.Edits) != 1 ||
		duplicateWordInput[fix.Edits[0].Range.Start:fix.Edits[0].Range.End] != " the" ||
		fix.Edits[0].NewText != "" {
		t.Fatalf("fix = %#v", fix)
	}
}

func TestDuplicateWordRequiresAFile(t *testing.T) {
	t.Parallel()

	rule := rules.NewDuplicateWordRule().(rules.SyntaxRule)
	if _, err := rule.RunSyntax(nil, nil); err == nil {
		t.Fatal("RunSyntax(nil, nil) error = nil")
	}
}

func runDuplicateWord(t *testing.T, input string) analysis.Result {
	t.Helper()
	file, err := source.Load("sample.go", []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := runFixtureFile(
		context.Background(),
		file,
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{"duplicate-word": rules.SeverityWarn},
			SourceGoVersion: "go1.25",
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return result
}
