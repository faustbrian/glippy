package rulecatalog_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func runGrowOnlyPackageState(t *testing.T, files map[string]string) analysis.PackageResult {
	t.Helper()
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/growonly\n\ngo 1.25.0\n")
	for name, content := range files {
		writeFixture(t, filepath.Join(root, name), content)
	}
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
				"grow-only-package-state": rules.SeverityWarn,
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

func TestGrowOnlyPackageStateReportsUnboundedPackageState(t *testing.T) {
	t.Parallel()

	input := `package sample

import "sync"

type session struct{}

var sessions = map[string]session{}

var (
	events []string
	hits map[string]int
	cache sync.Map
	pointerCache = &sync.Map{}
)

func login(id string, value session) { sessions[id] = value }

func record(event string) {
	events = append(events, event)
	hits[event]++
	hits[event] += 2
	cache.Store(event, true)
	_, _ = pointerCache.LoadOrStore(event, true)
}

func lookup(id string) (session, int, bool) {
	value, found := sessions[id]
	for range events {
	}
	_, _ = cache.Load(id)
	return value, len(events), found && hits != nil
}
`
	result := runGrowOnlyPackageState(t, map[string]string{"sample.go": input})
	assertRuleRanges(
		t,
		input,
		result,
		"grow-only-package-state",
		"grow-only-package-state",
		[]string{"sessions", "events", "hits", "cache", "pointerCache"},
	)
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Help !=
			"evict entries when they are no longer needed, check the size before adding, or move the state into an owned value with a lifetime" ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf("grow-only-package-state diagnostic[%d] = %#v", index, diagnostic)
		}
	}
	if result.Files[0].Diagnostics[0].Message !=
		`package variable "sessions" is added to at run time but never deleted from, cleared or replaced` {
		t.Fatalf(
			"grow-only-package-state message = %q",
			result.Files[0].Diagnostics[0].Message,
		)
	}
}

func TestGrowOnlyPackageStateIgnoresBoundedOrEscapingState(t *testing.T) {
	t.Parallel()

	input := `package sample

import "sync"

var (
	deleted = map[string]int{}
	cleared = map[string]int{}
	reset []string
	trimmed []string
	registry = map[string]func(){}
	escaped = map[string]int{}
	aliased = map[string]int{}
	addressed []string
	evicted sync.Map
	readOnly = map[string]int{"a": 1}
	Exported = map[string]int{}
	slots = make([]int, 4)
	testReset = map[string]int{}
)

func init() { registry["a"] = func() {} }

func add(key string) {
	deleted[key] = 1
	cleared[key] = 1
	reset = append(reset, key)
	trimmed = append(trimmed, key)
	escaped[key] = 1
	aliased[key] = 1
	addressed = append(addressed, key)
	evicted.Store(key, true)
	Exported[key] = 1
	slots[0] = 1
	testReset[key] = 1
}

func remove(key string) {
	delete(deleted, key)
	clear(cleared)
	reset = nil
	trimmed = trimmed[1:]
	use(escaped)
	other := aliased
	_ = other
	grow(&addressed)
	evicted.Delete(key)
	_ = readOnly[key]
}

func use(map[string]int) {}

func grow(*[]string) {}
`
	testInput := `package sample

import "testing"

func TestReset(t *testing.T) { clear(testReset) }
`
	result := runGrowOnlyPackageState(
		t,
		map[string]string{"sample.go": input, "sample_test.go": testInput},
	)
	diagnostics := 0
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			diagnostics++
			if diagnostic.Message !=
				`package variable "testReset" is added to at run time but never deleted from, cleared or replaced` {
				t.Fatalf(
					"grow-only-package-state unexpected diagnostic = %#v",
					diagnostic,
				)
			}
		}
	}
	if len(result.Files) != 2 || diagnostics != 1 {
		t.Fatalf(
			"grow-only-package-state files = %d, diagnostics = %d",
			len(result.Files),
			diagnostics,
		)
	}
}

func TestGrowOnlyPackageStateReportsDeferredStartupGrowth(t *testing.T) {
	t.Parallel()

	input := `package sample

import "net/http"

var (
	hits = map[string]int{}
	events []string
	sessions map[string]string
	cache map[string]string
)

func init() {
	http.HandleFunc("/", func(writer http.ResponseWriter, request *http.Request) {
		hits[request.URL.Path]++
	})
	go func() { events = append(events, "started") }()
	sessions = make(map[string]string)
}

func login(id string) { sessions[id] = "active" }

func remember(key, value string) {
	if cache == nil {
		cache = map[string]string{}
	}
	cache[key] = value
}
`
	result := runGrowOnlyPackageState(t, map[string]string{"sample.go": input})
	assertRuleRanges(
		t,
		input,
		result,
		"grow-only-package-state",
		"grow-only-package-state",
		[]string{"hits", "events", "sessions", "cache"},
	)
}

func TestGrowOnlyPackageStateIgnoresBoundedStartupAndShrunkState(t *testing.T) {
	t.Parallel()

	input := `package sample

import "sync"

var (
	cache = map[string]int{}
	resetCache = func() { cache = nil }
	events []string
	eventsRef = &events
	recent []string
	registry = map[string]int{}
	buffer []string
	table = map[string]int{}
	removed = map[string]int{}
	loaded sync.Map
	compared sync.Map
	cleared sync.Map
	ranged sync.Map
	assignedRange []string
)

func add(key string) {
	cache[key] = 1
	events = append(events, key)
	if len(recent) < 100 {
		recent = append(recent, key)
	}
	buffer = append(buffer, key)
	table[key] = 1
	removed[key] = 1
	loaded.Store(key, true)
	compared.Store(key, true)
	cleared.Store(key, true)
	ranged.Store(key, true)
	assignedRange = append(assignedRange, key)
}

func init() { register("a") }

func register(name string) { registry[name] = 1 }

func reset() {
	buffer = buffer[:0]
	table = make(map[string]int)
	_, _ = loaded.LoadAndDelete("a")
	_ = compared.CompareAndDelete("a", true)
	cleared.Clear()
	ranged.Range(func(key, _ any) bool {
		ranged.Delete(key)
		return true
	})
	for _, assignedRange = range [][]string{nil} {
	}
}
`
	second := `package sample

func forget(key string) { delete(removed, key) }
`
	result := runGrowOnlyPackageState(
		t,
		map[string]string{"sample.go": input, "second.go": second},
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("grow-only-package-state negative result = %#v", file.Diagnostics)
		}
	}
}

func TestGrowOnlyPackageStateFollowsStartupCallers(t *testing.T) {
	t.Parallel()

	input := `package sample

import "sync"

var (
	background = map[string]int{}
	registry = map[string]int{}
	registered = register("default")
	lazy map[string]int
	pointerCache *sync.Map
	addressCache *sync.Map
)

func init() {
	go collect("started")
	pointerCache = new(sync.Map)
	addressCache = &sync.Map{}
}

func collect(name string) { background[name]++ }

func register(name string) bool {
	registry[name] = 1
	return true
}

func remember(key string) {
	if nil == lazy {
		lazy = map[string]int{}
	}
	lazy[key] = 1
	pointerCache.Store(key, true)
	addressCache.Store(key, true)
}
`
	result := runGrowOnlyPackageState(t, map[string]string{"sample.go": input})
	assertRuleRanges(
		t,
		input,
		result,
		"grow-only-package-state",
		"grow-only-package-state",
		[]string{"background", "lazy", "pointerCache", "addressCache"},
	)
}

func TestGrowOnlyPackageStateReportsHelpersCalledFromStoredClosures(t *testing.T) {
	t.Parallel()

	input := `package sample

var (
	filled = map[string]int{}
	handler = func() { fill("x") }
)

func fill(name string) { filled[name] = 1 }
`
	result := runGrowOnlyPackageState(t, map[string]string{"sample.go": input})
	assertRuleRanges(
		t,
		input,
		result,
		"grow-only-package-state",
		"grow-only-package-state",
		[]string{"filled"},
	)
}
