package rules_test

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rules"
)

// runNilFlow runs nil-flow and nilness over one source file and returns each
// diagnostic as "rule message-key:text".
func runNilFlow(t *testing.T, source string) []string {
	t.Helper()
	return runNilFlowFile(t, "sample.go", source, mapReadsOn())
}

// mapReadsOn returns nil-flow options that report plain map reads, which
// most fixtures use as a nil source.
func mapReadsOn() map[string]rules.OptionValue {
	return map[string]rules.OptionValue{"map-reads": rules.BooleanOption(true)}
}

// runNilFlowFile runs nil-flow and nilness over one named file with the
// given nil-flow options.
func runNilFlowFile(
	t *testing.T,
	filename string,
	source string,
	options map[string]rules.OptionValue,
) []string {
	t.Helper()
	root, path := writeNilnessModuleFile(t, filename, source)
	ruleset := []rules.Rule{rules.NewNilFlowRule()}
	for _, rule := range rules.DefaultRules() {
		if rule.Metadata().ID == "nilness" {
			ruleset = append(ruleset, rule)
		}
	}
	registry, err := rules.NewRegistry(ruleset...)
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{rules.PresetNursery, rules.PresetSuspicious},
			RuleOptions: map[string]rules.OptionSet{
				"nil-flow": rules.NewOptionSet(options),
			},
		},
		analysis.PackageLoadOptions{Dir: root, Patterns: []string{"."}, Tests: true},
	)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, file := range result.Files {
		if file.Path != path {
			t.Fatalf("diagnostics in %s, want only %s", file.Path, path)
		}
		source, found := result.Sources.Lookup(path)
		if !found {
			t.Fatalf("RunPackages() did not retain %q", path)
		}
		for _, diagnostic := range file.Diagnostics {
			text, valid := source.Slice(diagnostic.Range)
			if !valid || text == "" {
				t.Fatalf("diagnostic %#v has no text", diagnostic)
			}
			got = append(
				got,
				diagnostic.RuleID + " " + diagnostic.MessageKey + ":" + text,
			)
		}
	}
	return got
}

func TestNilFlowReportsEachClass(t *testing.T) {
	t.Parallel()

	got := runNilFlow(
		t,
		`package sample

import "net/url"

type T struct{ F int }

func (T) Value() int { return 0 }

type Getter interface{ Get() int }

func discarded(raw string) string {
	target, _ := url.Parse(raw)
	return target.Host
}

func mapRead(values map[string]*T) int {
	return values["a"].F
}

func valueMethod(values map[string]*T) int {
	return values["b"].Value()
}

func interfaceMethod(values map[string]Getter) int {
	return values["c"].Get()
}

func mapWrite(values map[string]map[string]int) {
	values["d"]["e"] = 1
}

func load(values map[string]*int) int {
	return *values["f"]
}

type holder struct{ getter interface{ Value() int } }

func throughInterface(h *holder, values map[string]*T) int {
	h.getter = values["g"]
	return h.getter.Value()
}
`,
	)
	want := []string{
		"nil-flow nil-field-access:Host",
		"nil-flow nil-field-access:F",
		"nil-flow nil-method-call:(",
		"nil-flow nil-method-call:(",
		"nil-flow nil-map-write:[",
		"nil-flow nil-dereference:*",
		"nil-flow nil-method-call:(",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("diagnostics = %#v, want %#v", got, want)
	}
}

func TestNilFlowFollowsSummariesAcrossCalls(t *testing.T) {
	t.Parallel()

	got := runNilFlow(
		t,
		`package sample

type T struct{ F int }

func find(ok bool) *T {
	if ok {
		return &T{}
	}
	return nil
}

func read(t *T) int { return t.F }

func result() int { return find(false).F }

func argument() int { return read(find(false)) }
`,
	)
	want := []string{"nil-flow nil-field-access:F", "nil-flow nil-field-access:("}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("diagnostics = %#v, want %#v", got, want)
	}
}

func TestNilFlowSkipsCheckedValuesAndLeavesProvenNilToNilness(t *testing.T) {
	t.Parallel()

	got := runNilFlow(
		t,
		`package sample

import (
	"errors"
	"net/url"
)

type T struct{ F int }

func checked(raw string) string {
	target, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return target.Host
}

func commaOK(values map[string]*T) int {
	value, ok := values["a"]
	if !ok {
		return 0
	}
	return value.F
}

func nilChecked(values map[string]*T) int {
	if value := values["b"]; value != nil {
		return value.F
	}
	return 0
}

func proven() int {
	var value *T
	return value.F
}

func get(ok bool) (*int, error) {
	if ok {
		return new(int), nil
	}
	return nil, errors.New("missing")
}

func (T) Value() int { return 0 }

func failedMethod() int {
	value, err := getT(false)
	if err != nil {
		return value.Value()
	}
	return 0
}

func getT(ok bool) (*T, error) {
	if ok {
		return &T{}, nil
	}
	return nil, errors.New("missing")
}

func failed() int {
	value, err := get(false)
	if err != nil {
		return *value
	}
	return 0
}
`,
	)
	want := []string{"nilness nilderef:F", "nil-flow nil-method-call:(", "nilness nilderef:*"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("diagnostics = %#v, want %#v", got, want)
	}
}

func TestNilFlowSkipsGeneratedFiles(t *testing.T) {
	t.Parallel()

	got := runNilFlow(
		t,
		`// Code generated by fixture. DO NOT EDIT.
package sample

func load(values map[string]*int) int {
	return *values["a"]
}
`,
	)
	if len(got) != 0 {
		t.Fatalf("diagnostics in a generated file = %#v", got)
	}
}

func TestNilFlowPlacesInsertedLoadsAndOtherOperations(t *testing.T) {
	t.Parallel()

	got := runNilFlow(
		t,
		`package sample

type T struct{ F int }

func (T) Value() int { return 0 }

type List struct{}

func (List) All(ok bool) func(func(int) bool) {
	if ok {
		return func(func(int) bool) {}
	}
	return nil
}

func methodValue(values map[string]*T) func() int {
	return values["a"].Value
}

func rangeFunc(list List) {
	all := list.All(false)
	for range all {
	}
}

func callValue(values map[string]func()) {
	values["b"]()
}

func closeChannel(values map[string]chan int) {
	close(values["c"])
}

func store(values map[string]*int) {
	*values["d"] = 1
}
`,
	)
	want := []string{
		"nil-flow nil-dereference:Value",
		"nil-flow nil-dereference:range",
		"nil-flow nil-dereference:(",
		"nil-flow nil-dereference:(",
		"nil-flow nil-dereference:*",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("diagnostics = %#v, want %#v", got, want)
	}
}

func TestNilFlowExplainsTheOriginAndHonorsSuppressions(t *testing.T) {
	t.Parallel()

	root, path := writeNilnessModule(
		t,
		`package sample

type T struct{ F int }

func find(values map[string]*T) int {
	value := values["a"]
	return value.F
}

func waived(values map[string]*T) int {
	//glippy:ignore nil-flow -- fixture
	return values["b"].F
}
`,
	)
	registry, err := rules.NewRegistry(rules.NewNilFlowRule())
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{rules.PresetNursery},
			RuleOptions: map[string]rules.OptionSet{
				"nil-flow": rules.NewOptionSet(mapReadsOn()),
			},
		},
		analysis.PackageLoadOptions{Dir: root, Patterns: []string{"."}, Tests: true},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 1 {
		t.Fatalf("files = %#v, want one diagnostic", result.Files)
	}
	diagnostic := result.Files[0].Diagnostics[0]
	source, found := result.Sources.Lookup(path)
	if !found {
		t.Fatalf("RunPackages() did not retain %q", path)
	}
	if len(diagnostic.Related) == 0 {
		t.Fatalf("diagnostic %#v explains nothing", diagnostic)
	}
	origin, valid := source.Slice(diagnostic.Related[0].Range)
	if !valid || origin != "[" {
		t.Errorf("first related span = %q, want the map read", origin)
	}
	if diagnostic.Message == "" || diagnostic.Related[0].Message == "" {
		t.Errorf("diagnostic %#v has an empty message", diagnostic)
	}
}

func TestNilFlowLeavesDiscardedErrorsInTestsToOption(t *testing.T) {
	t.Parallel()

	const source = `package sample

import "testing"

type T struct{ f int }

type failure struct{}

func (failure) Error() string { return "failed" }

func load(fail bool) (*T, error) {
	if fail {
		return nil, failure{}
	}
	return &T{}, nil
}

func newValue(t *testing.T) *T {
	value, _ := load(len(t.Name()) > 0)
	return value
}

func twoHops(t *testing.T) *T { return newValue(t) }

func TestLoad(t *testing.T) {
	value, _ := load(len(t.Name()) > 0)
	_ = value.f
	_ = newValue(t).f
	_ = twoHops(t).f
	m := map[string]*T{"a": {}}
	_ = m["k"].f
}
`
	discarded := "nil-flow nil-field-access:f"
	defaults := runNilFlowFile(t, "sample_test.go", source, mapReadsOn())
	if count := countDiagnostic(defaults, discarded); count != 2 {
		t.Fatalf(
			"default test-file diagnostics = %v, want the map read and two hops",
			defaults,
		)
	}
	enabled := runNilFlowFile(
		t,
		"sample_test.go",
		source,
		map[string]rules.OptionValue{
			"discarded-errors-in-tests": rules.BooleanOption(true),
			"map-reads": rules.BooleanOption(true),
		},
	)
	production := runNilFlowFile(
		t,
		"sample.go",
		strings.Replace(
			source,
			"func TestLoad(t *testing.T)",
			"func Load(t *testing.T)",
			1,
		),
		mapReadsOn(),
	)
	if count := countDiagnostic(enabled, discarded); count != 4 {
		t.Fatalf(
			"enabled test-file diagnostics = %v, want the discarded error too",
			enabled,
		)
	}
	if count := countDiagnostic(production, discarded); count != 4 {
		t.Fatalf(
			"production diagnostics = %v, want the discarded error reported",
			production,
		)
	}
}

func countDiagnostic(diagnostics []string, want string) int {
	count := 0
	for _, diagnostic := range diagnostics {
		if diagnostic == want {
			count++
		}
	}
	return count
}

func TestNilFlowLeavesPlainMapReadsToOption(t *testing.T) {
	t.Parallel()

	const source = `package sample

type T struct{ f int }

func lookup(m map[string]*T) *T { return m["k"] }

func direct(m map[string]*T) int { return m["k"].f }

func returned(m map[string]*T) int { return lookup(m).f }

func checked(m map[string]*T) int {
	value, ok := m["k"]
	if ok {
		return value.f
	}
	return value.f
}
`
	defaults := runNilFlowFile(t, "sample.go", source, nil)
	if !reflect.DeepEqual(defaults, []string{"nil-flow nil-field-access:f"}) {
		t.Fatalf("default diagnostics = %v, want only the comma-ok miss", defaults)
	}
	enabled := runNilFlowFile(t, "sample.go", source, mapReadsOn())
	want := []string{
		"nil-flow nil-field-access:f",
		"nil-flow nil-field-access:f",
		"nil-flow nil-field-access:f",
	}
	if !reflect.DeepEqual(enabled, want) {
		t.Fatalf("map-reads diagnostics = %v, want the plain reads too", enabled)
	}
}

func TestNilFlowKeepsMissesAndMixedCalleesWithoutMapReads(t *testing.T) {
	t.Parallel()

	const source = `package sample

type T struct{ f int }

var fallback *T

func none() *T { return nil }

func missed(m map[string]*T) *T {
	value, ok := m["k"]
	if !ok {
		println("miss")
	}
	return value
}

func mixed(m map[string]*T, k string) *T {
	if k == "" {
		return none()
	}
	return m[k]
}

func nested(m map[string]map[string]int) { m["a"]["b"] = 1 }

func viaMiss(m map[string]*T) int { return missed(m).f }

func viaMixed(m map[string]*T) int { return mixed(m, "").f }

func viaGlobal() int { return fallback.f }
`
	got := runNilFlowFile(t, "sample.go", source, nil)
	want := []string{
		"nil-flow nil-field-access:f",
		"nil-flow nil-field-access:f",
		"nil-flow nil-field-access:f",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf(
			"default diagnostics = %v, want the miss, the mixed callee and the global",
			got,
		)
	}
	enabled := runNilFlowFile(t, "sample.go", source, mapReadsOn())
	if !slices.Contains(enabled, "nil-flow nil-map-write:[") {
		t.Fatalf("map-reads diagnostics = %v, want the nested write", enabled)
	}
}

func TestNilFlowAsksForTheInvariantOfADiscardedError(t *testing.T) {
	t.Parallel()

	root, path := writeNilnessModule(
		t,
		`package sample

type T struct{ f int }

type failure struct{}

func (failure) Error() string { return "failed" }

func load(fail bool) (*T, error) {
	if fail {
		return nil, failure{}
	}
	return &T{}, nil
}

func discarded(fail bool) int {
	byCall, _ := load(fail)
	return byCall.f
}

func missed(m map[string]*T) int {
	byMap, _ := m["k"]
	return byMap.f
}

func asserted(x any) int {
	byAssertion, _ := x.(*T)
	return byAssertion.f
}

func lookup(fail bool) *T {
	if fail {
		return nil
	}
	return &T{}
}

func withCallee(fail bool) int {
	byCallee := lookup(fail)
	if !fail {
		byCallee, _ = load(fail)
	}
	return byCallee.f
}

func joined(fail bool) int {
	var byJoin *T
	if !fail {
		byJoin, _ = load(fail)
	}
	return byJoin.f
}
`,
	)
	registry, err := rules.NewRegistry(rules.NewNilFlowRule())
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{Presets: []rules.Preset{rules.PresetNursery}},
		analysis.PackageLoadOptions{Dir: root, Patterns: []string{"."}},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 1 {
		t.Fatalf("files = %#v, want one", result.Files)
	}
	source, found := result.Sources.Lookup(path)
	if !found {
		t.Fatalf("RunPackages() did not retain %q", path)
	}
	const ask = "discarded error or ok: if this cannot fail, suppress with the invariant"
	got := make(map[string]bool)
	for _, diagnostic := range result.Files[0].Diagnostics {
		before := string(source.Bytes()[:diagnostic.Range.Start])
		fields := strings.Fields(before[strings.LastIndexByte(before, '\n') + 1:])
		operand := strings.TrimSuffix(fields[len(fields) - 1], ".")
		got[operand] = strings.Contains(diagnostic.Message, ask)
	}
	want := map[string]bool{
		"byCall": true,
		"byMap": true,
		"byAssertion": true,
		"byJoin": false,
		"byCallee": false,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("asks for the invariant = %v, want %v", got, want)
	}
}

func TestNilFlowKeepsADiscardMixedWithAMapRead(t *testing.T) {
	t.Parallel()

	const source = `package sample

type T struct{ f int }

type failure struct{}

func (failure) Error() string { return "failed" }

func load(fail bool) (*T, error) {
	if fail {
		return nil, failure{}
	}
	return &T{}, nil
}

func get(m map[string]*T, fail bool) *T {
	if fail {
		value, _ := load(true)
		return value
	}
	return m["k"]
}

func Use(m map[string]*T) int { return get(m, true).f }
`
	got := runNilFlowFile(t, "sample.go", source, nil)
	if !reflect.DeepEqual(got, []string{"nil-flow nil-field-access:f"}) {
		t.Fatalf("diagnostics = %v, want the mixed callee reported", got)
	}
}

func TestNilFlowTreatsResultFieldsLikeResults(t *testing.T) {
	t.Parallel()

	const source = `package sample

type T struct{ f int }

type H struct{ svc *T }

type failure struct{}

func (failure) Error() string { return "" }

func build(m map[string]*T) *H { return &H{svc: m["k"]} }

func use(m map[string]*T) int { return build(m).svc.f }

var ready bool

func give() (*H, error) {
	if ready {
		return &H{svc: &T{}}, nil
	}
	return &H{}, failure{}
}

func discarded() int {
	h, _ := give()
	return h.svc.f
}
`
	if got := runNilFlowFile(t, "sample.go", source, nil);
		!reflect.DeepEqual(got, []string{"nil-flow nil-field-access:f"}) {
		t.Fatalf("default diagnostics = %v, want only the discarded error's field", got)
	}
	if got := runNilFlowFile(t, "sample.go", source, mapReadsOn()); len(got) != 2 {
		t.Fatalf("map-reads diagnostics = %v, want the map read's field too", got)
	}
	if got := runNilFlowFile(t, "sample_test.go", source, nil); len(got) != 0 {
		t.Fatalf("test file diagnostics = %v, want none", got)
	}
}

func TestNilFlowFollowsNilErrorConditionsThroughWrappers(t *testing.T) {
	t.Parallel()

	const source = `package sample

import (
	"context"
	"net/http"
)

func build(ctx context.Context) (*http.Request, error) {
	return http.NewRequestWithContext(ctx, http.MethodGet, "http://example.com", nil)
}

func post(ctx context.Context) error {
	request, err := build(ctx)
	if err != nil {
		return err
	}
	_ = request
	return ctx.Err()
}

func unchecked(ctx context.Context) error {
	_, _ = build(ctx)
	return ctx.Err()
}
`
	if got := runNilFlowFile(
		t,
		"sample.go",
		source + "\nfunc Use() error { return post(nil) }\n",
		nil,
	);
		len(got) != 0 {
		t.Fatalf("checked wrapper diagnostics = %v, want none", got)
	}
	if got := runNilFlowFile(
		t,
		"sample.go",
		source + "\nfunc Use() error { return unchecked(nil) }\n",
		nil,
	);
		len(got) != 1 {
		t.Fatalf("unchecked wrapper diagnostics = %v, want one", got)
	}
}

// A package variable's elements stored in one file and dereferenced in
// another explain themselves without positions from the storing file.
func TestNilFlowExplainsPackageElementsAcrossFiles(t *testing.T) {
	t.Parallel()

	root, a := writeNilnessModuleFile(
		t,
		"a.go",
		`package sample

var names = map[string]*int{}

var copies = map[string]*int{}

func alias(to, from string) {
	copies[to] = names[from]
}

func clear(name string) {
	copies[name] = nil
}
`,
	)
	b := filepath.Join(root, "b.go")
	if err := os.WriteFile(
		b,
		[]byte(
			`package sample

func total() int {
	sum := 0
	for _, value := range copies {
		sum += *value
	}
	return sum
}
`,
		),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(rules.NewNilFlowRule())
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{rules.PresetNursery},
			RuleOptions: map[string]rules.OptionSet{
				"nil-flow": rules.NewOptionSet(mapReadsOn()),
			},
		},
		analysis.PackageLoadOptions{Dir: root, Patterns: []string{"."}},
	)
	if err != nil {
		t.Fatal(err)
	}
	reported := 0
	for _, file := range result.Files {
		if file.Path == a && len(file.Diagnostics) != 0 {
			t.Fatalf("diagnostics in the storing file: %#v", file.Diagnostics)
		}
		reported += len(file.Diagnostics)
	}
	if reported != 1 {
		t.Fatalf("got %d diagnostics in b.go, want 1", reported)
	}
}
