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

func TestSingleCaseTableReportsOneCaseTables(t *testing.T) {
	t.Parallel()

	input := `package sample

import "testing"

type tableCase struct{ in, want string }

func TestBound(t *testing.T) {
	tests := []struct {
		name string
		in   int
	}{
		{name: "only", in: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { _ = tt.in })
	}
	for _, tt := range tests {
		_ = tt
	}
	t.Log(len(tests))
}

func TestDirect(t *testing.T) {
	for _, tc := range []*tableCase{{in: "a", want: "a"}} {
		_ = tc
	}
}

func TestVar(t *testing.T) {
	var cases = map[string]tableCase{"only": {in: "a"}}
	for name, tc := range cases {
		_, _ = name, tc
	}
}

func TestArray(t *testing.T) {
	for _, tc := range [...]tableCase{{"a", "b"}} {
		_ = tc
	}
}

func TestPointersRangedTwice(t *testing.T) {
	tests := []*tableCase{{in: "a"}}
	for _, tt := range tests {
		tt.in += "!"
	}
	for _, tt := range tests {
		_ = tt
	}
}

func TestIndexZero(t *testing.T) {
	for _, tc := range []tableCase{0: {in: "a"}} {
		_ = tc
	}
}
`
	result := runSingleCaseTable(t, input)
	want := []string{
		"[]struct",
		"[]*tableCase",
		"map[string]tableCase",
		"[...]tableCase",
		"[]*tableCase{{in",
		"[]tableCase{0:",
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("single-case-table diagnostics = %#v", diagnostics)
	}
	searchFrom := 0
	for index, diagnostic := range diagnostics {
		start := searchFrom + strings.Index(input[searchFrom:], want[index])
		if diagnostic.Range.Start != start {
			t.Fatalf(
				"diagnostic[%d] at %d, want %q at %d",
				index,
				diagnostic.Range.Start,
				want[index],
				start,
			)
		}
		searchFrom = diagnostic.Range.End
	}
	first := diagnostics[0]
	if first.Message !=
		"this case table has a single case, so the loop over it checks no more than one case would without it" ||
		first.Help !=
			"add the cases the table was meant to cover, or write the one case without a table" ||
		len(first.Fixes) != 0 {
		t.Fatalf("single-case-table diagnostic = %#v", first)
	}
}

func TestSingleCaseTableIgnoresOtherTablesAndLoops(t *testing.T) {
	t.Parallel()

	input := `package sample

import "testing"

type tableCase struct{ in string }

func cases() []tableCase { return []tableCase{{in: "a"}} }

func TestOthers(t *testing.T) {
	for _, tc := range []tableCase{{in: "a"}, {in: "b"}} {
		_ = tc
	}
	for _, tc := range cases() {
		_ = tc
	}
	for _, s := range []string{"only"} {
		_ = s
	}
	grown := []tableCase{{in: "a"}}
	grown = append(grown, tableCase{in: "b"})
	for _, tc := range grown {
		_ = tc
	}
	passed := []tableCase{{in: "a"}}
	use(passed)
	for _, tc := range passed {
		_ = tc
	}
	empty := []tableCase{}
	for _, tc := range empty {
		_ = tc
	}
	for index := range []tableCase{{in: "a"}} {
		_ = index
	}
	unranged := []tableCase{{in: "a"}}
	t.Log(len(unranged))
	built := cases()
	for _, tc := range built {
		_ = tc
	}
	for _, tc := range [2]tableCase{{in: "a"}} {
		_ = tc
	}
	for _, tc := range [...]tableCase{5: {in: "a"}} {
		_ = tc
	}
	for _, tc := range []tableCase{1: {in: "a"}} {
		_ = tc
	}
}

func use([]tableCase) {}
`
	other := `package sample

type helperCase struct{ in string }

func helper() {
	for _, tc := range []helperCase{{in: "a"}} {
		_ = tc
	}
}
`
	result := runSingleCaseTableFiles(
		t,
		map[string]string{"sample_test.go": input, "helper.go": other},
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("%s diagnostics = %#v", file.Path, file.Diagnostics)
		}
	}
	rule := rules.NewSingleCaseTableRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil) = %#v, %v", findings, err)
	}
}

func runSingleCaseTable(t *testing.T, input string) analysis.PackageResult {
	t.Helper()
	return runSingleCaseTableFiles(t, map[string]string{"sample_test.go": input})
}

func runSingleCaseTableFiles(t *testing.T, files map[string]string) analysis.PackageResult {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/singlecase\n\ngo 1.25.0\n",
	)
	for name, content := range files {
		writeFixture(t, filepath.Join(root, name), content)
	}
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := runFixturePackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"single-case-table": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
			Tests: true,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return result
}
