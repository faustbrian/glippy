package rulecatalog_test

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestIndexAtLengthReportsLengthIndex(t *testing.T) {
	t.Parallel()

	input := `package sample

type holder struct{ items []int }

type cell struct{ x, y int }

func makeSlice() []int { return nil }

func bad(xs []int, ys []string, s string, h holder, grid map[cell][]int) {
	_ = xs[len(xs)]
	_ = ys[len((ys))]
	_ = s[len(s)]
	_ = h.items[len(h.items)]
	_ = grid[cell{1, 2}][len(grid[cell{1, 2}])]
	xs[len(xs)] = 1
}

func good(xs []int, ys []string, arr [4]int, m map[int]int, other []int) {
	_ = xs[len(xs)-1]
	_ = ys[len(ys)-1]
	_ = makeSlice()[len(makeSlice())]
	_ = m[len(m)]
	_ = arr[len(arr)-1]
	_ = xs[len(other)]
	_ = xs[cap(xs)-1]
}

func generic[S ~[]int](values S) int { return values[len(values)] }
`
	result := runRulesOnSource(t, input, "index-at-length")
	assertRuleRanges(
		t,
		input,
		result,
		"index-at-length",
		"index-at-length",
		[]string{
			"xs[len(xs)]",
			"ys[len((ys))]",
			"s[len(s)]",
			"h.items[len(h.items)]",
			"grid[cell{1, 2}][len(grid[cell{1, 2}])]",
			"xs[len(xs)]",
		},
	)
}

func TestDuplicateCallArgumentReportsRepeatedArguments(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"bytes"
	"cmp"
	"go/types"
	"image"
	"image/draw"
	"maps"
	"math"
	"reflect"
	"slices"
	"strings"
	"time"
)

type value struct{ n int }

func (v value) Equal(other value) bool { return v.n == other.n }
func (v value) Less(other value) bool  { return v.n < other.n }

func pick() string { return "" }

func bad(a, b []byte, s, t string, x, y int, m map[string]int, v value, ty types.Type, at time.Time) {
	copy(a, a)
	_ = cmp.Compare(x, x)
	_ = maps.Equal(m, m)
	_ = math.Max(1.5, 1.5)
	_ = reflect.DeepEqual(a, a)
	_ = slices.Equal(a, a)
	_ = strings.HasPrefix(s, s)
	_ = strings.Replace(s, t, t, -1)
	_ = strings.ReplaceAll(s, t, t)
	_ = bytes.Equal(a, a)
	_ = bytes.SplitN(a, a, 2)
	_ = types.Identical(ty, ty)
	_ = v.Equal(v)
	_ = at.Compare(at)
	_ = slices.Equal([]int{1}, []int{1})
}

func good(a, b []byte, s, t string, x, y int, v, w value) {
	copy(a, b)
	_ = cmp.Compare(x, y)
	_ = strings.HasPrefix(s, t)
	_ = strings.Replace(s, s, t, -1)
	_ = strings.HasPrefix(pick(), pick())
	_ = v.Equal(w)
	_ = v.Less(v)
	_ = append(a, a...)
	compare := strings.Compare
	_ = compare(s, s)
}

func literals() {
	_ = maps.Equal(map[string]int{"a": 1}, map[string]int{"b": 2})
}

func scroll(img draw.Image, r image.Rectangle) {
	draw.Draw(img, r, img, image.Point{X: 0, Y: 1}, draw.Src)
}
`
	result := runRulesOnSource(t, input, "duplicate-call-argument")
	assertRuleRanges(
		t,
		input,
		result,
		"duplicate-call-argument",
		"duplicate-call-argument",
		[]string{
			"copy(a, a)",
			"cmp.Compare(x, x)",
			"maps.Equal(m, m)",
			"math.Max(1.5, 1.5)",
			"reflect.DeepEqual(a, a)",
			"slices.Equal(a, a)",
			"strings.HasPrefix(s, s)",
			"strings.Replace(s, t, t, -1)",
			"strings.ReplaceAll(s, t, t)",
			"bytes.Equal(a, a)",
			"bytes.SplitN(a, a, 2)",
			"types.Identical(ty, ty)",
			"v.Equal(v)",
			"at.Compare(at)",
			"slices.Equal([]int{1}, []int{1})",
		},
	)
	if !strings.Contains(result.Files[0].Diagnostics[0].Message, "copy") ||
		!strings.Contains(result.Files[0].Diagnostics[1].Message, "cmp.Compare") {
		t.Fatalf("duplicate-call-argument messages = %#v", result.Files[0].Diagnostics)
	}
}

func TestSuspiciousMapLiteralKeyReportsStraySpacesAndRepeats(t *testing.T) {
	t.Parallel()

	input := `package sample

type label string

type entry struct{ name string }

func bad(e, f entry) {
	_ = map[string]int{"foo": 1, "bar ": 2}
	_ = map[label]int{" baz": 1, "qux": 2}
	_ = map[string]int{e.name: 1, f.name: 2, e.name: 3}
}

func good(e entry, k string) {
	_ = map[string]int{"bar ": 1}
	_ = map[string]int{"a b": 1, "c": 2}
	_ = map[string]int{"a ": 1, "b ": 2}
	_ = map[string]int{" ": 1, "x ": 2}
	_ = map[string]int{"pad  ": 1, "x": 2}
	_ = map[int]string{1: "a ", 2: "b"}
	_ = map[string]int{k: 1, e.name: 2}
	_ = map[string]int{"x": 1, ` +
		"`y `" +
		`: 2, "z ": 3}
	_ = []string{"a ", "b"}
	_ = map[string]int{" both ": 1, "x": 2}
	_ = map[string]int{string([]byte{'a'}): 1, string([]byte{'b'}): 2}
}

func generic[K ~string]() { _ = map[K]int{"a ": 1, "b": 2} }
`
	result := runRulesOnSource(t, input, "suspicious-map-literal-key")
	diagnostics := result.Files[0].Diagnostics
	want := []struct {
		text string
		key string
	}{{`"bar "`, "stray-space"}, {`" baz"`, "stray-space"}, {"e.name", "repeated-key"}}
	if len(diagnostics) != len(want) {
		t.Fatalf("suspicious-map-literal-key = %#v", diagnostics)
	}
	searchFrom := 0
	for index, diagnostic := range diagnostics {
		anchor := want[index].text
		if index == 2 {
			anchor = "e.name: 3"
		}
		relative := strings.Index(input[searchFrom:], anchor)
		start := searchFrom + relative
		if relative < 0 ||
			diagnostic.RuleID != "suspicious-map-literal-key" ||
			diagnostic.MessageKey != want[index].key ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(want[index].text) {
			t.Fatalf("diagnostic[%d] = %#v", index, diagnostic)
		}
		searchFrom = start + len(want[index].text)
	}
}

func TestInvalidFlagNameReportsUnusableNames(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"flag"
	"time"
)

const dashed = "-dashed"

type other struct{}

func (other) Bool(name string, value bool, usage string) *bool { return nil }

func bad(set *flag.FlagSet, target *string, value flag.Value) {
	_ = flag.Bool("-verbose", false, "u")
	_ = flag.String("", "d", "u")
	_ = flag.Int("count=1", 0, "")
	_ = flag.Duration("wait time", time.Second, "")
	flag.StringVar(target, dashed, "", "")
	_ = set.Uint64(" spaced", 0, "")
	set.Var(value, "-v", "")
	flag.Func("a=b", "", func(string) error { return nil })
}

func good(set *flag.FlagSet, target *string, name string, o other) {
	_ = flag.Bool("verbose", false, "")
	flag.StringVar(target, "name", "-default", "use - here")
	_ = flag.String(name, "", "")
	_ = set.Int("count", 0, "")
	_ = o.Bool("-x", false, "")
	_ = flag.Lookup("-x")
}
`
	result := runRulesOnSource(t, input, "invalid-flag-name")
	assertRuleRanges(
		t,
		input,
		result,
		"invalid-flag-name",
		"invalid-flag-name",
		[]string{
			`"-verbose"`,
			`""`,
			`"count=1"`,
			`"wait time"`,
			"dashed",
			`" spaced"`,
			`"-v"`,
			`"a=b"`,
		},
	)
	messages := []string{
		"starts with a hyphen",
		"is empty",
		"contains =",
		"contains whitespace, so it can only be set by quoting",
	}
	for index, message := range messages {
		if !strings.Contains(result.Files[0].Diagnostics[index].Message, message) {
			t.Fatalf(
				"invalid-flag-name message[%d] = %q",
				index,
				result.Files[0].Diagnostics[index].Message,
			)
		}
	}
}

func TestGocriticDefectRulesInTestFiles(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/rules\n\ngo 1.25.0\n")
	writeFixture(t, filepath.Join(root, "sample.go"), "package sample\n")
	input := `package sample

import (
	"bytes"
	"reflect"
	"time"
)

type testCase struct{ name string }

func reflexive(at time.Time, got []byte, tc testCase) {
	_ = at.Equal(at)
	_ = at.Compare(at)
	_ = map[string]int{"trim ": 1, "x": 2}
	_ = reflect.DeepEqual(got, got)
	_ = bytes.Equal(got, got)
	_ = map[string]int{tc.name: 1, tc.name: 2}
}
`
	writeFixture(t, filepath.Join(root, "sample_test.go"), input)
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
				"duplicate-call-argument": rules.SeverityWarn,
				"suspicious-map-literal-key": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			ModuleMode: analysis.ModuleReadonly,
			Tests: true,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, 0)
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			got = append(
				got,
				diagnostic.RuleID +
					" " +
					input[diagnostic.Range.Start:diagnostic.Range.End],
			)
		}
	}
	want := []string{
		"duplicate-call-argument reflect.DeepEqual(got, got)",
		"duplicate-call-argument bytes.Equal(got, got)",
		"suspicious-map-literal-key tc.name",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("test file diagnostics = %#v", got)
	}
}

func TestGocriticDefectRulesMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	for id, interest := range
		map[string]rules.NodeKind{
			"index-at-length": rules.NodeIndexExpr,
			"duplicate-call-argument": rules.NodeCallExpr,
			"suspicious-map-literal-key": rules.NodeCompositeLit,
			"invalid-flag-name": rules.NodeCallExpr,
		} {
		metadata, found := registry.Metadata(id)
		if !found ||
			metadata.DefaultSeverity != rules.SeverityWarn ||
			!reflect.DeepEqual(
				metadata.Presets,
				[]rules.Preset{rules.PresetSuspicious},
			) ||
			metadata.Requirement != rules.RequireTypes ||
			!reflect.DeepEqual(metadata.NodeInterests, []rules.NodeKind{interest}) ||
			metadata.RunOnGenerated ||
			metadata.RunDespiteTypeErrors ||
			len(metadata.Fixes) != 0 {
			t.Fatalf("%s metadata = %#v, found = %v", id, metadata, found)
		}
	}
}
