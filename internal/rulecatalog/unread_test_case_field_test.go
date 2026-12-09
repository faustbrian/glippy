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

func TestUnreadTestCaseFieldReportsFieldsNoTestReads(t *testing.T) {
	t.Parallel()

	input := `package sample

import "testing"

func parse(s string) (int, error) { return len(s), nil }

type pointerCase struct{ in, want string }

type mapCase struct {
	in string
	want int
	note string
}

func TestSlice(t *testing.T) {
	tests := []struct {
		name string
		in string
		want int
		assert func(*testing.T)
		skip bool
	}{
		{name: "a", in: "a", want: 1, assert: func(*testing.T) {}},
		{name: "b", in: "bb", want: 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := parse(tt.in); err != nil {
				t.Fatal(err)
			}
		})
	}
	t.Log(len(tests), cap(tests))
}

func TestMap(t *testing.T) {
	var tests = map[string]mapCase{
		"a": {in: "a", want: 1, note: "x"},
	}
	for name, tc := range tests {
		if got, _ := parse(tc.in); got != tc.want {
			t.Errorf("%s", name)
		}
	}
}

func TestPositional(t *testing.T) {
	for _, tc := range [...]*struct {
		in string
		want int
	}{nil, {"a", 1}} {
		tc.want = 2
		_, _ = parse(tc.in)
	}
}

func TestPointers(t *testing.T) {
	for _, tc := range []*pointerCase{&pointerCase{in: "a", want: "c"}} {
		_, _ = parse(tc.in)
	}
}

func TestIndexAndCopy(t *testing.T) {
	cases := []struct {
		in string
		want string
	}{{in: "a", want: "b"}}
	_, _ = parse(cases[0].in)
	for index := range cases {
		t.Log(index)
	}
	for index, _ := range cases {
		t.Log(index)
	}
	for _, tc := range cases {
		copied := tc
		var again = copied
		again = copied
		copied = tc
		_, _ = parse(again.in)
	}
}
`
	result := runUnreadTestCaseField(t, map[string]string{"sample_test.go": input})
	want := []string{"want: 1", "assert:", "note:", "1}", "want: \"c\"", "want: \"b\""}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("unread-test-case-field diagnostics = %#v", diagnostics)
	}
	searchFrom := 0
	for index, diagnostic := range diagnostics {
		start := searchFrom + strings.Index(input[searchFrom:], want[index])
		text := input[diagnostic.Range.Start:diagnostic.Range.End]
		if diagnostic.Range.Start != start || !strings.HasPrefix(want[index], text) {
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
	if diagnostics[0].Message !=
		"field want is set in this case table but never read, so the test never checks it" ||
		diagnostics[0].Help !=
			"compare or use the field in the test, or delete it from the case struct" ||
		len(diagnostics[0].Fixes) != 0 {
		t.Fatalf("unread-test-case-field diagnostic = %#v", diagnostics[0])
	}
}

func TestUnreadTestCaseFieldIgnoresTablesItCannotFollow(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"fmt"
	"testing"
)

type methodCase struct{ in, want string }

func (c methodCase) ok() bool { return c.in == c.want }

type pair struct{ in, want string }

type embeddingCase struct {
	pair
	in string
	_ int
}

var packageTable = []pair{{in: "a", want: "b"}}

func returnedTable() []pair { return []pair{{in: "a", want: "b"}} }

func check(t *testing.T, c pair) {}

func use(...any) {}

func TestEscapes(t *testing.T) {
	for _, c := range []pair{{in: "a", want: "b"}} {
		check(t, c)
	}
	for _, c := range []methodCase{{in: "a", want: "b"}} {
		t.Log(c.in, c.ok())
	}
	for _, c := range []pair{{in: "a", want: "b"}} {
		use(&c, c.in)
	}
	for _, c := range []pair{{in: "a", want: "b"}} {
		t.Log(fmt.Sprint(c))
	}
	tables := []pair{{in: "a", want: "b"}}
	use(tables)
	appended := []pair{{in: "a", want: "b"}}
	appended = append(appended, pair{})
	indexed := []pair{{in: "a", want: "b"}}
	use(indexed[0])
	ranged := []pair{{in: "a", want: "b"}}
	for _, c := range ranged[:] {
		t.Log(c.in)
	}
	var c pair
	for _, c = range []pair{{in: "a", want: "b"}} {
		t.Log(c.in)
	}
	for _, c := range []pair{{in: "a", want: "b"}} {
		var anyCase any = c
		use(anyCase)
	}
	for _, c := range []pair{{in: "a", want: "b"}} {
		first, second := c, c
		use(first.in, second.in)
	}
	for _, c := range []pair{{in: "a", want: "b"}} {
		var holder struct{ value pair }
		holder.value = c
		use(holder)
	}
	for _, c := range []pair{{in: "a", want: "b"}} {
		c := c
		use((c))
	}
	for _, c := range []pair{{in: "a", want: "b"}} {
		packageCopy = c
	}
	rows := []pair{{in: "a", want: "b"}}
	for _, rows = range [][]pair{} {
		use(len(rows))
	}
	arrayTable := [1]pair{{in: "a", want: "b"}}
	seen := map[[1]pair]bool{}
	seen[arrayTable] = true
	for _, c := range []pair{{in: "a", want: "b"}} {
		var x, y = c, c
		use(x.in, y.in)
	}
	for _, tc := range []pair{{in: "a", want: "b"}} {
		pick := func() (c pair) {
			c = tc
			return
		}
		got := pick()
		use(got.in == got.want)
	}
	for _, tc := range []pair{{in: "a", want: "b"}} {
		deferred := func() (c pair) {
			defer func() { c = tc }()
			return pair{}
		}
		got := deferred()
		use(got.in == got.want)
	}
	two, three := []pair{{in: "a", want: "b"}}, 3
	use(two, three)
	var four, five = []pair{{in: "a", want: "b"}}, 5
	use(four, five)
	packageTable = []pair{{in: "a", want: "b"}}
	use([]pair{{in: "a", want: "b"}})
	t.Log(len(packageTable), len(returnedTable()))
}

var packageCopy pair

func TestEmbedded(t *testing.T) {
	for _, tc := range []embeddingCase{{pair{}, "a", 2}} {
		t.Log(tc.in)
	}
}

func TestProductionType(t *testing.T) {
	for _, tc := range []production{{in: "a", unused: 1}} {
		t.Log(tc.in)
	}
}

func TestNotATable(t *testing.T) {
	values := []int{1, 2}
	point := struct{ x int }{x: 1}
	t.Log(values, point.x)
}
`
	result := runUnreadTestCaseField(
		t,
		map[string]string{
			"sample_test.go": input,
			"sample.go": "package sample\n\ntype production struct {\n\tin string\n\tunused int\n}\n\nfunc table() []struct{ in, want string } {\n\treturn []struct{ in, want string }{{in: \"a\", want: \"b\"}}\n}\n",
		},
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("unread-test-case-field diagnostics = %#v", file.Diagnostics)
		}
	}
}

func TestUnreadTestCaseFieldRequiresTypes(t *testing.T) {
	t.Parallel()

	rule := rules.NewUnreadTestCaseFieldRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil) = %#v, %v", findings, err)
	}
}

func runUnreadTestCaseField(t *testing.T, files map[string]string) analysis.PackageResult {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/unreadcase\n\ngo 1.25.0\n",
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
				"unread-test-case-field": rules.SeverityWarn,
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
