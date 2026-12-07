package rulecatalog_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestUncheckedTypeAssertionReportsDynamicElements(t *testing.T) {
	t.Parallel()

	input := `package sample

type document map[string]any

func run(doc map[string]any, items []any, named document, fixed [2]any, pointer *[2]any, empty map[int]interface{}) []any {
	return []any{
		doc["total"].(float64),
		items[0].(string),
		named["name"].(string),
		fixed[1].(int),
		pointer[0].(bool),
		empty[1].(error),
		(doc["nested"]).(map[string]any)["id"].(string),
	}
}
`
	result := runOnePedanticRule(t, "unchecked-type-assertion", input)
	want := []struct {
		text string
		container string
	}{
		{`doc["total"].(float64)`, "map[string]any"},
		{`items[0].(string)`, "[]any"},
		{`named["name"].(string)`, "document"},
		{`fixed[1].(int)`, "[2]any"},
		{`pointer[0].(bool)`, "*[2]any"},
		{`empty[1].(error)`, "map[int]interface{}"},
		{`(doc["nested"]).(map[string]any)`, "map[string]any"},
		{`(doc["nested"]).(map[string]any)["id"].(string)`, "map[string]any"},
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("unchecked-type-assertion diagnostics = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
		start := strings.Index(input, want[index].text)
		if diagnostic.RuleID != "unchecked-type-assertion" ||
			diagnostic.MessageKey != "unchecked-type-assertion" ||
			diagnostic.Message !=
				"type assertion on an element of " +
					want[index].container +
					" panics when the data holds another type" ||
			diagnostic.Help !=
				"use the comma-ok form or a type switch and reject other types" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(want[index].text) {
			t.Fatalf("unchecked-type-assertion diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestUncheckedTypeAssertionKeepsCheckedAndTypedAssertions(t *testing.T) {
	t.Parallel()

	input := `package sample

import "fmt"

func get[T any](values map[string]T, key string) T { return values[key] }

func generic[M ~map[string]any](values M) string { return values["k"].(string) }

func run(doc map[string]any, typed map[string]fmt.Stringer, value any, values []any, pointer *[]any) {
	var reassigned string
	reassigned, ok := doc["reassigned"].(string)
	reassigned, ok = doc["again"].(string)
	parenthesized, ok := (doc["paren"].(string))
	_, _ = reassigned, parenthesized
	total, ok := doc["total"].(float64)
	var name, found = doc["name"].(string)
	_, _, _, _ = total, ok, name, found
	switch doc["kind"].(type) {
	case string:
	}
	_ = typed["key"].(fmt.Stringer)
	_ = value.(string)
	element := values[0]
	_ = element.(string)
	_ = get[any](doc, "x").(string)
	_ = get(doc, "x").(string)
	_ = (*pointer)[0].(string)
}
`
	result := runOnePedanticRule(t, "unchecked-type-assertion", input)
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != 1 || !strings.Contains(diagnostics[0].Message, "[]any") {
		t.Fatalf("unchecked-type-assertion near misses = %#v", diagnostics)
	}
}

func BenchmarkUncheckedTypeAssertionPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"unchecked-type-assertion",
		"package sample\nfunc run(doc map[string]any) float64 { return doc[\"total\"].(float64) }\n",
	)
}

// runStrictTypeAssertion runs unchecked-type-assertion with the strict
// option over one file.
func runStrictTypeAssertion(t *testing.T, input string, strict bool) analysis.PackageResult {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/strictassert\n\ngo 1.25.0\n",
	)
	writeFixture(t, filepath.Join(root, "sample.go"), input)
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
				"unchecked-type-assertion": rules.SeverityWarn,
			},
			RuleOptions: map[string]rules.OptionSet{
				"unchecked-type-assertion": rules.NewOptionSet(
					map[string]rules.OptionValue{
						"strict": rules.BooleanOption(strict),
					},
				),
			},
			SourceGoVersion: "go1.25",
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
	return result
}

func TestUncheckedTypeAssertionStrictReportsEverySingleResultAssertion(t *testing.T) {
	t.Parallel()

	input := `package sample

import "fmt"

func run(value any, stringer fmt.Stringer, doc map[string]any) {
	_ = value.(string)
	_ = stringer.(fmt.Formatter)
	_ = doc["k"].(int)
	_ = value.(fmt.Stringer).String()
	_ = value.(any)
	_ = value.(interface{})
	checked, ok := value.(string)
	_, _ = checked, ok
	switch value.(type) {
	case string:
	}
}
`
	want := []struct {
		text string
		message string
	}{
		{
			"value.(string)",
			"type assertion panics when the value is nil or holds another type",
		},
		{
			"stringer.(fmt.Formatter)",
			"type assertion panics when the value is nil or holds another type",
		},
		{
			`doc["k"].(int)`,
			"type assertion on an element of map[string]any panics when the data holds another type",
		},
		{
			"value.(fmt.Stringer)",
			"type assertion panics when the value is nil or holds another type",
		},
	}
	diagnostics := runStrictTypeAssertion(t, input, true).Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("strict diagnostics = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
		start := strings.Index(input, want[index].text)
		if diagnostic.Message != want[index].message ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(want[index].text) {
			t.Fatalf("strict diagnostic[%d] = %#v", index, diagnostic)
		}
	}
	if diagnostics := runStrictTypeAssertion(t, input, false).Files[0].Diagnostics;
		len(diagnostics) != 1 ||
			!strings.Contains(diagnostics[0].Message, "map[string]any") {
		t.Fatalf("default diagnostics = %#v", diagnostics)
	}
}
