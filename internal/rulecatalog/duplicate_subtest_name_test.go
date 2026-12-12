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

func TestDuplicateSubtestNameReportsRepeatedCaseNames(t *testing.T) {
	t.Parallel()

	input := `package sample

import "testing"

const shared = "shared"

type namedCase struct {
	name string
	in int
}

func TestLiteralTable(t *testing.T) {
	tests := []struct {
		name string
		in int
	}{
		{name: "first", in: 1},
		{name: "second", in: 2},
		{name: "first", in: 3},
		{name: "first", in: 4},
	}
	for _, tt := range tests {
		done := func() bool { return true }
		_ = done
		t.Run(tt.name, func(t *testing.T) { _ = tt.in })
	}
}

func TestRangedDirectly(t *testing.T) {
	for _, tc := range [...]*namedCase{
		{"alpha", 1},
		&namedCase{name: "alpha", in: 2},
	} {
		tc := tc
		t.Logf("case %d", -tc.in)
		var failure error
		if failure != nil {
			t.Log(failure.Error())
		}
		t.Run(tc.name, func(t *testing.T) {})
	}
}

func TestConstantsAndRewrite(t *testing.T) {
	cases := []namedCase{
		{name: shared},
		{name: "shared"},
		{name: "has space"},
		{name: "has_space"},
		{name: "bell\a"},
		{name: "bell\a"},
	}
	t.Log(len(cases))
	for _, c := range cases {
		t.Run(c.name, nil)
	}
}

func TestTypedTables(t *testing.T) {
	var typed []struct{ name string } = []struct{ name string }{{name: "typed"}, {name: "typed"}}
	for _, tc := range typed {
		t.Run(tc.name, nil)
	}
	shared := []namedCase{{name: "twice"}, {name: "twice"}}
	for _, tc := range shared {
		t.Run(tc.name, nil)
	}
	for _, tc := range shared {
		t.Run(tc.name, nil)
	}
}

func TestArrayTable(t *testing.T) {
	fixed := [2]namedCase{{name: "array"}, {name: "array"}}
	for _, tc := range fixed {
		t.Run(tc.name, nil)
		if tc.in > 0 {
			continue
		}
		_ = func() int { return -tc.in }
	}
}

func BenchmarkTable(b *testing.B) {
	var cases = []namedCase{{name: "same"}, {name: "same"}}
	for _, c := range cases {
		b.Run(c.name, func(b *testing.B) {})
	}
}
`
	result := runDuplicateSubtestName(t, map[string]string{"sample_test.go": input})
	want := []string{
		`"first", in: 3`,
		`"first", in: 4`,
		`"alpha", in: 2`,
		`"shared"}`,
		`"has_space"}`,
		`"bell\a"},
	}`,
		`"typed"}}`,
		`"twice"}}`,
		`"array"}}`,
		`"same"}}`,
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("duplicate-subtest-name diagnostics = %#v", diagnostics)
	}
	searchFrom := 0
	for index, diagnostic := range diagnostics {
		start := searchFrom + strings.Index(input[searchFrom:], want[index])
		text := input[diagnostic.Range.Start:diagnostic.Range.End]
		quoted := want[index][:strings.Index(want[index][1:], `"`) + 2]
		if diagnostic.Range.Start != start || text != quoted {
			t.Fatalf(
				"diagnostic[%d] = %q at %d, want %q at %d",
				index,
				text,
				diagnostic.Range.Start,
				want[index],
				start,
			)
		}
		searchFrom = diagnostic.Range.End
	}
	first := diagnostics[0]
	if first.Message !=
		`subtest name "first" is already used by an earlier case in this table, so go test tells them apart only by a numbered suffix such as #01` ||
		first.Label != "repeated name" ||
		first.Help != "give each case a distinct name" ||
		len(first.Related) != 1 ||
		first.Related[0].Label != "first used here" ||
		input[first.Related[0].Range.Start:first.Related[0].Range.End] != `"first"` ||
		len(first.Fixes) != 0 {
		t.Fatalf("duplicate-subtest-name diagnostic = %#v", first)
	}
	if related := diagnostics[1].Related[0].Range.Start;
		related != strings.Index(input, `"first"`) {
		t.Fatalf("third case related start = %d, want the first case", related)
	}
	if text := input[diagnostics[2].Related[0].Range.Start:diagnostics[2].Related[0].Range.End];
		text != `"alpha"` {
		t.Fatalf("positional related text = %q", text)
	}
	if !strings.Contains(diagnostics[5].Message, `"bell\\a"`) {
		t.Fatalf("unprintable name diagnostic = %q", diagnostics[5].Message)
	}
	if !strings.Contains(diagnostics[4].Message, `"has_space"`) {
		t.Fatalf("rewritten name diagnostic = %q", diagnostics[4].Message)
	}
}

func TestDuplicateSubtestNameIgnoresNamesItCannotProve(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"fmt"
	"log"
	"os"
	"runtime"
	"strings"
	"testing"
)

type namedCase struct {
	name string
	group string
	skip bool
}

func base() namedCase { return namedCase{name: "x"} }

func use([]namedCase) {}

func mutate(*namedCase) {}

func TestDistinctAndEmpty(t *testing.T) {
	for _, tc := range []namedCase{{name: "a"}, {name: "b"}, {}, {name: ""}, {group: "g"}, {group: "g"}} {
		t.Run(tc.name, nil)
	}
}

func TestComputedNames(t *testing.T) {
	cases := []namedCase{{name: "a", group: "x"}, {name: "a", group: "y"}}
	for _, tc := range cases {
		t.Run(fmt.Sprintf("%s/%s", tc.group, tc.name), nil)
		t.Run(tc.name + tc.group, nil)
	}
}

func TestOtherField(t *testing.T) {
	for _, tc := range []namedCase{{name: "a", group: "g"}, {name: "b", group: "g"}} {
		t.Run(tc.name, nil)
	}
}

func TestSkippedCase(t *testing.T) {
	for _, tc := range []namedCase{{name: "a", skip: true}, {name: "a"}} {
		if tc.skip {
			continue
		}
		t.Run(tc.name, nil)
	}
}

func TestConditionalRun(t *testing.T) {
	for _, tc := range []namedCase{{name: "a", skip: true}, {name: "a"}} {
		if !tc.skip {
			t.Run(tc.name, nil)
		}
	}
}

func TestNestedParent(t *testing.T) {
	for _, tc := range []namedCase{{name: "a", group: "x"}, {name: "a", group: "y"}} {
		t.Run(tc.group, func(t *testing.T) {
			t.Run(tc.name, nil)
		})
	}
}

func TestPerCaseParent(t *testing.T) {
	for _, tc := range []namedCase{{name: "a", group: "x"}, {name: "a", group: "y"}} {
		parent := t
		parent.Run(tc.name, nil)
	}
}

func TestRenamedBeforeRun(t *testing.T) {
	for _, tc := range []namedCase{{name: "a", group: "x"}, {name: "a", group: "y"}} {
		tc.name = tc.group + tc.name
		t.Run(tc.name, nil)
	}
	for _, tc := range []namedCase{{name: "a", group: "x"}, {name: "a", group: "y"}} {
		mutate(&tc)
		t.Run(tc.name, nil)
	}
	for _, tc := range []namedCase{{name: "a", group: "x"}, {name: "a", group: "y"}} {
		rename := func() { tc.name += tc.group }
		rename()
		t.Run(tc.name, nil)
	}
	for _, tc := range []namedCase{{name: "a", group: "x"}, {name: "a", group: "y"}} {
		copied := tc
		copied.name += copied.group
		t.Run(copied.name, nil)
	}
}

func prepare(*namedCase) func(*testing.T) { return nil }

func helperSkip(t *testing.T) { t.Skip("not here") }

func swapParent(t **testing.T, other *testing.T) { *t = other }

var current *testing.T

func skipIf(t *testing.T, skip bool) func(*testing.T) {
	if skip {
		t.Skip("not here")
	}
	return nil
}

func TestShadowedAndEndedCases(t *testing.T) {
	for _, tc := range []namedCase{{name: "a", group: "x"}, {name: "a", group: "y"}} {
		tc := namedCase{name: tc.group}
		t.Run(tc.name, nil)
	}
	for _, tc := range []namedCase{{name: "a"}, {name: "a", skip: true}} {
		if tc.skip {
			t.Skip("not yet")
		}
		t.Run(tc.name, nil)
	}
	for _, tc := range []namedCase{{name: "a"}, {name: "a", skip: true}} {
		if tc.skip {
			panic("unsupported")
		}
		t.Run(tc.name, nil)
	}
	for _, tc := range []namedCase{{name: "a"}, {name: "a", skip: true}} {
		if tc.skip {
			runtime.Goexit()
		}
		t.Run(tc.name, nil)
	}
	for _, tc := range []namedCase{{name: "a"}, {name: "a", skip: true}} {
		if tc.skip {
			os.Exit(1)
		}
		t.Run(tc.name, nil)
	}
	for _, tc := range []namedCase{{name: "a"}, {name: "a", skip: true}} {
		if tc.skip {
			log.Fatal("unsupported")
		}
		t.Run(tc.name, nil)
	}
	for _, tc := range []namedCase{{name: "a", group: "x"}, {name: "a", group: "y"}} {
		t.Run(tc.name, prepare(&tc))
	}
	skipSome := func(*testing.T) {}
	for _, tc := range []namedCase{{name: "a"}, {name: "a", skip: true}} {
		if tc.skip {
			skipSome(t)
		}
		t.Run(tc.name, nil)
	}
	for _, tc := range []namedCase{{name: "a"}, {name: "a", skip: true}} {
		if tc.skip {
			helperSkip(t)
		}
		t.Run(tc.name, nil)
	}
	for _, tc := range []namedCase{{name: "a", group: "x"}, {name: "a", group: "y"}} {
		for _, tc.name = range []string{tc.group} {
		}
		t.Run(tc.name, nil)
	}
	for _, tc := range []namedCase{{name: "a", group: "x"}, {name: "a", group: "y"}} {
		t.Run(tc.name, func() func(*testing.T) { tc.name += tc.group; return nil }())
	}
	pointers := []*namedCase{{name: "a"}, {name: "a"}}
	for index, tc := range pointers {
		tc.name += string(rune('0' + index))
	}
	for _, tc := range pointers {
		t.Run(tc.name, nil)
	}
	for _, tc := range []namedCase{{name: "a"}, {name: "a", skip: true}} {
		t.Run(tc.name, skipIf(t, tc.skip))
	}
	for index, tc := range []namedCase{{name: "a"}, {name: "a"}} {
		skipLater := func() {
			if index == 1 {
				t.SkipNow()
			}
		}
		skipLater()
		t.Run(tc.name, nil)
	}
	for index, tc := range []namedCase{{name: "a"}, {name: "a"}} {
		func() {
			if index == 1 {
				t.SkipNow()
			}
		}()
		t.Run(tc.name, nil)
	}
	for _, tc := range []namedCase{{name: "a"}, {name: "a", skip: true}} {
		t.Run(tc.name, nil)
		if !tc.skip {
			break
		}
	}
	for _, tc := range []namedCase{{name: "a"}, {name: "a", skip: true}} {
		t.Run(tc.name, nil)
		if !tc.skip {
			t.FailNow()
		}
	}
	func() {
		for _, tc := range []namedCase{{name: "a"}, {name: "a", skip: true}} {
			t.Run(tc.name, nil)
			if !tc.skip {
				return
			}
		}
	}()
	for _, tc := range []namedCase{{name: "a"}, {name: "a"}} {
		current.Run(tc.name, nil)
	}

}

func TestChangedParent(t *testing.T) {
	others := []*testing.T{t, t}
	func(t *testing.T) {
		for index, tc := range []namedCase{{name: "a"}, {name: "a"}} {
			t.Run(tc.name, nil)
			t = others[index]
		}
	}(t)
	func(t *testing.T) {
		for index, tc := range []namedCase{{name: "a"}, {name: "a"}} {
			t.Run(tc.name, nil)
			for _, t = range others[index:index + 1] {
			}
		}
	}(t)
	func(t *testing.T) {
		for index, tc := range []namedCase{{name: "a"}, {name: "a"}} {
			t = others[index]
			t.Run(tc.name, nil)
		}
	}(t)
	for index, tc := range []namedCase{{name: "a"}, {name: "a"}} {
		t.Run(tc.name, nil)
		swapParent(&t, others[index])
	}
	func(t *testing.T) {
		for index, tc := range []namedCase{{name: "a"}, {name: "a"}} {
			alias := &t
			t.Run(tc.name, nil)
			*alias = others[index]
		}
	}(t)
	func(t *testing.T) {
		for index, tc := range []namedCase{{name: "a"}, {name: "a"}} {
			t.Run(tc.name, func(*testing.T) { swapParent(&t, others[index]) })
		}
	}(t)
	func(t *testing.T) {
		for index, tc := range []namedCase{{name: "a"}, {name: "a"}} {
			alias := &(t)
			t.Run(tc.name, nil)
			*alias = others[index]
		}
	}(t)
	func(t *testing.T) {
		swap := func(sub *testing.T) { t = sub }
		for _, tc := range []namedCase{{name: "a"}, {name: "a"}} {
			t.Run(tc.name, swap)
		}
	}(t)
	func(t *testing.T) {
		swap := func(sub *testing.T) { (t) = sub }
		for _, tc := range []namedCase{{name: "a"}, {name: "a"}} {
			t.Run(tc.name, swap)
		}
	}(t)
	wrapped := embeddedTest{t}
	for index, tc := range []namedCase{{name: "a"}, {name: "a"}} {
		wrapped.Run(tc.name, nil)
		wrapped.T = others[index]
	}
}

type embeddedTest struct{ *testing.T }

func TestTableChanged(t *testing.T) {
	cases := []namedCase{{name: "a"}, {name: "a"}}
	cases[1].name = "b"
	for _, tc := range cases {
		t.Run(tc.name, nil)
	}
	shared := []namedCase{{name: "a"}, {name: "a"}}
	use(shared)
	for _, tc := range shared {
		t.Run(tc.name, nil)
	}
	reassigned := []namedCase{{name: "a"}, {name: "a"}}
	reassigned = []namedCase{{name: "a"}, {name: "b"}}
	for _, tc := range reassigned {
		t.Run(tc.name, nil)
	}
}

var globalCases = []namedCase{{name: "a"}, {name: "a"}}

func makeCases() []namedCase { return globalCases }

type runner struct{ t *testing.T }

func (runner) Run(string, func()) {}

type embeddedCase struct {
	namedCase
	in int
}

type nestedCase struct {
	name string
	inner struct{ name string }
	list []string
	count int
	buf *strings.Builder
}

func TestTablesFromElsewhere(t *testing.T) {
	for _, tc := range makeCases() {
		t.Run(tc.name, nil)
	}
	for _, tc := range globalCases {
		t.Run(tc.name, nil)
	}
	made := makeCases()
	for _, tc := range made {
		t.Run(tc.name, nil)
	}
	ranged := []namedCase{{name: "a"}, {name: "a"}}
	for _, ranged = range [][]namedCase{{{name: "b"}}} {
	}
	for _, tc := range ranged {
		t.Run(tc.name, nil)
	}
	for _, name := range []string{"a", "a"} {
		t.Run(name, nil)
	}
}

func TestOtherRunCalls(t *testing.T) {
	r := runner{t: t}
	for _, tc := range []namedCase{{name: "a"}, {name: "a"}} {
		r.Run(tc.name, nil)
	}
	for _, tc := range []namedCase{{name: "a"}, {name: "a"}} {
		r.t.Run(tc.name, nil)
	}
	for _, tc := range []embeddedCase{{namedCase: namedCase{name: "a"}}, {namedCase: namedCase{name: "a"}}} {
		t.Run(tc.name, nil)
	}
}

func TestChangedThroughFields(t *testing.T) {
	for _, tc := range []nestedCase{{name: "a"}, {name: "a"}} {
		tc.buf.Reset()
		t.Run(tc.name, nil)
	}
	for _, tc := range []nestedCase{{name: "a"}, {name: "a"}} {
		tc.inner.name = "b"
		t.Run(tc.name, nil)
	}
	for _, tc := range []nestedCase{{name: "a"}, {name: "a"}} {
		_ = tc.list[0]
		tc.count++
		t.Run(tc.name, nil)
	}
}

func TestUnknownElements(t *testing.T) {
	for _, tc := range []namedCase{base(), {name: "x"}} {
		t.Run(tc.name, nil)
	}
	for index := range []namedCase{{name: "a"}, {name: "a"}} {
		t.Log(index)
	}
	byName := map[string]namedCase{"one": {name: "a"}, "two": {name: "a"}}
	for _, tc := range byName {
		t.Run(tc.name, nil)
	}
}
`
	other := `package sample

import "testing"

func run(t *testing.T) {
	for _, tc := range []struct{ name string }{{"a"}, {"a"}} {
		t.Run(tc.name, nil)
	}
}
`
	result := runDuplicateSubtestName(
		t,
		map[string]string{"sample_test.go": input, "helper.go": other},
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("%s diagnostics = %#v", file.Path, file.Diagnostics)
		}
	}

	rule := rules.NewDuplicateSubtestNameRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil) = %#v, %v", findings, err)
	}
}

func runDuplicateSubtestName(t *testing.T, files map[string]string) analysis.PackageResult {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/duplicatesubtest\n\ngo 1.25.0\n",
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
				"duplicate-subtest-name": rules.SeverityWarn,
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
