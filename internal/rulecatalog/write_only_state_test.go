package rulecatalog_test

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestWriteOnlyStateReportsDeadState(t *testing.T) {
	t.Parallel()

	input := `package sample

var lastError error

var counter int

type client struct {
	name    string
	retries int
	cache   map[string]int
	label   string
	slots   [4]int
}

func (c *client) fail(err error) {
	c.retries++
	c.cache["x"] = 1
	c.slots[0] = 1
	lastError = err
	counter += 1
}

func newClient() *client {
	return &client{name: "x", cache: map[string]int{}, label: "l"}
}

func Run() string {
	c := newClient()
	c.fail(nil)
	return c.name
}

type defined struct{ defined int }

type assigned struct{ assigned int }

type returned struct{ returned int }

type kept struct{ kept int }

func loadDefined() (defined, error) { return defined{defined: 1}, nil }

func loadAssigned() (assigned, bool) { return assigned{assigned: 1}, true }

func loadReturned() (returned, error) { return returned{returned: 1}, nil }

func loadKept() (kept, error) { return kept{kept: 1}, nil }

func Defined() bool {
	v, _ := loadDefined()
	_ = v
	return true
}

func Assigned() any {
	var v assigned
	var flag any
	v, flag = loadAssigned()
	_ = v
	return flag
}

func forward() (returned, error) { return loadReturned() }

func Returned() error {
	v, err := forward()
	_ = v
	return err
}

func Kept() (any, error) { return loadKept() }

type spread struct{ spread int }

type declared struct{ declared int }

func loadSpread() (spread, bool) { return spread{spread: 1}, true }

func consume(v spread, ok bool) bool { return ok }

func Spread() bool { return consume(loadSpread()) }

func loadDeclared() (declared, declared) {
	return declared{declared: 1}, declared{declared: 2}
}

func Declared() {
	var a, b declared = loadDeclared()
	_, _ = a, b
}

type sentTyped struct{ sentTyped int }

func sendTyped[C ~chan sentTyped](c C) { c <- sentTyped{sentTyped: 1} }

func SendTyped() { sendTyped(make(chan sentTyped, 1)) }

type typedCallee struct{ typedCallee int }

func callTyped[F ~func(typedCallee)](f F) { f(typedCallee{typedCallee: 1}) }

func CallTyped() { callTyped(func(typedCallee) {}) }

type receiverSpread struct{ receiverSpread int }

type sink struct{}

func (sink) take(v receiverSpread, ok bool) bool { return ok }

func loadReceiverSpread() (sink, receiverSpread, bool) {
	return sink{}, receiverSpread{receiverSpread: 1}, true
}

func ReceiverSpread() bool { return sink.take(loadReceiverSpread()) }

type rangedConcrete struct{ rangedConcrete int }

type rangedConcreteValue struct{ rangedConcreteValue int }

type rangedAnyKey struct{ value int }

func RangedMixed() any {
	var key any
	var element rangedConcreteValue
	for key, element = range map[rangedAnyKey]rangedConcreteValue{
		{value: 1}: {rangedConcreteValue: 2},
	} {
	}
	_ = element
	return key
}

func RangedConcrete() bool {
	var item rangedConcrete
	ok := false
	for _, item = range []rangedConcrete{{rangedConcrete: 1}} {
		ok = true
	}
	_ = item
	return ok
}
`
	got := writeOnlyStateMessages(t, map[string]string{"sample.go": input}, false)
	want := []string{
		"sample.go: field assigned is assigned but never read",
		"sample.go: field declared is assigned but never read",
		"sample.go: field defined is assigned but never read",
		"sample.go: field label is assigned but never read",
		"sample.go: field rangedConcrete is assigned but never read",
		"sample.go: field rangedConcreteValue is assigned but never read",
		"sample.go: field receiverSpread is assigned but never read",
		"sample.go: field retries is assigned but never read",
		"sample.go: field returned is assigned but never read",
		"sample.go: field sentTyped is assigned but never read",
		"sample.go: field slots is assigned but never read",
		"sample.go: field spread is assigned but never read",
		"sample.go: field typedCallee is assigned but never read",
		"sample.go: variable counter is assigned but never read",
		"sample.go: variable lastError is assigned but never read",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("write-only-state diagnostics = %q, want %q", got, want)
	}
}

func TestWriteOnlyStateIgnoresReadState(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"encoding/json"
	"fmt"
	"unsafe"
)

var configured = true

var never int

type key struct{ a, b string }

type event struct{ kind string }

type payload struct{ body string }

type tagged struct {
	value string ` +
		"`json:\"value\"`" +
		`
}

type wire struct{ size int }

type copied struct{ size int }

type raw struct{ word uint64 }

type pointer struct{ target int }

type returned struct{ id int }

type sent struct{ id int }

type listed struct{ id int }

type compared struct{ id int }

type Exported struct{ Field int }

func Run(ch chan any) any {
	_ = configured
	seen := map[key]bool{}
	seen[key{a: "x", b: "y"}] = true
	fmt.Println(event{kind: "x"})
	data, _ := json.Marshal(&payload{body: "b"})
	_ = data
	_ = tagged{value: "v"}
	_ = copied(wire{size: 1})
	_ = unsafe.Pointer(&raw{word: 1})
	p := pointer{target: 1}
	modify(&p.target)
	ch <- sent{id: 1}
	_ = []any{listed{id: 1}}
	_ = compared{id: 1} == compared{}
	_ = Exported{Field: 1}
	return returned{id: 1}
}

func modify(value *int) { *value = 2 }

func Lookup(m map[int]int, values chan int, boxes map[int]any) (bool, bool, any) {
	var ok, open bool
	var box any
	_, ok = m[0]
	_, open = <-values
	box, _ = boxes[0]
	return ok, open, box
}
`
	got := writeOnlyStateMessages(t, map[string]string{"sample.go": input}, false)
	if len(got) != 0 {
		t.Fatalf("write-only-state negative diagnostics = %q", got)
	}
}

func TestWriteOnlyStateTreatsSharedAndExposedStateAsRead(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"fmt"
	"slices"
)

type collector struct{ out map[string]int }

func Collect(m map[string]int) map[string]int {
	c := &collector{out: m}
	c.out["x"]++
	return m
}

type point struct{ x, y int }

func seen(x, y int, visited []point) bool { return slices.Contains(visited, point{x: x, y: y}) }

func Visit(x, y int) bool { return seen(x, y, nil) }

func show[T any](value T) string { return fmt.Sprint(value) }

type shown struct{ label string }

func Show() string { return show(shown{label: "x"}) }

type Token struct{ id uint64 }

func NewToken() Token { return Token{id: 1} }

type handle struct{ id int }

func Open() *handle { return &handle{id: 1} }

type box[T any] struct{ value T }

func Box() int { b := box[int]{value: 1}; return b.value }

type printedValue struct{ label string }

var printed = func() any { return printedValue{label: "y"} }

func Printed() any { return printed() }

type parsed struct{ value int }

func parse() (parsed, error) { return parsed{value: 1}, nil }

func Parse() (any, error) { return parse() }

type loaded struct{ value int }

func load() (loaded, error) { return loaded{value: 1}, nil }

func Load() error {
	var x any
	var err error
	x, err = load()
	_ = x
	return err
}

type paired struct{ value int }

func pair() (bool, paired) { return true, paired{value: 1} }

type boxed struct{ value int }

type mapped struct{ value int }

type asserted struct{ value int }

func Mapped(v any) (any, any, bool) {
	m := map[int]mapped{0: {value: 1}}
	var x, y any
	var ok bool
	x, ok = m[0]
	y, ok = v.(asserted)
	return x, y, ok
}

func Asserted() any { return asserted{value: 1} }

type printed2 struct{ value int }

func loadPrinted2() (printed2, error) { return printed2{value: 1}, nil }

func Printed2() { fmt.Println(loadPrinted2()) }

type typedAny struct{ value int }

func loadTypedAny() (typedAny, typedAny) { return typedAny{value: 1}, typedAny{value: 2} }

func TypedAny() (any, any) {
	var x, y any = loadTypedAny()
	return x, y
}

type variadicTail struct{ value int }

func loadVariadicTail() (string, variadicTail) { return "", variadicTail{value: 1} }

func logf(format string, values ...any) {}

func VariadicTail() { logf(loadVariadicTail()) }

type appended struct{ value int }

func loadAppended() ([]any, appended) { return nil, appended{value: 1} }

func Appended() []any { return append(loadAppended()) }

type viaInterface struct{ value int }

type taker interface{ Take(v any, ok bool) }

func loadViaInterface(t taker) (taker, viaInterface, bool) {
	return t, viaInterface{value: 1}, true
}

func ViaInterface(t taker) { taker.Take(loadViaInterface(t)) }

type throughParameter struct{ value int }

func apply[F ~func(any)](f F) { f(throughParameter{value: 1}) }

func Apply() { apply(func(v any) { fmt.Println(v) }) }

type throughPlain struct{ value int }

func applyPlain[F func(any)](f F) { f(throughPlain{value: 1}) }

func ApplyPlain() { applyPlain(func(any) {}) }

type throughSpread struct{ value int }

func loadThroughSpread() (throughSpread, bool) { return throughSpread{value: 1}, true }

func applySpread[F ~func(any, bool)](f F) { f(loadThroughSpread()) }

func ApplySpread() { applySpread(func(any, bool) {}) }

type sentOnParameter struct{ value int }

func sendOnParameter[C ~chan any](c C) { c <- sentOnParameter{value: 1} }

func SendOnParameter() { sendOnParameter(make(chan any, 1)) }

type sentOnMixed struct{ value int }

func sendOnMixed[C interface{ chan any | chan<- any }](c C) { c <- sentOnMixed{value: 1} }

func SendOnMixed() { sendOnMixed(make(chan any, 1)) }

type takesAny interface{ ~func(any) }

type takesAnyAgain interface{ takesAny }

type throughEmbedded struct{ value int }

func applyEmbedded[F interface{ takesAny }](f F) { f(throughEmbedded{value: 1}) }

func ApplyEmbedded() { applyEmbedded(func(any) {}) }

type throughNested struct{ value int }

func applyNested[F interface{ takesAnyAgain }](f F) { f(throughNested{value: 1}) }

func ApplyNested() { applyNested(func(any) {}) }

type takesAnyOrFlag interface{ ~func(any) | ~func(any, bool) }

type throughIntersected struct{ value int }

func applyIntersected[F interface {
	takesAnyOrFlag
	~func(any)
}](f F) {
	f(throughIntersected{value: 1})
}

func ApplyIntersected() { applyIntersected(func(any) {}) }

type takesAnyOrInt interface{ ~func(any) | ~func(int) }

type throughUnions struct{ value int }

func applyUnions[F interface {
	takesAnyOrFlag
	takesAnyOrInt
}](f F) {
	f(throughUnions{value: 1})
}

func ApplyUnions() { applyUnions(func(any) {}) }

type rangedAssign struct{ value int }

func RangedAssign() any {
	var item any
	for _, item = range []rangedAssign{{value: 1}} {
	}
	return item
}

type rangedKey struct{ value int }

type rangedElement struct{ value int }

func RangedMap() (any, any) {
	var key, element any
	for key, element = range map[rangedKey]rangedElement{{value: 1}: {value: 2}} {
	}
	return key, element
}

type rangedArray struct{ value int }

type rangedArrayPointer struct{ value int }

func RangedArrays() (any, any) {
	var item, pointed any
	for _, item = range [1]rangedArray{{value: 1}} {
	}
	for _, pointed = range &[1]rangedArrayPointer{{value: 1}} {
	}
	return item, pointed
}

type rangedChannel struct{ value int }

func RangedChannel() any {
	ch := make(chan rangedChannel, 1)
	ch <- rangedChannel{value: 1}
	close(ch)
	var item any
	for item = range ch {
	}
	return item
}

type rangedParameter struct{ value int }

func rangeParameter[S ~[]rangedParameter](values S) any {
	var item any
	for _, item = range values {
	}
	return item
}

func writeRangedParameter() {
	var parameter rangedParameter
	parameter.value = 1
}

type rangedYielded struct{ value int }

type rangedYieldedKey struct{ value int }

type rangedYieldedValue struct{ value int }

func RangedFunctions() (any, any, any) {
	var item, key, element any
	for item = range func(yield func(rangedYielded) bool) { yield(rangedYielded{value: 1}) } {
	}
	for key, element = range func(yield func(rangedYieldedKey, rangedYieldedValue) bool) {
		yield(rangedYieldedKey{value: 1}, rangedYieldedValue{value: 2})
	} {
	}
	return item, key, element
}

func RangedString() (any, any) {
	var index, character any
	for index, character = range "go" {
	}
	return index, character
}

func Boxed() bool {
	ch := make(chan boxed, 1)
	ch <- boxed{value: 1}
	var x any
	var ok bool
	x, ok = <-ch
	_ = x
	return ok
}

func Pair(v any) any {
	var ok bool
	var x any
	_, ok = v.(int)
	_, x = pair()
	_ = ok
	return x
}
`
	got := writeOnlyStateMessages(t, map[string]string{"sample.go": input}, false)
	if len(got) != 0 {
		t.Fatalf("write-only-state shared diagnostics = %q", got)
	}
}

func TestWriteOnlyStateHonorsPolicyAndSpecialFiles(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/sample\n\ngo 1.25.0\n")
	writeFixture(
		t,
		filepath.Join(root, "sample.go"),
		"package sample\n\nimport _ \"unsafe\"\n\n//glippy:ignore write-only-state -- kept for a documented migration\nvar suppressed int\n\nvar readByGenerated int\n\n//go:linkname linked\nvar linked int\n\nfunc Set() {\n\tsuppressed = 1\n\treadByGenerated = 2\n\tlinked = 3\n}\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "generated.go"),
		"// Code generated by fixture. DO NOT EDIT.\npackage sample\n\nfunc Get() int { return readByGenerated }\n",
	)
	result := runWriteOnlyState(t, root, false)
	suppressed := 0
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("write-only-state policy diagnostics = %#v", file.Diagnostics)
		}
		for _, entry := range file.Suppressed {
			if entry.Diagnostic.RuleID != "write-only-state" ||
				entry.Diagnostic.Message !=
					"variable suppressed is assigned but never read" {
				t.Fatalf("write-only-state suppressed diagnostic = %#v", entry)
			}
			suppressed++
		}
	}
	if suppressed != 1 {
		t.Fatalf("write-only-state suppressed %d diagnostics, want 1", suppressed)
	}
}

func TestWriteOnlyStateAndConstantParametersSkipCgoPackages(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/sample\n\ngo 1.25.0\n")
	writeFixture(
		t,
		filepath.Join(root, "native.go"),
		"package sample\n\n// #include <stdlib.h>\nimport \"C\"\n\nfunc Read(t *tracker) int { return t.hits + scale(1, 2) }\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "sample.go"),
		"package sample\n\ntype tracker struct{ hits int }\n\nfunc (t *tracker) hit() { t.hits++ }\n\nfunc scale(value int, unused int) int { return value }\n\nfunc Hit() int { (&tracker{}).hit(); return scale(2, 3) }\n",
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
				"write-only-state": rules.SeverityWarn,
				"constant-or-unread-parameter": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
			Env: append(os.Environ(), "CGO_ENABLED=1"),
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	analyzed := false
	for _, file := range result.Files {
		if filepath.Base(file.Path) == "sample.go" {
			analyzed = true
		}
		if len(file.Diagnostics) != 0 {
			t.Fatalf("cgo package diagnostics = %#v", file.Diagnostics)
		}
	}
	if !analyzed {
		t.Fatalf("cgo package result has no sample.go: %#v", result)
	}
}

func TestWriteOnlyStateSkipsIllTypedTestVariants(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/sample\n\ngo 1.25.0\n")
	writeFixture(
		t,
		filepath.Join(root, "sample.go"),
		"package sample\n\nvar flag bool\n\nfunc Set() { flag = true }\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "sample_test.go"),
		"package sample\n\nfunc broken() { var value string = 1; _ = value }\n",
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
				"write-only-state": rules.SeverityWarn,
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
	if len(result.LoadDiagnostics) == 0 {
		t.Fatalf("write-only-state ill-typed load = %#v", result)
	}
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("write-only-state ill-typed result = %#v", file)
		}
	}
}

func TestWriteOnlyStateCountsTestReadsAndSkipsTestSinks(t *testing.T) {
	t.Parallel()

	got := writeOnlyStateMessages(
		t,
		map[string]string{
			"sample.go": "package sample\n\ntype tracker struct{ hits int }\n\nfunc (t *tracker) hit() { t.hits++ }\n\nfunc Track() { (&tracker{}).hit() }\n",
			"sample_test.go": "package sample\n\nimport \"testing\"\n\nvar sink int\n\nfunc BenchmarkHit(b *testing.B) { sink = 1 }\n\nfunc TestHits(t *testing.T) {\n\ttracker := &tracker{}\n\ttracker.hit()\n\tif tracker.hits != 1 {\n\t\tt.Fatal(\"hits\")\n\t}\n}\n",
		},
		true,
	)
	if len(got) != 0 {
		t.Fatalf("write-only-state test diagnostics = %q", got)
	}
}

func TestWriteOnlyStateReportsExactRange(t *testing.T) {
	t.Parallel()

	input := "package sample\n\nvar flag bool\n\nfunc Set() { flag = true }\n"
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/sample\n\ngo 1.25.0\n")
	writeFixture(t, filepath.Join(root, "sample.go"), input)
	result := runWriteOnlyState(t, root, false)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 1 {
		t.Fatalf("write-only-state range result = %#v", result)
	}
	diagnostic := result.Files[0].Diagnostics[0]
	if input[diagnostic.Range.Start:diagnostic.Range.End] != "flag" ||
		diagnostic.Range.Start != 20 {
		t.Fatalf("write-only-state range = %#v", diagnostic.Range)
	}
}

func TestWriteOnlyStateMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	metadata, found := registry.Metadata("write-only-state")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetRestriction}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireTypes ||
		metadata.RequiresDependencySyntax ||
		len(metadata.NodeInterests) != 0 ||
		!reflect.DeepEqual(
			metadata.Categories,
			[]rules.Category{rules.CategoryMaintainability, rules.CategorySuspicious},
		) ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		len(metadata.Fixes) != 0 {
		t.Fatalf("write-only-state metadata = %#v, found = %v", metadata, found)
	}
}

func TestWriteOnlyStateRejectsMissingContext(t *testing.T) {
	t.Parallel()

	rule := rules.NewWriteOnlyStateRule().(rules.PackageRule)
	if findings, err := rule.RunPackage(nil); err == nil || findings != nil {
		t.Fatalf("RunPackage(nil) = %#v, %v", findings, err)
	}
}

func BenchmarkWriteOnlyStatePackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"write-only-state",
		"package sample\ntype client struct{ retries int }\nfunc (c *client) fail() { c.retries++ }\nfunc Run() { (&client{}).fail() }\n",
	)
}

func writeOnlyStateMessages(t *testing.T, files map[string]string, tests bool) []string {
	t.Helper()
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/sample\n\ngo 1.25.0\n")
	for name, content := range files {
		writeFixture(t, filepath.Join(root, name), content)
	}
	result := runWriteOnlyState(t, root, tests)
	got := make([]string, 0)
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			if diagnostic.RuleID != "write-only-state" ||
				diagnostic.MessageKey != "write-only-state" ||
				len(diagnostic.Fixes) != 0 {
				t.Fatalf("write-only-state diagnostic = %#v", diagnostic)
			}
			got = append(got, filepath.Base(file.Path) + ": " + diagnostic.Message)
		}
	}
	slices.Sort(got)
	return got
}

func runWriteOnlyState(t *testing.T, root string, tests bool) analysis.PackageResult {
	t.Helper()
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
				"write-only-state": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			Tests: tests,
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.LoadDiagnostics) != 0 || len(result.SourceProblems) != 0 {
		t.Fatalf(
			"write-only-state load = diagnostics %#v, source problems %#v",
			result.LoadDiagnostics,
			result.SourceProblems,
		)
	}
	return result
}
