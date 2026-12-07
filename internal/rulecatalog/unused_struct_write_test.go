package rulecatalog_test

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

// unusedStructWriteFixture follows the upstream golang.org/x/tools unusedwrite
// testdata. The range-variable and value-receiver writes upstream reports are
// left to suspicious-range and ineffective-value-receiver-assignment.
const unusedStructWriteFixture = `package sample

type T1 struct{ x int }

type T2 struct {
	x int
	y int
}

type T3 struct{ y *T1 }

func BadWrites() {
	var s1 T1
	s1.x = 10

	var s2 [10]int
	s2[1] = 10

	s3 := []T1{T1{x: 100}}
	for i, v := range s3 {
		v.x = i
	}

	type T struct{ x, y int }
	t := new(T)
	if true {
		t = new(T)
	}
	t.x = 1
	print(t.y)
}

func (t T1) ValueReceiverWrite(v T2) {
	t.x = 10
	v.y = 20
}

func (t T1) ValueReceiverIncrement() {
	t.x++
}

func RangeIncrement(s []T1) {
	for _, v := range s {
		v.x++
	}
}

func (t T1) MixedTargets() {
	var local T2
	t.x, local.y = 1, 2
}

func ReusedRangeVariable(s []T1) {
	var v T1
	for _, v = range s {
		v.x = 3
	}
	v = T1{}
	// Upstream counts any other access to v.x in the function as a use, so
	// this write and the one in the loop keep each other alive.
	v.x = 4
}

func WriteAfterRange(s []T2) int {
	n := 0
	var v T2
	for _, v = range s {
		n++
	}
	v.x = 4
	return n
}

func GoodWrites(m map[int]int) {
	m[1] = 10

	var s1 T1
	s1.x = 11
	print(s1.x)

	var s2 [10]int
	s2[1] = 12
	_ = s2[2]

	o := &T2{x: 10, y: 20}
	print(o)

	t1 := &T1{x: 10}
	t2 := &T3{y: t1}
	print(t2)
}

func (t *T1) GoodPointerReceiverWrite(v *T2) {
	t.x = 13
	v.y = 21
	*t = T1{x: 14}
}
`

func TestUnusedStructWriteFollowsUpstream(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/sample\n\ngo 1.25.0\n")
	writeFixture(t, filepath.Join(root, "sample.go"), unusedStructWriteFixture)
	result := runOneRulePackages(t, root, "unused-struct-write")
	if len(result.LoadDiagnostics) != 0 ||
		len(result.SourceProblems) != 0 ||
		len(result.Files) != 1 {
		t.Fatalf("load = %#v", result)
	}
	var got []string
	for _, diagnostic := range result.Files[0].Diagnostics {
		line := 1
		for _, character := range unusedStructWriteFixture[:diagnostic.Range.Start] {
			if character == '\n' {
				line++
			}
		}
		got = append(
			got,
			unusedWriteLine(unusedStructWriteFixture, line) + ": " + diagnostic.Message,
		)
	}
	want := []string{
		"s1.x = 10: unused write to field x",
		"s2[1] = 10: unused write to array index 1:int",
		"v.y = 20: unused write to field y",
		"t.x, local.y = 1, 2: unused write to field y",
		"v.x = 4: unused write to field x",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("diagnostics = %q, want %q", got, want)
	}
}

func TestUnusedStructWriteChecksTestFilesOnlyWithIncludeTests(t *testing.T) {
	t.Parallel()

	for _, includeTests := range []bool{false, true} {
		root := t.TempDir()
		writeFixture(
			t,
			filepath.Join(root, "go.mod"),
			"module example.com/sample\n\ngo 1.25.0\n",
		)
		writeFixture(t, filepath.Join(root, "sample.go"), unusedStructWriteFixture)
		writeFixture(
			t,
			filepath.Join(root, "sample_test.go"),
			"package sample\n\nfunc copyIsolation() {\n\tvar copy T1\n\tcopy.x = 1\n}\n",
		)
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
					"unused-struct-write": rules.SeverityWarn,
				},
				RuleOptions: map[string]rules.OptionSet{
					"unused-struct-write": rules.NewOptionSet(
						map[string]rules.OptionValue{
							"include-tests": rules.BooleanOption(
								includeTests,
							),
						},
					),
				},
				SourceGoVersion: "go1.25",
			},
			analysis.PackageLoadOptions{
				Dir: root,
				Patterns: []string{"."},
				Tests: true,
				ModuleMode: analysis.ModuleReadonly,
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		want := 0
		if includeTests {
			want = 1
		}
		analyzed := false
		for _, file := range result.Files {
			if filepath.Base(file.Path) != "sample_test.go" {
				continue
			}
			analyzed = true
			if len(file.Diagnostics) != want {
				t.Fatalf(
					"include-tests=%v sample_test.go diagnostics = %#v",
					includeTests,
					file.Diagnostics,
				)
			}
		}
		if !analyzed {
			t.Fatalf("include-tests=%v: sample_test.go was not analyzed", includeTests)
		}
	}
}

func TestUnusedStructWriteRuleMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	metadata, found := registry.Metadata("unused-struct-write")
	if !found ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetSuspicious}) ||
		metadata.Requirement != rules.RequireTypes {
		t.Fatalf("unused-struct-write metadata = %#v, found = %v", metadata, found)
	}
}

func unusedWriteLine(content string, line int) string {
	current := 1
	start := 0
	for index, character := range content {
		if character != '\n' {
			continue
		}
		if current == line {
			return unusedWriteTrimTabs(content[start:index])
		}
		current++
		start = index + 1
	}
	return unusedWriteTrimTabs(content[start:])
}

func unusedWriteTrimTabs(text string) string {
	for len(text) > 0 && text[0] == '\t' {
		text = text[1:]
	}
	return text
}
