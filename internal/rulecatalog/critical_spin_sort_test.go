package rulecatalog_test

import (
	"context"
	"go/ast"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

var criticalSpinSortRuleIDs = []string{
	"empty-critical-section",
	"empty-spin-loop",
	"ineffective-sort-conversion",
}

func TestEmptyCriticalSectionReportsStaticcheckPositives(t *testing.T) {
	t.Parallel()

	// Staticcheck's SA2001 fixture, followed by near misses.
	input := `package sample

import "sync"

func fn1() {
	var x sync.Mutex
	x.Lock()
	x.Unlock()
}

func fn2() {
	x := struct {
		m1 struct {
			m2 sync.Mutex
		}
	}{}

	x.m1.m2.Lock()
	x.m1.m2.Unlock()
}

func fn3() {
	var x sync.RWMutex
	x.Lock()
	x.Unlock()

	x.RLock()
	x.RUnlock()

	x.Lock()
	defer x.Unlock()
}

func fn4() {
	x := struct {
		m func() *sync.Mutex
	}{
		m: func() *sync.Mutex {
			return new(sync.Mutex)
		},
	}

	x.m().Lock()
	x.m().Unlock()
}

func fn5() {
	i := 0
	var x sync.Mutex
	x.Lock()
	i++
	x.Unlock()
}

func fn6() {
	x := &sync.Mutex{}
	x.Lock()
	x.Unlock()
}

func fn7() {
	x := &struct {
		sync.Mutex
	}{}

	x.Lock()
	x.Unlock()
}

func fn8() {
	var x sync.Locker
	x = new(sync.Mutex)

	x.Lock()
	x.Unlock()
}

func fn9() {
	x := &struct {
		sync.Locker
	}{&sync.Mutex{}}
	x.Lock()
	x.Unlock()
}

type T struct{}

func (T) Lock() int { return 0 }
func (T) Unlock()   {}

func fn10() {
	var t T
	t.Lock()
	t.Unlock()
}

type hooks struct{ Lock, Unlock func() }

type counted struct{}

func (counted) Lock(int) {}
func (counted) Unlock()  {}

type guard struct {
	id int
	sync.Mutex
}

func nearMisses(a, b *sync.Mutex, rw *sync.RWMutex, f func(), done chan int, h hooks) {
	<-done
	h.Lock()
	h.Unlock()
	var c counted
	c.Lock(1)
	c.Unlock()
	(&guard{id: 1}).Lock()
	(&guard{id: 2}).Unlock()
	a.Lock()
	b.Unlock()
	rw.RLock()
	rw.Unlock()
	rw.Unlock()
	rw.Lock()
	a.Lock()
	;
	a.Unlock()
	f()
	(a.Lock)()
	a.Unlock()
}
`
	result := runOnePedanticRule(t, "empty-critical-section", input)
	// Staticcheck reports these lines of its fixture.
	assertRuleLines(
		t,
		input,
		result,
		"empty-critical-section",
		[]int{8, 19, 25, 28, 44, 58, 67, 75, 83},
	)
	for index, diagnostic := range result.Files[0].Diagnostics {
		text := input[diagnostic.Range.Start:diagnostic.Range.End]
		if diagnostic.Message != "empty critical section" ||
			diagnostic.Help !=
				"defer the unlock, or explain in a comment why the lock is released at once" ||
			!strings.HasSuffix(text, "Unlock()") {
			t.Fatalf("empty-critical-section diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

// assertRuleLines checks that a rule reports exactly the given 1-based lines
// of a single-file fixture, in order, each with the rule as message key.
func assertRuleLines(
	t *testing.T,
	input string,
	result analysis.PackageResult,
	ruleID string,
	lines []int,
) {
	t.Helper()
	if len(result.Files) != 1 {
		t.Fatalf("%s result = %#v", ruleID, result)
	}
	got := make([]int, 0, len(result.Files[0].Diagnostics))
	for _, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.RuleID != ruleID || diagnostic.MessageKey != ruleID {
			t.Fatalf("%s diagnostic = %#v", ruleID, diagnostic)
		}
		got = append(got, strings.Count(input[:diagnostic.Range.Start], "\n") + 1)
	}
	if !reflect.DeepEqual(got, lines) {
		t.Fatalf("%s lines = %v, want %v", ruleID, got, lines)
	}
}

func TestEmptySpinLoopReportsStaticcheckPositives(t *testing.T) {
	t.Parallel()

	// Staticcheck's SA5002 fixture, followed by near misses.
	input := `package sample

func fn2() bool { return true }

func fn() {
	for {
	}

	for fn2() {
	}

	for {
		break
	}

	for true {
	}

	x := true
	for x {
	}

	x = false
	for x {
	}

	for false {
	}

	false := true
	for false {
	}
}

type state struct{ ready bool }

const off = false

func nearMisses(s *state, ch chan bool, values []int, p *int) {
	for !s.ready || values[0] > 0 {
	}
	for <-ch {
	}
	for &s.ready == nil {
	}
	for bool(s.ready) {
	}
	for func() bool { return s.ready }() {
	}
	for off {
	}
	for i := 0; i < 1; {
	}
	for ; s.ready; s.ready = false {
	}
	for *p > 0 {
	}
	for []func(){func() { s.ready = true }}[0] == nil {
	}
}
`
	result := runOnePedanticRule(t, "empty-spin-loop", input)
	// Staticcheck reports lines 6, 16, 20, 24 and 31, all but the first
	// twice; the last two lines are the rule's own positives.
	assertRuleLines(t, input, result, "empty-spin-loop", []int{6, 16, 20, 24, 31, 40, 56, 58})
	spin := "this loop will spin, using 100% CPU"
	condition := "loop condition never changes or has a race condition, and " + spin
	want := []struct {
		text, message string
	}{
		{"for", spin},
		{"for true", condition},
		{"for x", condition},
		{"for x", condition},
		{"for false", condition},
		{"for !s.ready || values[0] > 0", condition},
		{"for *p > 0", condition},
		{"for []func(){func() { s.ready = true }}[0] == nil", condition},
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if input[diagnostic.Range.Start:diagnostic.Range.End] != want[index].text ||
			diagnostic.Message != want[index].message ||
			diagnostic.Help !=
				"block on a channel, a sync primitive, or select {} instead of spinning" {
			t.Fatalf("empty-spin-loop diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestIneffectiveSortConversionReportsStaticcheckPositivesWithSuggestions(t *testing.T) {
	t.Parallel()

	// Staticcheck's two SA4029 fixtures, followed by near misses.
	input := `package sample

import (
	"sort"
	sorting "sort"
	. "sort"
)

func fn() {
	var a []string
	var b []float64
	var c sort.StringSlice

	a = sort.StringSlice(a)
	b = sort.Float64Slice(b)
	c = sort.StringSlice(c)
}

func fn9() {
	type Strings = []string
	var d Strings

	d = sort.StringSlice(d)
}

func clean(values []string) []string { return values }

type SS = sort.StringSlice

type names []string

func nearMisses(a []string, b []string, n []int, m map[string][]string) {
	n = sorting.IntSlice(n)
	a = StringSlice(a)
	a = (sort.StringSlice)(a)
	(a) = sort.StringSlice((a))
	a = SS(a)
	a = sort.StringSlice(a /* keep */)
	a = sort.StringSlice(b)
	a, b = sort.StringSlice(a), b
	o := sort.IntSlice(n)
	_ = o
	m["x"] = sort.StringSlice(m["x"])
	a = []string(sort.StringSlice(a))
	a = clean(a)
	a = names(a)
	a = []string(a)
	a = b
	var it sort.Interface
	it = sort.Interface(it)
	_ = sort.Sort
}
`
	result := runOnePedanticRule(t, "ineffective-sort-conversion", input)
	want := []struct {
		text, typeName, function, fix string
	}{
		{"a = sort.StringSlice(a)", "StringSlice", "Strings", "sort.Strings(a)"},
		{"b = sort.Float64Slice(b)", "Float64Slice", "Float64s", "sort.Float64s(b)"},
		{"d = sort.StringSlice(d)", "StringSlice", "Strings", "sort.Strings(d)"},
		{"n = sorting.IntSlice(n)", "IntSlice", "Ints", "sorting.Ints(n)"},
		{"a = StringSlice(a)", "StringSlice", "Strings", ""},
		{"a = (sort.StringSlice)(a)", "StringSlice", "Strings", "sort.Strings(a)"},
		{"(a) = sort.StringSlice((a))", "StringSlice", "Strings", "sort.Strings(a)"},
		{"a = SS(a)", "StringSlice", "Strings", ""},
		{"a = sort.StringSlice(a /* keep */)", "StringSlice", "Strings", ""},
	}
	assertRuleLines(
		t,
		input,
		result,
		"ineffective-sort-conversion",
		[]int{14, 15, 23, 33, 34, 35, 36, 37, 38},
	)
	for index, diagnostic := range result.Files[0].Diagnostics {
		text := input[diagnostic.Range.Start:diagnostic.Range.End]
		_, argument, _ := strings.Cut(text, " = ")
		argument = strings.Replace(argument, " /* keep */", "", 1)
		message := "sort." +
			want[index].typeName +
			" is a type, not a function, and " +
			argument +
			" doesn't sort your values; consider using sort." +
			want[index].function +
			" instead"
		variable := strings.TrimPrefix(text, "(")[:1]
		help := "call sort." + want[index].function + "(" + variable + ") to sort the slice"
		if text != want[index].text ||
			diagnostic.Message != message ||
			diagnostic.Help != help {
			t.Fatalf(
				"ineffective-sort-conversion diagnostic[%d] = %#v",
				index,
				diagnostic,
			)
		}
		fixes := diagnostic.Fixes
		if want[index].fix == "" {
			if len(fixes) != 0 {
				t.Fatalf(
					"ineffective-sort-conversion diagnostic[%d] fixes = %#v",
					index,
					fixes,
				)
			}
			continue
		}
		if len(fixes) != 1 ||
			fixes[0].Name != "call-sort-function" ||
			fixes[0].Safety != rules.FixSuggestion ||
			len(fixes[0].Edits) != 1 ||
			fixes[0].Edits[0].Range != diagnostic.Range ||
			fixes[0].Edits[0].NewText != want[index].fix {
			t.Fatalf(
				"ineffective-sort-conversion diagnostic[%d] fixes = %#v",
				index,
				fixes,
			)
		}
	}
}

func TestCriticalSpinSortRulesHonorSuppressionsGeneratedFilesAndTypeErrors(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/criticalspinsort\n\ngo 1.25.0\n",
	)
	body := `
import (
	"sort"
	"sync"
)

func calls(mu *sync.Mutex, names []string) {
	mu.Lock()
	mu.Unlock()
	for {
	}
	names = sort.StringSlice(names)
}
`
	suppressed := strings.
		NewReplacer(
			"\n\tmu.Unlock()",
			"\n\t//glippy:ignore empty-critical-section -- fixture\n\tmu.Unlock()",
			"\n\tfor {",
			"\n\t//glippy:ignore empty-spin-loop -- fixture\n\tfor {",
			"\n\tnames =",
			"\n\t//glippy:ignore ineffective-sort-conversion -- fixture\n\tnames =",
		).
		Replace("package sample\n" + body)
	writeFixture(t, filepath.Join(root, "suppressed.go"), suppressed)
	writeFixture(
		t,
		filepath.Join(root, "generated", "generated.go"),
		"// Code generated by fixture. DO NOT EDIT.\npackage generated\n" + body,
	)
	writeFixture(
		t,
		filepath.Join(root, "invalid", "invalid.go"),
		"package invalid\n" +
			strings.Replace(
				body,
				"\tmu.Lock()\n",
				"\tmu.Lock()\n\tvar broken string = 1\n\t_ = broken\n",
				1,
			),
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	overrides := make(map[string]rules.Severity, len(criticalSpinSortRuleIDs))
	for _, ruleID := range criticalSpinSortRuleIDs {
		overrides[ruleID] = rules.SeverityError
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: overrides,
			SourceGoVersion: "go1.25",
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
		t.Fatalf("critical spin sort result = %#v", result)
	}
	for _, file := range result.Files {
		switch filepath.Base(file.Path) {
		case "suppressed.go":
			got := make([]string, 0, len(file.Suppressed))
			for _, suppression := range file.Suppressed {
				got = append(got, suppression.Diagnostic.RuleID)
			}
			if len(file.Diagnostics) != 0 ||
				!reflect.DeepEqual(got, criticalSpinSortRuleIDs) {
				t.Fatalf("suppressed critical spin sort result = %#v", file)
			}
		case "generated.go":
			if len(file.Diagnostics) != 0 || len(file.Suppressed) != 0 {
				t.Fatalf("%s critical spin sort result = %#v", file.Path, file)
			}
		case "invalid.go":
			if len(file.Diagnostics) != 0 {
				t.Fatalf(
					"typed rules ran on an ill-typed package: %#v",
					file.Diagnostics,
				)
			}
		default:
			t.Fatalf("unexpected file %q", file.Path)
		}
	}
}

func TestCriticalSpinSortRulesMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]struct {
		interests []rules.NodeKind
		categories []rules.Category
		fixes []string
	}{
		"empty-critical-section": {
			[]rules.NodeKind{rules.NodeBlockStmt},
			[]rules.Category{rules.CategoryCorrectness, rules.CategorySuspicious},
			[]string{},
		},
		"empty-spin-loop": {
			[]rules.NodeKind{rules.NodeForStmt},
			[]rules.Category{rules.CategoryCorrectness, rules.CategoryPerformance},
			[]string{},
		},
		"ineffective-sort-conversion": {
			[]rules.NodeKind{rules.NodeAssignStmt},
			[]rules.Category{rules.CategoryCorrectness, rules.CategorySuspicious},
			[]string{"call-sort-function"},
		},
	}
	for _, ruleID := range criticalSpinSortRuleIDs {
		older, err := registry.ResolveOptions(
			rules.ResolveOptions{
				Presets: []rules.Preset{},
				Overrides: map[string]rules.Severity{ruleID: rules.SeverityWarn},
				SourceGoVersion: "go1.24",
			},
		)
		if err != nil || len(older) != 0 {
			t.Fatalf("go1.24 %s selection = %#v, %v", ruleID, older, err)
		}
		metadata, found := registry.Metadata(ruleID)
		fixes := make([]string, 0, len(metadata.Fixes))
		for _, fix := range metadata.Fixes {
			if fix.Safety != rules.FixSuggestion {
				t.Fatalf("%s fix %q safety = %q", ruleID, fix.Name, fix.Safety)
			}
			fixes = append(fixes, fix.Name)
		}
		expected := want[ruleID]
		if !found ||
			metadata.DefaultSeverity != rules.SeverityWarn ||
			!reflect.DeepEqual(
				metadata.Presets,
				[]rules.Preset{rules.PresetSuspicious},
			) ||
			metadata.MinimumGoVersion != "1.25" ||
			metadata.Requirement != rules.RequireTypes ||
			!reflect.DeepEqual(metadata.NodeInterests, expected.interests) ||
			!reflect.DeepEqual(metadata.Categories, expected.categories) ||
			metadata.RunOnGenerated ||
			metadata.RunDespiteTypeErrors ||
			!reflect.DeepEqual(fixes, expected.fixes) {
			t.Fatalf("%s metadata = %#v, found = %v", ruleID, metadata, found)
		}
	}
}

func TestCriticalSpinSortRulesRejectUnexpectedInput(t *testing.T) {
	t.Parallel()

	typesRules := []rules.TypesRule{
		rules.NewEmptyCriticalSectionRule().(rules.TypesRule),
		rules.NewEmptySpinLoopRule().(rules.TypesRule),
		rules.NewIneffectiveSortConversionRule().(rules.TypesRule),
	}
	for _, rule := range typesRules {
		if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
			t.Fatalf("%T RunTypes(nil, nil) = %#v, %v", rule, findings, err)
		}
		if findings, err := rule.RunTypes(&rules.TypesContext{}, &ast.Ident{});
			err == nil || findings != nil {
			t.Fatalf("%T RunTypes(ident) = %#v, %v", rule, findings, err)
		}
	}
}

func TestIneffectiveSortConversionWithholdsFixForAnotherPackagesAlias(t *testing.T) {
	t.Parallel()

	result := runAdoptionVetRule(
		t,
		"ineffective-sort-conversion",
		"go1.25",
		map[string]string{
			"other/other.go": "package other\n\nimport \"sort\"\n\ntype SS = sort.StringSlice\n",
			"sample.go": "package sample\n\nimport \"example.com/vetadoption/other\"\n\n" +
				"func run(a []string) {\n\ta = other.SS(a)\n\t_ = a\n}\n",
		},
	)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 1 {
		t.Fatalf("ineffective-sort-conversion result = %#v", result)
	}
	diagnostic := result.Files[0].Diagnostics[0]
	if diagnostic.Message !=
		"sort.StringSlice is a type, not a function, and other.SS(a) doesn't sort your values; consider using sort.Strings instead" ||
		len(diagnostic.Fixes) != 0 {
		t.Fatalf("ineffective-sort-conversion diagnostic = %#v", diagnostic)
	}
}
