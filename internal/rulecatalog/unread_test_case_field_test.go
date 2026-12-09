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

type mapCase struct {
	in string
	want int
	note string
}

type returnedCase struct {
	in string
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
}

func TestMap(t *testing.T) {
	tests := map[string]mapCase{
		"a": {in: "a", want: 1, note: "x"},
	}
	build := func() map[string]mapCase { return tests }
	for name, tc := range build() {
		check(t, name, tc)
	}
}

func check(t *testing.T, name string, tc mapCase) {
	if got, _ := parse(tc.in); got != tc.want {
		t.Errorf("%s", name)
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

func returnedCases() []*returnedCase {
	return []*returnedCase{&returnedCase{in: "a", note: "x"}}
}

func TestReturned(t *testing.T) {
	for _, tc := range returnedCases() {
		_, _ = parse(tc.in)
	}
}
`
	result := runUnreadTestCaseField(t, map[string]string{"sample_test.go": input})
	want := []string{"want: 1", "assert:", "note:", "1}", "note:"}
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

func TestUnreadTestCaseFieldIgnoresFieldsThatMayBeRead(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"encoding/json"
	"fmt"
	"sync"
	"testing"
)

type methodCase struct{ in, want string }

func (c methodCase) expected() string { return c.want }

type printedCase struct{ in, want string }

type comparedCase struct{ in, want string }

type interfaceCase struct{ in, want string }

type pairedCase struct{ in, want string }

type mappedCase struct{ in, want string }

type variadicCase struct{ in, want string }

type printlnCase struct{ in, want string }

type sentCase struct{ in, want string }

type innerCase struct{ in, want string }

type wrapper struct{ innerCase }

type base struct{ id int }

type embeddingCase struct {
	base
	in string
	_ int
}

type holder struct{ cases []methodCase }

type treeCase struct {
	in string
	children []treeCase
}

type plannedCase struct{ in, want string }

type rowCase struct{ name, reason string }

type manifest struct{ Rows []rowCase }

type genericCase struct{ in, want string }

type box[T any] struct{ value T }

type pair struct{ value pairedCase }

func use(...any) {}

func spread(cases ...variadicCase) {}

func TestMethod(t *testing.T) {
	tests := []methodCase{{in: "a", want: "a"}}
	tests[0] = methodCase{in: "b", want: "b"}
	h := holder{cases: tests}
	for _, tc := range h.cases {
		got := ""
		got = tc.in
		t.Log(got)
		if tc.in != tc.expected() {
			t.Error(len(tests))
		}
	}
}

func TestHelperRepeatsAnonymousType(t *testing.T) {
	tests := []struct{ in, want string }{{in: "a", want: "a"}}
	for _, tc := range tests {
		verify(t, tc)
	}
}

func verify(t *testing.T, tc struct{ in, want string }) {
	if tc.in != tc.want {
		t.Error("mismatch")
	}
}

func TestEscapes(t *testing.T) {
	for _, tc := range []printedCase{{in: "a", want: "a"}} {
		t.Log(fmt.Sprint(tc))
	}
	for _, tc := range []comparedCase{{in: "a", want: "a"}} {
		if tc == (comparedCase{}) {
			t.Error("empty")
		}
	}
	for _, tc := range []interfaceCase{{in: "a", want: "a"}} {
		var value any = tc
		use(value)
	}
	for _, tc := range []pairedCase{{in: "a", want: "a"}} {
		use(pair{tc}.value.in)
	}
	for _, tc := range []mappedCase{{in: "a", want: "a"}} {
		use(map[string]any{"case": tc})
	}
	for _, tc := range []variadicCase{{in: "a", want: "a"}} {
		spread(tc)
	}
	for _, tc := range []printlnCase{{in: "a", want: "a"}} {
		println(tc.in, &tc)
	}
	cases := make(chan sentCase, 1)
	for _, tc := range []sentCase{{in: "a", want: "a"}} {
		cases <- tc
	}
}

func TestTree(t *testing.T) {
	for _, tc := range []treeCase{{in: "a"}} {
		t.Log(tc.in, len(tc.children))
	}
}

func TestLeavesInsideOtherTypes(t *testing.T) {
	plan := sync.OnceValue(func() []plannedCase { return []plannedCase{{in: "a", want: "a"}} })
	t.Log(len(plan()))
	t.Log(fmt.Sprint(box[[]genericCase]{value: []genericCase{{in: "a", want: "a"}}}))
	encoded, err := json.Marshal(manifest{Rows: []rowCase{{name: "a", reason: "b"}}})
	if err != nil {
		t.Fatal(err, encoded)
	}
}

func TestPromoted(t *testing.T) {
	for _, tc := range []innerCase{{in: "a", want: "a"}} {
		w := wrapper{innerCase: tc}
		if w.in != w.want {
			t.Error("mismatch")
		}
	}
}

func TestEmbedded(t *testing.T) {
	for _, tc := range []embeddingCase{{base{1}, "a", 2}} {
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
			"sample.go": "package sample\n\ntype production struct {\n\tin string\n\tunused int\n}\n\nvar table = []struct{ in, want string }{{in: \"a\", want: \"b\"}}\n",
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
