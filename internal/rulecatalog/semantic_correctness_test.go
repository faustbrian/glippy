package rulecatalog_test

import (
	"context"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

const semanticDefectFixture = `package sample

import (
	"io"
	"math"
	"net/url"
	"sync"
)

type counter struct { value int }
func (counter counter) mutate() { counter.value = 1 }
func acquire() (io.ReadCloser, error) { return nil, nil }
func open() error {
	resource, err := acquire()
	defer resource.Close()
	if err != nil { return err }
	return nil
}
func recurse() { recurse() }
func defects(items []int, numerator, denominator int, parsed *url.URL, lock *sync.Mutex, value float64) {
	_ = append(items, 1)
	var entries map[string]int
	entries["key"] = 1
	_ = value == math.NaN()
	_ = float64(numerator / denominator)
	parsed.Query().Set("key", "value")
	lock.Lock()
	defer lock.Lock()
	_ = any(42) == nil
}
`

func TestSemanticCorrectnessPackReportsHighConfidenceDefects(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"math"
	"net/url"
	"sync"
)

type counter struct { value int }

func (counter counter) mutate() {
	counter.value = 1
}

func defects(items []int, numerator, denominator int, parsed *url.URL, lock *sync.Mutex, value float64) {
	_ = append(items, 1)
	var entries map[string]int
	entries["key"] = 1
	_ = value == math.NaN()
	_ = float64(numerator / denominator)
	parsed.Query().Set("key", "value")
	lock.Lock()
	defer lock.Lock()
}
`
	ruleIDs := []string{
		"deferred-lock",
		"ineffective-url-query-mutation",
		"ineffective-value-receiver-assignment",
		"integer-division-before-conversion",
		"ignored-append-result",
		"nan-comparison",
		"nil-map-write",
	}
	result := runSemanticCorrectnessRules(t, input, ruleIDs)
	got := make(map[string]int)
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			got[diagnostic.RuleID]++
		}
	}
	for _, ruleID := range ruleIDs {
		if got[ruleID] != 1 {
			t.Fatalf(
				"%s diagnostic count = %d; result = %#v",
				ruleID,
				got[ruleID],
				result,
			)
		}
	}
	if len(got) != len(ruleIDs) {
		t.Fatalf("semantic correctness diagnostics = %#v", got)
	}
}

func TestSemanticCorrectnessPackExcludesIntentionalNearbyCode(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"math"
	"net/url"
	"sync"
)

type counter struct { value int }
type inner struct { value int }
type outer struct { *inner }

func initialize(entries *map[string]int) {
	*entries = make(map[string]int)
}

func (counter *counter) mutate() {
	counter.value = 1
}

func (counter counter) incremented() int {
	counter.value++
	return counter.value
}

func (counter counter) withValue(value int) counter {
	counter.value = value
	return counter
}

func (counter counter) useValue() {
	counter.value = 1
	println(counter.value)
}

func (counter counter) observeThroughPointer() {
	pointer := &counter
	defer func() { println(pointer.value) }()
	counter.value = 1
}

func (outer outer) mutateEmbeddedPointer() {
	outer.value = 1
}

func valid(items []int, numerator, denominator int, parsed *url.URL, lock *sync.Mutex, value float64) []int {
	items = append(items, 1)
	entries := make(map[string]int)
	entries["key"] = 1
	_ = math.IsNaN(value)
	_ = float64(numerator) / float64(denominator)
	_ = float64(4 / 2)
	var conditional map[string]int
	if numerator > 0 {
		conditional = make(map[string]int)
	}
	conditional["key"] = 1
	var blockInitialized map[string]int
	{
		blockInitialized = make(map[string]int)
	}
	blockInitialized["key"] = 1
	var switchInitialized map[string]int
	switch {
	default:
		switchInitialized = make(map[string]int)
	}
	switchInitialized["key"] = 1
	var rangeInitialized map[string]int
	for _, rangeInitialized = range []map[string]int{{}} {
		break
	}
	rangeInitialized["key"] = 1
	var helperInitialized map[string]int
	initialize(&helperInitialized)
	helperInitialized["key"] = 1
	query := parsed.Query()
	query.Set("key", "value")
	parsed.RawQuery = query.Encode()
	lock.Lock()
	defer lock.Unlock()
	return items
}
`
	ruleIDs := []string{
		"deferred-lock",
		"ineffective-url-query-mutation",
		"ineffective-value-receiver-assignment",
		"integer-division-before-conversion",
		"ignored-append-result",
		"nan-comparison",
		"nil-map-write",
	}
	result := runSemanticCorrectnessRules(t, input, ruleIDs)
	if countPackageDiagnostics(result) != 0 {
		t.Fatalf("valid semantic correctness result = %#v", result)
	}
}

func TestNilMapWriteForgetsNilnessWhenTheMapAddressEscapes(t *testing.T) {
	t.Parallel()

	input := `package sample

import "encoding/json"

func initialize(entries *map[string]int) error {
	*entries = make(map[string]int)
	return nil
}

func valid() error {
	var throughCall map[string]int
	err := initialize(&throughCall)
	if err != nil {
		return err
	}
	throughCall["key"] = 1

	var throughPointer map[string]int
	pointer := &throughPointer
	*pointer = make(map[string]int)
	throughPointer["key"] = 1

	var throughDeclaration map[string]int
	var declaredPointer = &throughDeclaration
	*declaredPointer = make(map[string]int)
	throughDeclaration["key"] = 1
	return nil
}

func unmarshalled(body []byte) []byte {
	var envelope map[string]json.RawMessage
	if json.Unmarshal(body, &envelope) != nil || envelope == nil {
		return body
	}
	envelope["result"] = nil

	var checked map[string]json.RawMessage
	if err := json.Unmarshal(body, &checked); err != nil {
		return body
	}
	checked["result"] = nil

	var filledInCondition map[string]json.RawMessage
	if json.Unmarshal(body, &filledInCondition) != nil {
		body = nil
	}
	filledInCondition["result"] = nil

	var guarded map[string]int
	if guarded == nil {
		return body
	}
	guarded["key"] = 1

	var panicked map[string]int
	if panicked == nil {
		panic("nil")
	}
	panicked["key"] = 1

	var elseWrite map[string]int
	if elseWrite == nil {
		body = nil
	} else {
		elseWrite["key"] = 1
	}
	return body
}
`
	result := runSemanticCorrectnessRules(t, input, []string{"nil-map-write"})
	if countPackageDiagnostics(result) != 0 {
		t.Fatalf("escaped nil-map result = %#v", result)
	}
}

func TestNilMapWriteKeepsNilnessAcrossOtherBranches(t *testing.T) {
	t.Parallel()

	input := `package sample

func log() {}

func reported(stop bool, other map[string]int) {
	var afterReturn map[string]int
	if stop {
		return
	}
	afterReturn["key"] = 1

	var insideCheck map[string]int
	if insideCheck == nil {
		insideCheck["key"] = 1
	}

	var notLeaving map[string]int
	if notLeaving == nil {
		log()
	}
	notLeaving["key"] = 1

	var conjunction map[string]int
	if conjunction == nil && stop {
		return
	}
	conjunction["key"] = 1

	var otherChecked map[string]int
	if other == nil {
		panic("other")
	}
	otherChecked["key"] = 1

	var jumped map[string]int
	if jumped == nil {
		goto fail
	}
	return
fail:
	log()
	jumped["key"] = 1
}
`
	result := runSemanticCorrectnessRules(t, input, []string{"nil-map-write"})
	if count := countPackageDiagnostics(result); count != 6 {
		t.Fatalf("nil-map-write count = %d, want 6; result = %#v", count, result)
	}
}

func TestNilMapWriteFollowsLoopSwitchAndSelectBodies(t *testing.T) {
	t.Parallel()

	input := `package sample

func reported(items []string, value any, ready chan int, done chan struct{}) {
	var inFor map[string]int
	for index := 0; index < len(items); index++ {
		inFor[items[index]] = index
	}

	var inRange map[string]int
	for index, item := range items {
		inRange[item] = index
	}

	var inLabeled map[string]int
outer:
	for _, item := range items {
		for range items {
			inLabeled[item] = 1
			continue outer
		}
	}

	var inSwitch map[string]int
	switch len(items) {
	case 0:
		inSwitch["empty"] = 1
	default:
		inSwitch["full"] = 1
	}

	var inTypeSwitch map[string]int
	switch value.(type) {
	case string:
		inTypeSwitch["string"] = 1
	}

	var inSelect map[string]int
	select {
	case received := <-ready:
		inSelect["ready"] = received
	case <-done:
		inSelect["done"] = 1
	}

	var afterLoop map[string]int
	for range items {
	}
	afterLoop["key"] = 1
}

func notReported(items []string, value any, ready chan map[string]int, other map[string]int) {
	var assignedInBody map[string]int
	for _, item := range items {
		if assignedInBody == nil {
			assignedInBody = make(map[string]int)
		}
		assignedInBody[item] = 1
	}

	var assignedLater map[string]int
	for _, item := range items {
		assignedLater[item] = 1
		assignedLater = make(map[string]int)
	}

	var assignedInPost map[string]int
	for index := 0; index < len(items); assignedInPost = make(map[string]int) {
		assignedInPost[items[index]] = index
		index++
	}

	var skipped map[string]int
	for _, item := range items {
		if skipped == nil {
			continue
		}
		skipped[item] = 1
	}

	var assignedInCase map[string]int
	switch len(items) {
	case 0:
		assignedInCase = make(map[string]int)
		assignedInCase["empty"] = 1
	}

	var checkedInCase map[string]int
	switch {
	case checkedInCase == nil:
		return
	default:
		checkedInCase["key"] = 1
	}

	var taggedSwitch map[string]int
	switch taggedSwitch == nil {
	case false:
		taggedSwitch["key"] = 1
	}

	var fallenThrough map[string]int
	switch len(items) {
	case 0:
		fallenThrough = make(map[string]int)
		fallthrough
	case 1:
		fallenThrough["key"] = 1
	}

	var received map[string]int
	select {
	case received = <-ready:
		received["key"] = 1
	}

	var afterAssigningLoop map[string]int
	for range items {
		afterAssigningLoop = make(map[string]int)
	}
	afterAssigningLoop["key"] = 1

	switch typed := value.(type) {
	case map[string]int:
		typed["key"] = 1
	}

	for range items {
		other["key"] = 1
	}
}
`
	result := runSemanticCorrectnessRules(t, input, []string{"nil-map-write"})
	lines := make([]int, 0)
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			lines = append(
				lines,
				strings.Count(input[:diagnostic.Range.Start], "\n") + 1,
			)
		}
	}
	slices.Sort(lines)
	want := []int{6, 11, 18, 26, 28, 34, 40, 42, 48}
	if !slices.Equal(lines, want) {
		t.Fatalf("nil-map-write lines = %v, want %v; result = %#v", lines, want, result)
	}
}

func TestNilMapWriteFollowsClosuresIncrementsAndHiddenAssignments(t *testing.T) {
	t.Parallel()

	input := `package sample

type Set map[string]struct{}

func (s *Set) Reset() { *s = Set{} }

func load() []string { return nil }

func fill(target *map[string]int) { *target = make(map[string]int) }

func reported(keys []string) {
	func() {
		var inClosure map[string]int
		inClosure["key"] = 1
	}()

	var incremented map[string]int
	incremented["key"]++
}

var packageClosure = func() {
	var inPackageClosure map[string]int
	inPackageClosure["key"] = 1
}

func notReported(keys []string) {
	var retried map[string]int
again:
	for _, key := range keys {
		retried[key] = 1
	}
	if retried == nil {
		retried = make(map[string]int)
		keys = load()
		goto again
	}

	var set Set
	for _, key := range keys {
		set.Reset()
		set[key] = struct{}{}
	}

	var valued Set
	reset := valued.Reset
	reset()
	valued["key"] = struct{}{}

	made := make(map[string]int)
	func() {
		made["key"] = 1
	}()

	var assignedByClosure map[string]int
	for _, key := range keys {
		func() {
			assignedByClosure = make(map[string]int)
		}()
		assignedByClosure[key] = 1
	}

	var addressed map[string]int
	for _, key := range keys {
		fill(&addressed)
		addressed[key] = 1
	}
}
`
	result := runSemanticCorrectnessRules(t, input, []string{"nil-map-write"})
	lines := make([]int, 0)
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			lines = append(
				lines,
				strings.Count(input[:diagnostic.Range.Start], "\n") + 1,
			)
		}
	}
	slices.Sort(lines)
	want := []int{14, 18, 23}
	if !slices.Equal(lines, want) {
		t.Fatalf("nil-map-write lines = %v, want %v; result = %#v", lines, want, result)
	}
}

func TestNilMapWriteFollowsCopiesNamedResultsAndSwitchGuards(t *testing.T) {
	t.Parallel()

	input := `package sample

func copied() {
	var source map[string]int
	duplicate := source
	duplicate["key"] = 1
}

func named() (result map[string]int) {
	result["key"] = 1
	return result
}

func caseChecked() {
	var checked map[string]int
	switch {
	case checked == nil:
		checked["key"] = 1
	}
}

func tagMentioned() {
	var tagged map[string]int
	switch len(tagged) {
	case 0:
		tagged["key"] = 1
	}
}

func notReported(other map[string]int) {
	var deadCase map[string]int
	switch {
	case deadCase != nil:
		deadCase["key"] = 1
	}

	var tagFalse map[string]int
	switch tagFalse == nil {
	case false:
		tagFalse["key"] = 1
	}

	var negated map[string]int
	if !(negated == nil) {
		negated["key"] = 1
	}

	var interfaceChecked map[string]int
	var boxed any = interfaceChecked
	if boxed == nil {
		return
	}
	interfaceChecked["key"] = 1
	_ = other
}

func undecided(first, second int, ready chan bool) {
	var ordered map[string]int
	if first < second {
		return
	}
	ordered["key"] = 1

	var received map[string]int
	if <-ready {
		return
	}
	received["key"] = 1
}
`
	result := runSemanticCorrectnessRules(t, input, []string{"nil-map-write"})
	lines := make([]int, 0)
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			lines = append(
				lines,
				strings.Count(input[:diagnostic.Range.Start], "\n") + 1,
			)
		}
	}
	slices.Sort(lines)
	want := []int{6, 10, 18, 26, 53, 62, 68}
	if !slices.Equal(lines, want) {
		t.Fatalf("nil-map-write lines = %v, want %v; result = %#v", lines, want, result)
	}
}

func TestDeferredLockAllowsIntentionalUnlockAndDeferredRelock(t *testing.T) {
	t.Parallel()

	input := `package sample

import "sync"

func temporarilyUnlock(lock *sync.Mutex) {
	lock.Unlock()
	defer lock.Lock()
	println("work without the lock")
}
`
	result := runSemanticCorrectnessRules(t, input, []string{"deferred-lock"})
	if countPackageDiagnostics(result) != 0 {
		t.Fatalf("intentional deferred relock result = %#v", result)
	}
}

func TestSemanticControlFlowPackReportsHighConfidenceDefects(t *testing.T) {
	t.Parallel()

	input := `package sample

import "io"

func acquire() (io.ReadCloser, error) { return nil, nil }

func open() error {
	resource, err := acquire()
	defer resource.Close()
	if err != nil { return err }
	return nil
}

func recurse(value int) int {
	return recurse(value)
}

func compare() bool {
	return any(42) == nil
}
`
	ruleIDs := []string{
		"defer-before-error-check",
		"impossible-interface-nil-comparison",
		"infinite-recursion",
	}
	result := runSemanticCorrectnessRules(t, input, ruleIDs)
	got := make(map[string]int)
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			got[diagnostic.RuleID]++
		}
	}
	for _, ruleID := range ruleIDs {
		if got[ruleID] != 1 {
			t.Fatalf(
				"%s diagnostic count = %d; result = %#v",
				ruleID,
				got[ruleID],
				result,
			)
		}
	}
}

func TestSemanticCorrectnessPackReportsConcreteTypedNilAndTemporaryQueryMutations(t *testing.T) {
	t.Parallel()

	input := `package sample

import "net/url"

func defects(parsed *url.URL, pointer *int) {
	_ = any(pointer) == nil
	parsed.Query()["key"] = []string{"value"}
	delete(parsed.Query(), "key")
}
`
	ruleIDs := []string{"impossible-interface-nil-comparison", "ineffective-url-query-mutation"}
	result := runSemanticCorrectnessRules(t, input, ruleIDs)
	want := map[string]int{
		"impossible-interface-nil-comparison": 1,
		"ineffective-url-query-mutation": 2,
	}
	got := make(map[string]int)
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			got[diagnostic.RuleID]++
		}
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

func TestSemanticControlFlowPackExcludesSafeNearbyCode(t *testing.T) {
	t.Parallel()

	input := `package sample

import "io"

func acquire() (io.ReadCloser, error) { return nil, nil }
func fallback() io.ReadCloser { return nil }

func open() error {
	resource, err := acquire()
	if err != nil { return err }
	defer resource.Close()
	return nil
}

func openWhenSuccessful() error {
	resource, err := acquire()
	defer resource.Close()
	if err == nil { return nil }
	return err
}

func replaceBeforeDefer() error {
	resource, err := acquire()
	resource = fallback()
	defer resource.Close()
	if err != nil { return err }
	return nil
}

func recurse(value int) int {
	if value == 0 { return 0 }
	return recurse(value - 1)
}

func compare(value any) bool {
	return value == nil
}
`
	ruleIDs := []string{
		"defer-before-error-check",
		"impossible-interface-nil-comparison",
		"infinite-recursion",
	}
	result := runSemanticCorrectnessRules(t, input, ruleIDs)
	if countPackageDiagnostics(result) != 0 {
		t.Fatalf("valid semantic control-flow result = %#v", result)
	}
}

func TestInfiniteRecursionReportsVoidSelfCall(t *testing.T) {
	t.Parallel()

	result := runSemanticCorrectnessRules(
		t,
		"package sample\n\nfunc recurse() { recurse() }\n",
		[]string{"infinite-recursion"},
	)
	if countPackageDiagnostics(result) != 1 {
		t.Fatalf("void recursion result = %#v", result)
	}
}

func TestInfiniteRecursionReportsMethodSelfCall(t *testing.T) {
	t.Parallel()

	result := runSemanticCorrectnessRules(
		t,
		"package sample\n\ntype worker struct{}\nfunc (worker worker) recurse() { worker.recurse() }\n",
		[]string{"infinite-recursion"},
	)
	if countPackageDiagnostics(result) != 1 {
		t.Fatalf("method recursion result = %#v", result)
	}
}

func TestSemanticCorrectnessPackReportsExactRanges(t *testing.T) {
	t.Parallel()

	tests := []struct {
		id string
		input string
		want string
	}{
		{
			id: "ignored-append-result",
			input: "package sample\nfunc run(items []int) { _ = append(items, 1) }\n",
			want: "append(items, 1)",
		},
		{
			id: "nil-map-write",
			input: "package sample\nfunc run() { var entries map[string]int; entries[\"key\"] = 1 }\n",
			want: "entries[\"key\"]",
		},
		{
			id: "ineffective-value-receiver-assignment",
			input: "package sample\ntype counter struct{ value int }; func (counter counter) run() { counter.value = 1 }\n",
			want: "counter.value",
		},
		{
			id: "nan-comparison",
			input: "package sample\nimport \"math\"\nfunc run(value float64) { _ = value == math.NaN() }\n",
			want: "value == math.NaN()",
		},
		{
			id: "integer-division-before-conversion",
			input: "package sample\nfunc run(left, right int) { _ = float64(left / right) }\n",
			want: "float64(left / right)",
		},
		{
			id: "ineffective-url-query-mutation",
			input: "package sample\nimport \"net/url\"\nfunc run(parsed *url.URL) { parsed.Query().Set(\"key\", \"value\") }\n",
			want: "parsed.Query().Set(\"key\", \"value\")",
		},
		{
			id: "deferred-lock",
			input: "package sample\nimport \"sync\"\nfunc run(lock *sync.Mutex) { (lock).Lock(); defer lock.Lock() }\n",
			want: "lock.Lock()",
		},
		{
			id: "defer-before-error-check",
			input: "package sample\nimport \"io\"\nfunc acquire() (io.ReadCloser, string, error) { return nil, \"\", nil }; " +
				"func run() error { resource, _, err := acquire(); defer resource.Close(); if err != nil { return err }; return nil }\n",
			want: "resource.Close()",
		},
		{
			id: "infinite-recursion",
			input: "package sample\nfunc recurse/**/() { recurse() }\n",
			want: "recurse()",
		},
		{
			id: "impossible-interface-nil-comparison",
			input: "package sample\nfunc run() { _ = any(42) == nil }\n",
			want: "any(42) == nil",
		},
	}
	for _, test := range tests {
		test := test
		t.Run(
			test.id,
			func(t *testing.T) {
				t.Parallel()
				result := runSemanticCorrectnessRules(
					t,
					test.input,
					[]string{test.id},
				)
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

func TestSemanticCorrectnessPackHonorsSharedPolicies(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/semanticpolicy\n\ngo 1.26.0\n",
	)
	suppressionHeader := ""
	for _, ruleID := range semanticCorrectnessRuleIDs() {
		suppressionHeader += "//glippy:ignore-file " + ruleID + " -- policy fixture\n"
	}
	suppressedPath := filepath.Join(root, "suppressed.go")
	generatedPath := filepath.Join(root, "generated", "generated.go")
	invalidPath := filepath.Join(root, "invalid", "invalid.go")
	writeFixture(t, suppressedPath, suppressionHeader + semanticDefectFixture)
	writeFixture(
		t,
		generatedPath,
		"// Code generated by fixture. DO NOT EDIT.\n" + semanticDefectFixture,
	)
	writeFixture(t, invalidPath, semanticDefectFixture + "\nvar invalid string = 1\n")

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	overrides := make(map[string]rules.Severity)
	for _, ruleID := range semanticCorrectnessRuleIDs() {
		overrides[ruleID] = rules.SeverityWarn
	}
	result, err := runFixturePackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: overrides,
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
		t.Fatalf("semantic policy result = %#v", result)
	}
	for _, file := range result.Files {
		switch file.Path {
		case suppressedPath:
			if len(file.Diagnostics) != 0 || len(file.Suppressed) != len(overrides) {
				t.Fatalf("suppressed semantic result = %#v", file)
			}
			got := make([]string, len(file.Suppressed))
			for index, suppressed := range file.Suppressed {
				got[index] = suppressed.Diagnostic.RuleID
			}
			slices.Sort(got)
			if !slices.Equal(got, semanticCorrectnessRuleIDs()) {
				t.Fatalf("suppressed semantic rules = %q", got)
			}
		case generatedPath, invalidPath:
			if len(file.Diagnostics) != 0 || len(file.Suppressed) != 0 {
				t.Fatalf("excluded semantic result = %#v", file)
			}
		default:
			t.Fatalf("unexpected semantic policy path %q", file.Path)
		}
	}

	selection, err := registry.ResolveOptions(
		rules.ResolveOptions{
			Presets: []rules.Preset{},
			Overrides: overrides,
			SourceGoVersion: "go1.24",
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(selection) != 0 {
		t.Fatalf("pre-minimum semantic selection = %#v", selection)
	}
	selection, err = registry.ResolveOptions(
		rules.ResolveOptions{
			Presets: []rules.Preset{},
			Overrides: overrides,
			SourceGoVersion: "go1.25",
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(selection) != len(overrides) {
		t.Fatalf("minimum-version semantic selection = %#v", selection)
	}
}

func BenchmarkSemanticCorrectnessPackPackageAnalysis(b *testing.B) {
	root := b.TempDir()
	writeFixture(
		b,
		filepath.Join(root, "go.mod"),
		"module example.com/semanticbenchmark\n\ngo 1.26.0\n",
	)
	writeFixture(b, filepath.Join(root, "sample.go"), semanticDefectFixture)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		b.Fatal(err)
	}
	overrides := make(map[string]rules.Severity)
	for _, ruleID := range semanticCorrectnessRuleIDs() {
		overrides[ruleID] = rules.SeverityWarn
	}
	benchmarkPackageRuns(
		b,
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: overrides,
			SourceGoVersion: "go1.26",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
		len(overrides),
	)
}

func semanticCorrectnessRuleIDs() []string {
	return []string{
		"defer-before-error-check",
		"deferred-lock",
		"ignored-append-result",
		"impossible-interface-nil-comparison",
		"ineffective-url-query-mutation",
		"ineffective-value-receiver-assignment",
		"infinite-recursion",
		"integer-division-before-conversion",
		"nan-comparison",
		"nil-map-write",
	}
}

func runSemanticCorrectnessRules(
	t *testing.T,
	input string,
	ruleIDs []string,
) analysis.PackageResult {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/semanticcorrectness\n\ngo 1.26.0\n",
	)
	writeFixture(t, filepath.Join(root, "sample.go"), input)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	overrides := make(map[string]rules.Severity, len(ruleIDs))
	for _, ruleID := range ruleIDs {
		overrides[ruleID] = rules.SeverityWarn
	}
	result, err := runFixturePackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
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

func TestInfiniteRecursionReportsSelfCallBeforeAnyExit(t *testing.T) {
	t.Parallel()

	input := `package sample

import "os"

type T struct{ n int }

func logged(x int) bool {
	println(x)
	return logged(x + 1)
	return true
}

func corrupted(p *int, n int) {
	x := 0
	corrupted(&x, n-1)
	if x != n {
		panic("stack is corrupted")
	}
}

func assigned(x int) int {
	if x > 0 {
		println(x)
	}
	y := assigned(x)
	return y
}

func (t T) Value() { t.Value() }

func (t T) Fresh() {
	x := T{}
	x.Fresh()
}

func guarded(x int) bool {
	println(x)
	if x > 10 {
		return true
	}
	return guarded(x + 1)
}

func jumped(x int) bool {
	if x > 10 {
		goto done
	}
	return jumped(x + 1)
done:
	return true
}

func looped(n int) {
	for range n {
		println(n)
	}
	looped(n)
}

func selected(c chan int) {
	select {
	case <-c:
	}
	selected(c)
}

func exits(code int) {
	os.Exit(code)
	exits(code)
}

func panics() {
	if true {
		panic("stop")
	}
	panics()
}

func nested(x int) {
	if x < 10 {
		nested(x + 1)
	} else {
		panic("bailout")
	}
}

func literal() {
	run := func() bool { return true }
	run()
	literal()
}

func goroutine() { go goroutine() }

func pair() (int, int) {
	a, b := 1, pair2()
	return a, b
}

func pair2() int { return 0 }

func (t T) Other() {
	if t.n == 0 {
		return
	}
	t.Value()
}

func (t T) String() string {
	return "{" + t.String() + "}"
}

func conditioned(x int) int {
	if conditioned(x) > 0 {
		println(x)
	}
	return 0
}

func fatalf(format string) {
	println(format)
	os.Exit(1)
}

func retry(n int) {
	if n > 5 {
		fatalf("gave up")
	}
	println(n)
	retry(n + 1)
}

func shortCircuit(x int) bool {
	return x > 10 && shortCircuit(x+1)
}

func deferred() {
	defer deferred()
}

func branchOnly(x int) int {
	if x > 0 {
		return branchOnly(x - 1)
	}
	return 0
}

func switched(x int) int {
	switch x {
	case 0:
		return 0
	}
	return switched(x - 1)
}

func loopReturn(values []int) int {
	for _, value := range values {
		if value > 0 {
			return value
		}
	}
	return loopReturn(values)
}

func loopBreak(values []int) int {
	for _, value := range values {
		if value > 0 {
			break
		}
	}
	return loopBreak(values)
}

func counted(n int) {
	for i := 0; i < n; i++ {
		println(i)
	}
	counted(n)
}

func typed(v any) {
	switch v.(type) {
	case int:
		return
	}
	typed(v)
}

func argument(x int) int {
	return add(argument(x), 1)
}

func add(a, b int) int { return a + b }

type S struct{ jobs chan int }

func (s *S) handle(int) {}

func (s *S) worker() {
	defer s.worker()
	for {
		s.handle(<-s.jobs)
	}
}

func exiting(code int) {
	defer exiting(code)
	println(code)
	os.Exit(code)
}

func deferredArgument(x int) int {
	defer println(deferredArgument(x))
	return 0
}
`
	result := runSemanticCorrectnessRules(t, input, []string{"infinite-recursion"})
	want := []string{
		"logged(x + 1)",
		"corrupted(&x, n-1)",
		"assigned(x)",
		"t.Value()",
		"x.Fresh()",
		"looped(n)",
		"selected(c)",
		"literal()",
		"t.String()",
		"conditioned(x)",
		"deferred()",
		"loopBreak(values)",
		"counted(n)",
		"argument(x)",
		"deferredArgument(x)",
	}
	got := make([]string, 0)
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			got = append(got, input[diagnostic.Range.Start:diagnostic.Range.End])
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("infinite recursion = %q, want %q", got, want)
	}
}

func TestNaNComparisonReportsOrderedAndHeldNaN(t *testing.T) {
	t.Parallel()

	input := `package sample

import "math"

var global = math.NaN()

var initialized = math.NaN() != 0

func direct(f float64) []bool {
	return []bool{f == math.NaN(), f > math.NaN(), math.NaN() <= f, f != math.NaN()}
}

func held(f float64) bool {
	x := math.NaN()
	if true {
		if f == x {
			return true
		}
	}
	return false
}

func declared(f float64) bool {
	var x = math.NaN()
	return x >= f
}

func reassigned(f float64) bool {
	x := math.NaN()
	x = f
	return f == x
}

func addressed(f float64) bool {
	x := math.NaN()
	keep(&x)
	return f == x
}

func incremented(f float64) bool {
	x := math.NaN()
	x++
	return f == x
}

func ranged(f float64, values []float64) bool {
	x := math.NaN()
	for _, x = range values {
	}
	return f == x
}

func captured(f float64) bool {
	x := math.NaN()
	func() { x = 0 }()
	return f == x
}

func later(f float64) bool {
	var x float64
	x = math.NaN()
	return f == x
}

func split(f float64) bool {
	x, y := math.NaN(), 1.0
	return f == x && f == y
}

func pair(f float64) bool {
	x, err := values()
	_ = err
	return f == x
}

func parameter(f, x float64) bool {
	return f == x
}

func packageLevel(f float64) bool {
	return f == global
}

func plus(f float64) bool {
	return f+1 == f
}

func keep(*float64) {}

func values() (float64, error) { return math.NaN(), nil }

func called(f float64) bool {
	return f == zero()
}

func zero() float64 { return 0 }

func afterward(f float64) bool {
	x := math.NaN()
	compared := f == x
	x = 1
	return compared && x == 1
}

func switched(f float64) int {
	switch f {
	case 0, math.NaN():
		return 1
	}
	return 0
}

func merged(f float64, ok bool) bool {
	x := math.NaN()
	if ok {
		x = 1
	}
	return f == x
}

func converted(f float32) bool {
	return f == float32(math.NaN())
}

func dynamic(f float64, nan func() float64) bool {
	literal := func() float64 { return math.NaN() }()
	return f == nan() || f == literal
}
`
	result := runSemanticCorrectnessRules(t, input, []string{"nan-comparison"})
	want := []string{
		"math.NaN() != 0",
		"f == math.NaN()",
		"f > math.NaN()",
		"math.NaN() <= f",
		"f != math.NaN()",
		"f == x",
		"x >= f",
		"f == x",
		"f == x",
		"f == x",
		"math.NaN()",
	}
	got := make([]string, 0)
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			got = append(got, input[diagnostic.Range.Start:diagnostic.Range.End])
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("nan comparison = %q, want %q", got, want)
	}
}
