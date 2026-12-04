package rulecatalog_test

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestMutexAsQueueReportsQueuesBuiltFromLocks(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"sync"
	"time"
)

type item struct{ id int }

func send([]item) {}

type batcher struct {
	mu sync.Mutex
	pending []item
}

func (b *batcher) Add(value item) {
	b.mu.Lock()
	b.pending = append(b.pending, value)
	b.mu.Unlock()
}

func (b *batcher) flush() {
	b.mu.Lock()
	batch := b.pending
	b.pending = nil
	b.mu.Unlock()
	send(batch)
}

func (b *batcher) run() {
	for range time.Tick(time.Second) {
		b.flush()
	}
}

func (b *batcher) Start() { go b.run() }

type fifo struct {
	sync.Mutex
	queue []item
}

func (f *fifo) push(value item) {
	f.Lock()
	defer f.Unlock()
	f.queue = append(f.queue, value)
}

func (f *fifo) consume() {
	go func() {
		for {
			f.Lock()
			if len(f.queue) > 0 {
				next := f.queue[0]
				f.queue = f.queue[1:]
				_ = next
			}
			f.Unlock()
		}
	}()
}

type registry struct {
	lock sync.RWMutex
	seen map[int]item
	buffer []item
}

func (r *registry) record(value item) {
	r.lock.Lock()
	r.seen[value.id] = value
	r.buffer = append(r.buffer, value)
	r.lock.Unlock()
}

func (r *registry) drain() {
	r.lock.Lock()
	for _, value := range r.seen {
		_ = value
	}
	clear(r.seen)
	send(r.buffer)
	r.buffer = r.buffer[:0]
	r.lock.Unlock()
}

func (r *registry) start() {
	go func() {
		for {
			r.drain()
		}
	}()
}
`
	result := runOnePedanticRule(t, "mutex-as-queue", input)
	assertRuleRanges(
		t,
		input,
		result,
		"mutex-as-queue",
		"mutex-as-queue",
		[]string{
			"b.pending = nil",
			"f.queue = f.queue[1:]",
			"clear(r.seen)",
			"r.buffer = r.buffer[:0]",
		},
	)
	messages := []string{
		"pending is a queue built from a lock: Add appends to it under mu and this drains it",
		"queue is a queue built from a lock: push appends to it under Mutex and this drains it",
		"seen is a queue built from a lock: record appends to it under lock and this drains it",
		"buffer is a queue built from a lock: record appends to it under lock and this drains it",
	}
	related := []string{
		"b.pending = append(b.pending, value)",
		"f.queue = append(f.queue, value)",
		"r.seen[value.id] = value",
		"r.buffer = append(r.buffer, value)",
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		start := strings.Index(input, related[index])
		if diagnostic.Message != messages[index] ||
			diagnostic.Help !=
				"pass the items to the consuming goroutine over a channel and keep the mutex for shared state" ||
			len(diagnostic.Related) != 1 ||
			diagnostic.Related[0].Range.Start != start ||
			diagnostic.Related[0].Range.End != start + len(related[index]) ||
			diagnostic.Related[0].Message != "items are added here" ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf("mutex-as-queue diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestMutexAsQueueIgnoresStateAndOtherShapes(t *testing.T) {
	t.Parallel()

	input := `package sample

import "sync"

type item struct{ id int }

type cache struct {
	mu sync.Mutex
	entries []item
	other sync.Mutex
	log []item
}

// Appends and resets with no goroutine in the package.
func (c *cache) add(value item) {
	c.mu.Lock()
	c.entries = append(c.entries, value)
	c.mu.Unlock()
}

func (c *cache) reset() {
	c.mu.Lock()
	snapshot := c.entries
	c.entries = nil
	c.mu.Unlock()
	_ = snapshot
}

type worker struct {
	mu sync.Mutex
	pending []item
	other sync.Mutex
	done []item
	free []item
	scratch []item
	own []item
}

func (w *worker) Add(value item) {
	w.mu.Lock()
	w.pending = append(w.pending, value)
	w.free = append(w.free, value)
	w.mu.Unlock()
	w.scratch = append(w.scratch, value)
	w.other.Lock()
	w.done = append(w.done, value)
	w.other.Unlock()
}

func (w *worker) loop() {
	// Same goroutine fills and drains its own queue.
	w.mu.Lock()
	w.own = append(w.own, item{})
	first := w.own[0]
	w.own = nil
	w.mu.Unlock()
	_ = first
	// Drained under a different mutex than the fill.
	w.mu.Lock()
	finished := w.done
	w.done = nil
	w.mu.Unlock()
	_ = finished
	// Reset without reading: a discard, not a consumer.
	w.mu.Lock()
	w.free = w.free[:0]
	w.mu.Unlock()
	// Not held at the drain.
	taken := w.scratch
	w.scratch = nil
	_ = taken
	// Only the length is read.
	w.mu.Lock()
	if len(w.free) > 10 {
		w.free = nil
	}
	w.mu.Unlock()
}

type owner struct {
	mu sync.Mutex
	held []item
}

func (o *owner) acquire(value item) {
	o.mu.Lock()
	o.held = append(o.held, value)
	o.mu.Unlock()
}

// Emptied once at shutdown: state, not a queue.
func (o *owner) shutdown() {
	o.mu.Lock()
	released := o.held
	o.held = nil
	o.mu.Unlock()
	_ = released
}

func (o *owner) close() { go o.shutdown() }

func (w *worker) start() {
	go w.loop()
	go func() {
		w.mu.Lock()
		w.pending = append(w.pending, item{})
		w.mu.Unlock()
	}()
}
`
	result := runOnePedanticRule(t, "mutex-as-queue", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("mutex-as-queue negative result = %#v", result)
	}
}

func TestMutexAsQueueMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	metadata, found := registry.Metadata("mutex-as-queue")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetNursery}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireTypes ||
		len(metadata.NodeInterests) != 0 ||
		!reflect.DeepEqual(
			metadata.Categories,
			[]rules.Category{rules.CategoryMaintainability, rules.CategorySuspicious},
		) ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		len(metadata.Fixes) != 0 ||
		len(metadata.KnownLimitations) != 3 {
		t.Fatalf("mutex-as-queue metadata = %#v, found = %v", metadata, found)
	}
}

func TestMutexAsQueueRejectsMissingTypeInformation(t *testing.T) {
	t.Parallel()

	rule := rules.NewMutexAsQueueRule().(rules.PackageRule)
	if findings, err := rule.RunPackage(nil); err == nil || findings != nil {
		t.Fatalf("RunPackage(nil) = %#v, %v", findings, err)
	}
}

func BenchmarkMutexAsQueuePackageAnalysis(b *testing.B) {
	root := b.TempDir()
	writeFixture(
		b,
		filepath.Join(root, "go.mod"),
		"module example.com/mutexasqueuebenchmark\n\ngo 1.25.0\n",
	)
	writeFixture(
		b,
		filepath.Join(root, "sample.go"),
		"package sample\nimport \"sync\"\ntype q struct {\n\tmu sync.Mutex\n\titems []int\n}\nfunc (s *q) add(v int) {\n\ts.mu.Lock()\n\ts.items = append(s.items, v)\n\ts.mu.Unlock()\n}\nfunc (s *q) drain() {\n\ts.mu.Lock()\n\t_ = s.items\n\ts.items = nil\n\ts.mu.Unlock()\n}\nfunc (s *q) start() { go s.drain() }\n",
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		b.Fatal(err)
	}
	benchmarkPackageRuns(
		b,
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{"mutex-as-queue": rules.SeverityWarn},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
		1,
	)
}
