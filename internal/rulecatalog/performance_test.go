package rulecatalog_test

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

const performanceDefectFixture = `package sample

import (
	"database/sql"
	"io"
	"net/http"
	"regexp"
	"sync"
)

func defects(
	text string,
	writer io.Writer,
	data []byte,
	pool *sync.Pool,
	counts map[string]int,
) {
	for range data { defer func() {}() }
	for range data { regexp.MatchString("constant", text) }
	pool.Put(data)
	for _, runeValue := range []rune(text) { _ = runeValue }
	io.WriteString(writer, string(data))
	key := string(data)
	_ = counts[key]
}

func transfer(tx *sql.Tx) { _, _ = http.Get("https://example.com") }
`

func TestPerformancePresetReportsCredibleCosts(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"io"
	"regexp"
	"sync"
)

const constantPattern = "[a-z]+"

func regex(text string, reader io.RuneReader) {
	regexp.MatchString("outside", text)
	for index := 0; index < 2; index++ {
		regexp.MatchString("inside", text)
		regexp.Match(constantPattern, []byte(text))
	}
	for range []string{text} {
		regexp.MatchReader("inside", reader)
	}
}

func pooling(pool *sync.Pool, bytes []byte) {
	pool.Put(42)
	pool.Put(bytes)
}

func ranges(text string) {
	for range []rune(text) {}
	for _, value := range []rune(text) { _ = value }
}

func writes(writer io.Writer, bytes []byte) {
	for range bytes { defer func() {}() }
	io.WriteString(writer, string(bytes))
}
`
	result := runPerformanceRules(t, input, nil)
	want := map[string]int{
		"defer-in-loop": 1,
		"inefficient-io-string-write": 1,
		"regexp-compile-in-loop": 3,
		"string-range-rune-conversion": 2,
		"sync-pool-non-pointer": 2,
	}
	got := make(map[string]int)
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			got[diagnostic.RuleID]++
		}
	}
	if len(got) != len(want) {
		t.Fatalf("performance diagnostics = %#v, want %#v; result = %#v", got, want, result)
	}
	for ruleID, count := range want {
		if got[ruleID] != count {
			t.Fatalf(
				"%s diagnostic count = %d, want %d; result = %#v",
				ruleID,
				got[ruleID],
				count,
				result,
			)
		}
	}
}

func TestRegexpCompileInLoopIncludesImmediatelyInvokedFunctionLiterals(t *testing.T) {
	t.Parallel()

	input := `package sample

import "regexp"

func run(values []string) {
	for _, value := range values {
		func() { regexp.MatchString("inside", value) }()
	}
}
`
	result := runPerformanceRules(t, input, nil)
	if countPackageDiagnostics(result) != 1 ||
		result.Files[0].Diagnostics[0].RuleID != "regexp-compile-in-loop" {
		t.Fatalf("immediate function literal result = %#v", result)
	}
}

func TestRegexpCompileInLoopSkipsCallsThatLeaveTheLoop(t *testing.T) {
	t.Parallel()

	input := `package sample

import "regexp"

func once(values []string) (bool, error) {
	for _, value := range values {
		if matched, err := regexp.MatchString("return", value); matched {
			return true, err
		}
	}
	for _, value := range values {
		regexp.MatchString("break", value)
		break
	}
	for _, value := range values {
		if value == "" {
			regexp.MatchString("nested break", value)
			break
		}
	}
	for _, value := range values {
		return regexp.MatchString("direct return", value)
	}
	for _, value := range values {
		regexp.MatchString("panic", value)
		panic("stop")
	}
	for _, value := range values {
		{
			regexp.MatchString("block", value)
		}
		value += "!"
		return false, nil
	}
	for _, value := range values {
		func() { regexp.MatchString("closure", value) }()
		break
	}
	for _, value := range values {
		switch any(value).(type) {
		case string:
			regexp.MatchString("type switch", value)
		}
		return false, nil
	}
	for _, value := range values {
		if value == "" {
			value += "!"
		} else {
			regexp.MatchString("else", value)
		}
		break
	}
	for _, value := range values {
		regexp.MatchString("nested loop continue", value)
		for range values {
			continue
		}
		break
	}
	for _, value := range values {
		go regexp.MatchString("go", value)
		break
	}
	for _, value := range values {
		if value == "a" {
			value += "!"
		} else if value == "b" {
			regexp.MatchString("else if", value)
		}
		break
	}
	for _, value := range values {
		select {
		default:
			regexp.MatchString("select return", value)
			return false, nil
		}
	}
	return false, nil
}

func repeated(values []string, labels map[string]bool) {
	for _, value := range values {
		regexp.MatchString("plain", value)
	}
	for _, value := range values {
		regexp.MatchString("continue first", value)
		if value == "" {
			continue
		}
		break
	}
	for _, value := range values {
		if matched, _ := regexp.MatchString("condition", value); matched {
			continue
		}
		break
	}
	for _, value := range values {
		switch value {
		case "x":
			regexp.MatchString("switch break", value)
			break
		}
	}
	for _, value := range values {
		select {
		default:
			regexp.MatchString("select break", value)
			break
		}
	}
outer:
	for _, value := range values {
		regexp.MatchString("labeled", value)
		break outer
	}
	for _, value := range values {
		regexp.MatchString("goto", value)
		goto done
	}
done:
	for _, value := range values {
		if value == "" {
			regexp.MatchString("conditional exit", value)
		}
		if labels[value] {
			break
		}
	}
	for _, value := range values {
		for range values {
			continue
		}
		regexp.MatchString("inner continue", value)
		for range values {
			continue
		}
		if value == "" {
			continue
		}
		return
	}
	for _, value := range values {
		if value == "" {
			regexp.MatchString("nested continue", value)
			if value == "x" {
				continue
			}
		}
		break
	}
	for _, value := range values {
	mark:
		switch value {
		default:
			regexp.MatchString("labeled switch", value)
			break mark
		}
		return
	}
	for _, value := range values {
		switch value {
		case "a":
			regexp.MatchString("fallthrough", value)
			fallthrough
		case "b":
			continue
		}
		return
	}
	for range values {
		for _, value := range values {
			regexp.MatchString("double nest break", value)
			break
		}
	}
	for range values {
		func() {
			for _, value := range values {
				regexp.MatchString("closure return", value)
				return
			}
		}()
	}
	for index := 0; index < len(values); regexp.MatchString("post", values[index]) {
		break
	}
}
`
	result := runPerformanceRules(t, input, nil)
	want := []string{
		`regexp.MatchString("return", value)`,
		`regexp.MatchString("plain", value)`,
		`regexp.MatchString("continue first", value)`,
		`regexp.MatchString("condition", value)`,
		`regexp.MatchString("switch break", value)`,
		`regexp.MatchString("select break", value)`,
		`regexp.MatchString("labeled", value)`,
		`regexp.MatchString("goto", value)`,
		`regexp.MatchString("conditional exit", value)`,
		`regexp.MatchString("inner continue", value)`,
		`regexp.MatchString("nested continue", value)`,
		`regexp.MatchString("labeled switch", value)`,
		`regexp.MatchString("fallthrough", value)`,
		`regexp.MatchString("double nest break", value)`,
		`regexp.MatchString("closure return", value)`,
		`regexp.MatchString("post", values[index])`,
	}
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != len(want) {
		t.Fatalf("regexp exit-path result = %#v", result)
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		start := strings.Index(input, want[index])
		if diagnostic.RuleID != "regexp-compile-in-loop" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(want[index]) {
			t.Fatalf("regexp exit-path diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestPerformancePresetExcludesNearbyCodeWithoutTheCostContract(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"io"
	"regexp"
	"sync"
)

type customPool struct{}
func (*customPool) Put(any) {}

func writeString(io.Writer, string) {}

func valid(
	pattern string,
	text string,
	writer io.Writer,
	bytes []byte,
	runes []rune,
	pool *sync.Pool,
	custom *customPool,
	value any,
) {
	regexp.MatchString("outside", text)
	for range []string{text} {
		regexp.MatchString(pattern, text)
	}
	pointer := new(int)
	pool.Put(pointer)
	pool.Put(map[string]int{})
	pool.Put(make(chan int))
	pool.Put(func() {})
	pool.Put(value)
	pool.Put(nil)
	custom.Put(42)
	for index, runeValue := range []rune(text) { _, _ = index, runeValue }
	for _, runeValue := range runes { _ = runeValue }
	io.WriteString(writer, text)
	io.WriteString(writer, string(runes))
	writeString(writer, string(bytes))
}
`
	result := runPerformanceRules(t, input, nil)
	if countPackageDiagnostics(result) != 0 {
		t.Fatalf("nearby performance result = %#v", result)
	}
}

func TestPerformanceRulesExposeStableMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	for _, ruleID := range performanceRuleIDs() {
		metadata, found := registry.Metadata(ruleID)
		if !found {
			t.Fatalf("missing performance rule %q", ruleID)
		}
		wantPresets := []rules.Preset{rules.PresetPerformance}
		wantRequirement := rules.RequireTypes
		wantCategories := []rules.Category{rules.CategoryPerformance}
		if ruleID == "defer-in-loop" {
			wantPresets = []rules.Preset{
				rules.PresetSuspicious,
				rules.PresetPerformance,
			}
			wantRequirement = rules.RequireSyntax
			wantCategories = []rules.Category{
				rules.CategorySafety,
				rules.CategorySuspicious,
				rules.CategoryPerformance,
			}
		}
		if ruleID == "map-key-conversion-not-inlined" {
			wantRequirement = rules.RequireSSA
		}
		if ruleID == "network-call-in-transaction" {
			wantRequirement = rules.RequireControlFlow
			wantCategories = []rules.Category{
				rules.CategoryPerformance,
				rules.CategoryCorrectness,
			}
		}
		if metadata.DefaultSeverity != rules.SeverityWarn ||
			!slices.Equal(metadata.Presets, wantPresets) ||
			metadata.MinimumGoVersion != "1.25" ||
			metadata.Requirement != wantRequirement ||
			metadata.RunOnGenerated ||
			metadata.RunDespiteTypeErrors ||
			!slices.Equal(metadata.Categories, wantCategories) ||
			len(metadata.Fixes) != 0 ||
			len(metadata.Examples) == 0 ||
			len(metadata.KnownLimitations) == 0 {
			t.Fatalf("%s metadata = %#v", ruleID, metadata)
		}
	}
}

func TestPerformanceRulesReportExactRangesWithoutFixes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		id string
		input string
		want string
	}{
		{
			id: "regexp-compile-in-loop",
			input: "package sample\nimport \"regexp\"\nfunc run(text string) { for { regexp.MatchString(\"x\", text) } }\n",
			want: "regexp.MatchString(\"x\", text)",
		},
		{
			id: "sync-pool-non-pointer",
			input: "package sample\nimport \"sync\"\nfunc run(pool *sync.Pool) { pool.Put(42) }\n",
			want: "42",
		},
		{
			id: "string-range-rune-conversion",
			input: "package sample\nfunc run(text string) { for _, value := range []rune(text) { _ = value } }\n",
			want: "[]rune(text)",
		},
		{
			id: "inefficient-io-string-write",
			input: "package sample\nimport \"io\"\nfunc run(writer io.Writer, data []byte) { io.WriteString(writer, string(data)) }\n",
			want: "string(data)",
		},
	}
	for _, test := range tests {
		test := test
		t.Run(
			test.id,
			func(t *testing.T) {
				t.Parallel()
				result := runPerformanceRules(t, test.input, nil)
				assertRuleRanges(
					t,
					test.input,
					result,
					test.id,
					test.id,
					[]string{test.want},
				)
				if len(result.Files[0].Diagnostics[0].Fixes) != 0 {
					t.Fatalf("%s unexpectedly offered a fix", test.id)
				}
			},
		)
	}
}

func TestPerformanceRulesHonorSharedPoliciesAndSourceVersions(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/performancepolicy\n\ngo 1.26.0\n",
	)
	suppressionHeader := ""
	for _, ruleID := range performanceRuleIDs() {
		suppressionHeader += "//glippy:ignore-file " +
			ruleID +
			" -- performance policy fixture\n"
	}
	suppressedPath := filepath.Join(root, "suppressed", "sample.go")
	generatedPath := filepath.Join(root, "generated", "sample.go")
	invalidPath := filepath.Join(root, "invalid", "sample.go")
	writeFixture(t, suppressedPath, suppressionHeader + performanceDefectFixture)
	writeFixture(
		t,
		generatedPath,
		"// Code generated by fixture. DO NOT EDIT.\n" + performanceDefectFixture,
	)
	writeFixture(t, invalidPath, performanceDefectFixture + "\nvar invalid string = 1\n")

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := runFixturePackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{rules.PresetPerformance},
			SourceGoVersion: "go1.26",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 3 || len(result.LoadDiagnostics) == 0 {
		t.Fatalf("performance policy result = %#v", result)
	}
	for _, file := range result.Files {
		switch file.Path {
		case suppressedPath:
			if len(file.Diagnostics) != 0 ||
				len(file.Suppressed) != len(performanceRuleIDs()) {
				t.Fatalf("suppressed performance result = %#v", file)
			}
		case generatedPath:
			if len(file.Diagnostics) != 0 || len(file.Suppressed) != 0 {
				t.Fatalf("excluded performance result = %#v", file)
			}
		case invalidPath:
			if len(file.Diagnostics) != 1 ||
				file.Diagnostics[0].RuleID != "defer-in-loop" ||
				len(file.Suppressed) != 0 {
				t.Fatalf("type-error performance result = %#v", file)
			}
		default:
			t.Fatalf("unexpected performance policy path %q", file.Path)
		}
	}

	selection, err := registry.ResolveOptions(
		rules.ResolveOptions{
			Presets: []rules.Preset{rules.PresetPerformance},
			SourceGoVersion: "go1.24",
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	// time-after-in-loop runs from Go 1.21, so it can explain the timer
	// behaviour of modules before Go 1.23.
	if len(selection) != 1 || selection[0].ID != "time-after-in-loop" {
		t.Fatalf("pre-minimum performance selection = %#v", selection)
	}
	selection, err = registry.ResolveOptions(
		rules.ResolveOptions{
			Presets: []rules.Preset{rules.PresetPerformance},
			SourceGoVersion: "go1.25",
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	selected := make([]string, 0, len(selection))
	for _, rule := range selection {
		selected = append(selected, rule.ID)
	}
	var wantSelected []string
	for _, ruleID := range registry.IDs() {
		metadata, _ := registry.Metadata(ruleID)
		if slices.Contains(metadata.Presets, rules.PresetPerformance) {
			wantSelected = append(wantSelected, ruleID)
		}
	}
	slices.Sort(selected)
	slices.Sort(wantSelected)
	if !slices.Equal(selected, wantSelected) {
		t.Fatalf("minimum-version performance selection = %v", selected)
	}
}

func BenchmarkPerformanceRulesPackageAnalysis(b *testing.B) {
	root := b.TempDir()
	writeFixture(
		b,
		filepath.Join(root, "go.mod"),
		"module example.com/performancebenchmark\n\ngo 1.26.0\n",
	)
	writeFixture(b, filepath.Join(root, "sample.go"), performanceDefectFixture)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		b.Fatal(err)
	}
	for _, ruleID := range performanceRuleIDs() {
		ruleID := ruleID
		if ruleID == "defer-in-loop" {
			file, loadErr := source.Load(
				filepath.Join(root, "sample.go"),
				[]byte(performanceDefectFixture),
			)
			if loadErr != nil {
				b.Fatal(loadErr)
			}
			b.Run(
				ruleID,
				func(b *testing.B) {
					options := analysis.RunOptions{
						Presets: []rules.Preset{},
						Overrides: map[string]rules.Severity{
							ruleID: rules.SeverityWarn,
						},
						SourceGoVersion: "go1.26",
					}
					b.ResetTimer()
					for range b.N {
						result, runErr := runFixtureFile(
							context.Background(),
							file,
							registry,
							options,
						)
						if runErr != nil || len(result.Diagnostics) != 1 {
							b.Fatalf(
								"benchmark result = %#v, error = %v",
								result,
								runErr,
							)
						}
					}
				},
			)
			continue
		}
		b.Run(
			ruleID,
			func(b *testing.B) {
				benchmarkPackageRuns(
					b,
					registry,
					analysis.RunOptions{
						Presets: []rules.Preset{},
						Overrides: map[string]rules.Severity{
							ruleID: rules.SeverityWarn,
						},
						SourceGoVersion: "go1.26",
					},
					analysis.PackageLoadOptions{
						Dir: root,
						Patterns: []string{"."},
						ModuleMode: analysis.ModuleReadonly,
					},
					1,
				)
			},
		)
	}
}

func performanceRuleIDs() []string {
	return []string{
		"defer-in-loop",
		"inefficient-io-string-write",
		"map-key-conversion-not-inlined",
		"network-call-in-transaction",
		"regexp-compile-in-loop",
		"string-range-rune-conversion",
		"sync-pool-non-pointer",
	}
}

func runPerformanceRules(
	t *testing.T,
	input string,
	overrides map[string]rules.Severity,
) analysis.PackageResult {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/performance\n\ngo 1.26.0\n",
	)
	writeFixture(t, filepath.Join(root, "sample.go"), input)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := runFixturePackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{rules.PresetPerformance},
			Overrides: overrides,
			SourceGoVersion: "go1.26",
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

func TestStringRangeRuneConversionFollowsRangeOnlyVariablesAndTypeParameters(t *testing.T) {
	t.Parallel()

	input := `package sample

type String string

func built(s string) {
	x := []rune(s)
	for _, r := range x {
		println(r)
	}
}

func reused(s string) {
	y := []rune(s)
	for _, r := range y {
		println(r)
	}
	println(y[0])
}

func reassigned(s string) {
	z := []rune(s)
	z = []rune("other")
	for _, r := range z {
		println(r)
	}
}

func pair(s string) {
	a, b := []rune(s), 1
	for _, r := range a {
		println(r, b)
	}
}

func fromBytes(data []byte) {
	c := []rune(string(data))
	for _, r := range c {
		println(r)
	}
}

func notRunes(s string) {
	d := []byte(s)
	for _, r := range d {
		println(r)
	}
}

func declared(s string) {
	var e = []rune(s)
	for _, r := range e {
		println(r)
	}
}

func parameter(f []rune) {
	for _, r := range f {
		println(r)
	}
}

func named(s String) {
	for _, r := range []rune(s) {
		println(r)
	}
}

func generic[T string](x T) {
	for _, c := range []rune(x) {
		println(c)
	}
}

func genericTarget[T1 string, T2 []rune](x T1) {
	for _, c := range T2(x) {
		println(c)
	}
}

func mixed[T ~string | ~[]rune](x T) {
	for _, c := range []rune(x) {
		println(c)
	}
}

func tupled(s string) {
	h, _ := runesAndCount(s)
	for _, r := range h {
		println(r)
	}
}

func runesAndCount(s string) ([]rune, int) { return []rune(s), len(s) }

var global = []rune("g")

func packageLevel() {
	for _, r := range global {
		println(r)
	}
}
`
	result := runPerformanceRules(
		t,
		input,
		map[string]rules.Severity{"string-range-rune-conversion": rules.SeverityWarn},
	)
	want := []string{"x", "a", "c", "e", "[]rune(s)", "[]rune(x)", "T2(x)"}
	got := make([]string, 0)
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			got = append(got, input[diagnostic.Range.Start:diagnostic.Range.End])
		}
	}
	if !slices.Equal(got, want) {
		t.Fatalf("string range rune conversion = %q, want %q", got, want)
	}
}
