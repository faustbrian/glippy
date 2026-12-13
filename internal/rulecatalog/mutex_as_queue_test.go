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

type counter struct {
	mu sync.Mutex
	stats sync.Mutex
	items []item
	drained int
}

func (c *counter) put(value item) {
	c.mu.Lock()
	c.items = append(c.items, value)
	c.mu.Unlock()
}

func (c *counter) loop() {
	for {
		c.mu.Lock()
		c.stats.Lock()
		c.drained++
		c.stats.Unlock()
		batch := c.items
		c.items = nil
		c.mu.Unlock()
		_ = batch
		c.mu.Lock()
		c.stats.Lock()
		first := c.items[0]
		c.items = c.items[1:]
		c.stats.Unlock()
		c.mu.Unlock()
		_ = first
	}
}

func (c *counter) begin() { go c.loop() }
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
			"c.items = nil",
			"c.items = c.items[1:]",
		},
	)
	messages := []string{
		"pending is a queue built from a lock: Add appends to it under mu and this drains it",
		"queue is a queue built from a lock: push appends to it under Mutex and this drains it",
		"seen is a queue built from a lock: record appends to it under lock and this drains it",
		"buffer is a queue built from a lock: record appends to it under lock and this drains it",
		"items is a queue built from a lock: put appends to it under mu and this drains it",
		"items is a queue built from a lock: put appends to it under mu and this drains it",
	}
	related := []string{
		"b.pending = append(b.pending, value)",
		"f.queue = append(f.queue, value)",
		"r.seen[value.id] = value",
		"r.buffer = append(r.buffer, value)",
		"c.items = append(c.items, value)",
		"c.items = append(c.items, value)",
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

	// Each near miss passes every condition but the one it names.
	input := `package sample

import "sync"

type item struct{ id int }

type cache struct {
	mu sync.Mutex
	entries []item
}

// No goroutine starts add or resetLoop.
func (c *cache) add(value item) {
	c.mu.Lock()
	c.entries = append(c.entries, value)
	c.mu.Unlock()
}

func (c *cache) resetLoop() {
	for {
		c.mu.Lock()
		snapshot := c.entries
		c.entries = nil
		c.mu.Unlock()
		_ = snapshot
	}
}

type worker struct {
	mu sync.Mutex
	other sync.Mutex
	locker sync.Locker
	own []item
	done []item
	free []item
	sized []item
	released []item
	guarded []item
	slots []item
}

func (w *worker) Add(value item) {
	w.mu.Lock()
	w.free = append(w.free, value)
	w.sized = append(w.sized, value)
	w.released = append(w.released, value)
	w.slots = append(w.slots, value)
	w.mu.Unlock()
	w.other.Lock()
	w.done = append(w.done, value)
	w.other.Unlock()
	w.locker.Lock()
	w.guarded = append(w.guarded, value)
	w.locker.Unlock()
}

func (w *worker) loop() {
	for {
		// Filled and drained only here.
		w.mu.Lock()
		w.own = append(w.own, item{})
		first := w.own[0]
		w.own = nil
		w.mu.Unlock()
		_ = first
		// Filled under other, drained under mu.
		w.mu.Lock()
		finished := w.done
		w.done = nil
		w.mu.Unlock()
		_ = finished
		// Reset without reading the field.
		w.mu.Lock()
		w.free = w.free[:0]
		w.mu.Unlock()
		// Only the length is read.
		w.mu.Lock()
		if len(w.sized) > 10 {
			w.sized = nil
		}
		w.mu.Unlock()
		// Drained after the unlock.
		w.mu.Lock()
		w.mu.Unlock()
		taken := w.released
		w.released = nil
		_ = taken
		// A sync.Locker is not tracked.
		w.locker.Lock()
		pending := w.guarded
		w.guarded = nil
		w.locker.Unlock()
		_ = pending
		// clear on a slice zeroes it but keeps its length.
		w.mu.Lock()
		_ = w.slots[0]
		clear(w.slots)
		w.mu.Unlock()
	}
}

func (w *worker) start() {
	go w.loop()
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
`
	result := runOnePedanticRule(t, "mutex-as-queue", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("mutex-as-queue negative result = %#v", result)
	}
}

func TestMutexAsQueueFollowsLockStateAcrossBranches(t *testing.T) {
	t.Parallel()

	// Source-order lock tracking missed these drains: an unlock in a branch
	// that leaves the function or loop does not release the lock for the
	// code after it, and a lock taken in a branch that returns is not held
	// after it.
	input := `package sample

import (
	"sync"
	"time"
)

type item struct{ id int }

func send([]item) {}

type flusher struct {
	mu sync.Mutex
	lines []item
}

func (f *flusher) Write(value item) {
	f.mu.Lock()
	f.lines = append(f.lines, value)
	f.mu.Unlock()
}

func (f *flusher) flush() {
	f.mu.Lock()
	if len(f.lines) == 0 {
		f.mu.Unlock()
		return
	}
	batch := f.lines
	f.lines = nil
	f.mu.Unlock()
	send(batch)
}

func (f *flusher) run() {
	for range time.Tick(time.Second) {
		f.flush()
	}
}

func (f *flusher) Start() { go f.run() }

type poller struct {
	mu sync.Mutex
	jobs []item
}

func (p *poller) Submit(value item) {
	p.mu.Lock()
	p.jobs = append(p.jobs, value)
	p.mu.Unlock()
}

func (p *poller) Start() {
	go func() {
	poll:
		for {
			p.mu.Lock()
			for len(p.jobs) == 0 {
				p.mu.Unlock()
				time.Sleep(time.Millisecond)
				continue poll
			}
			next := p.jobs[0]
			p.jobs = p.jobs[1:]
			p.mu.Unlock()
			_ = next
		}
	}()
}

type closer struct {
	mu sync.Mutex
	flushMu sync.Mutex
	closed bool
	events []item
}

func (c *closer) Record(value item) {
	c.flushMu.Lock()
	c.events = append(c.events, value)
	c.flushMu.Unlock()
}

func (c *closer) run(stop <-chan struct{}) {
	for {
		select {
		case <-stop:
			c.mu.Lock()
			defer c.mu.Unlock()
			c.closed = true
			return
		case <-time.After(time.Second):
		}
		c.flushMu.Lock()
		batch := c.events
		c.events = nil
		c.flushMu.Unlock()
		send(batch)
	}
}

func (c *closer) Start(stop <-chan struct{}) { go c.run(stop) }

type inbox struct {
	mu sync.Mutex
	messages []item
}

type server struct{ inbox inbox }

func (s *server) Deliver(value item) {
	s.inbox.mu.Lock()
	s.inbox.messages = append(s.inbox.messages, value)
	s.inbox.mu.Unlock()
}

func (s *server) serve() {
	for {
		s.inbox.mu.Lock()
		if len(s.inbox.messages) == 0 {
			s.inbox.mu.Unlock()
			continue
		}
		next := s.inbox.messages
		s.inbox.messages = nil
		s.inbox.mu.Unlock()
		send(next)
	}
}

func (s *server) Start() { go s.serve() }
`
	result := runOnePedanticRule(t, "mutex-as-queue", input)
	assertRuleRanges(
		t,
		input,
		result,
		"mutex-as-queue",
		"mutex-as-queue",
		[]string{
			"f.lines = nil",
			"p.jobs = p.jobs[1:]",
			"c.events = nil",
			"s.inbox.messages = nil",
		},
	)
	messages := []string{
		"lines is a queue built from a lock: Write appends to it under mu and this drains it",
		"jobs is a queue built from a lock: Submit appends to it under mu and this drains it",
		"events is a queue built from a lock: Record appends to it under flushMu and this drains it",
		"messages is a queue built from a lock: Deliver appends to it under mu and this drains it",
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message != messages[index] {
			t.Fatalf("mutex-as-queue diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestMutexAsQueueIgnoresDrainsWithoutTheLockOnEveryPath(t *testing.T) {
	t.Parallel()

	// Each drain is reached on some path without the mutex the fill holds.
	input := `package sample

import (
	"sync"
	"time"
)

type item struct{ id int }

func send([]item) {}

type ticker struct {
	mu sync.Mutex
	stopped bool
	ready []item
}

func (t *ticker) Push(value item) {
	t.mu.Lock()
	t.ready = append(t.ready, value)
	t.mu.Unlock()
}

// The stop case returns holding the lock; the drain after the select
// runs without it.
func (t *ticker) run(stop <-chan struct{}) {
	for {
		select {
		case <-stop:
			t.mu.Lock()
			defer t.mu.Unlock()
			t.stopped = true
			return
		case <-time.After(time.Second):
		}
		batch := t.ready
		t.ready = nil
		send(batch)
	}
}

func (t *ticker) Start(stop <-chan struct{}) { go t.run(stop) }

type handoff struct {
	mu sync.Mutex
	items []item
}

func (h *handoff) Put(value item) {
	h.mu.Lock()
	h.items = append(h.items, value)
	h.mu.Unlock()
}

// Only the first iteration holds the lock.
func (h *handoff) run() {
	h.mu.Lock()
	locked := true
	for {
		batch := h.items
		h.items = nil
		if locked {
			h.mu.Unlock()
			locked = false
		}
		send(batch)
	}
}

func (h *handoff) Start() { go h.run() }

type resumer struct {
	mu sync.Mutex
	idle bool
	work []item
	shared bool
	buf []item
}

func (r *resumer) Put(value item) {
	r.mu.Lock()
	r.work = append(r.work, value)
	r.buf = append(r.buf, value)
	r.mu.Unlock()
}

// Iterations after the continue run without the lock.
func (r *resumer) run() {
	r.mu.Lock()
	for {
		if r.idle {
			r.mu.Unlock()
			continue
		}
		batch := r.work
		r.work = nil
		send(batch)
	}
}

// Only shared instances lock.
func (r *resumer) loop() {
	for {
		if r.shared {
			r.mu.Lock()
		}
		batch := r.buf
		r.buf = nil
		if r.shared {
			r.mu.Unlock()
		}
		send(batch)
	}
}

func (r *resumer) Start() {
	go r.run()
	go r.loop()
}

type jumper struct {
	mu sync.Mutex
	paused bool
	queue []item
	pending []item
}

func (j *jumper) Put(value item) {
	j.mu.Lock()
	j.queue = append(j.queue, value)
	j.pending = append(j.pending, value)
	j.mu.Unlock()
}

// The goto reaches the drain after the unlock.
func (j *jumper) run() {
	for {
		j.mu.Lock()
		if j.paused {
			j.mu.Unlock()
			goto reset
		}
		_ = j.queue[0]
	reset:
		j.queue = nil
		if !j.paused {
			j.mu.Unlock()
		}
	}
}

// The fallthrough reaches the drain after the unlock.
func (j *jumper) loop() {
	for {
		j.mu.Lock()
		switch {
		case j.paused:
			j.mu.Unlock()
			fallthrough
		default:
			_ = j.pending[0]
			j.pending = nil
		}
		if !j.paused {
			j.mu.Unlock()
		}
	}
}

func (j *jumper) Start() {
	go j.run()
	go j.loop()
}

type shard struct {
	mu sync.Mutex
	queue []item
}

type pool struct{ shards []shard }

func (p *pool) Put(value item) {
	s := &p.shards[0]
	s.mu.Lock()
	s.queue = append(s.queue, value)
	s.mu.Unlock()
}

// A mutex reached through an index expression is not tracked.
func (p *pool) run() {
	for {
		p.shards[0].mu.Lock()
		batch := p.shards[0].queue
		p.shards[0].queue = nil
		p.shards[0].mu.Unlock()
		send(batch)
	}
}

func (p *pool) Start() { go p.run() }

type pair struct {
	mu sync.Mutex
	first bool
	items []item
	spare []item
}

func (p *pair) Put(value item) {
	p.mu.Lock()
	p.items = append(p.items, value)
	p.spare = append(p.spare, value)
	p.mu.Unlock()
}

// Each branch locks the mutex of a different value.
func (p *pair) run(other *pair) {
	for {
		if p.first {
			p.mu.Lock()
		} else {
			other.mu.Lock()
		}
		batch := p.items
		p.items = nil
		send(batch)
		if p.first {
			p.mu.Unlock()
		} else {
			other.mu.Unlock()
		}
	}
}

// After the first iteration only the other value's mutex is held.
func (p *pair) loop(other *pair) {
	p.mu.Lock()
	for {
		batch := p.spare
		p.spare = nil
		send(batch)
		p.mu.Unlock()
		other.mu.Lock()
	}
}

func (p *pair) Start(other *pair) {
	go p.run(other)
	go p.loop(other)
}

type poster struct {
	mu sync.Mutex
	idle bool
	queue []item
}

func (p *poster) Put(value item) {
	p.mu.Lock()
	p.queue = append(p.queue, value)
	p.mu.Unlock()
}

// The continue reaches the post statement after the unlock.
func (p *poster) run() {
	for ; ; p.queue = nil {
		p.mu.Lock()
		if p.idle {
			p.mu.Unlock()
			continue
		}
		send(p.queue)
	}
}

func (p *poster) Start() { go p.run() }

type nester struct {
	mu sync.Mutex
	idle bool
	locked bool
	items []item
	more []item
}

func (n *nester) Put(value item) {
	n.mu.Lock()
	n.items = append(n.items, value)
	n.more = append(n.more, value)
	n.mu.Unlock()
}

// The continue of the inner loop reaches the outer loop unlocked.
func (n *nester) run() {
	n.mu.Lock()
outer:
	for {
		batch := n.items
		n.items = nil
		send(batch)
		for n.idle {
			n.mu.Unlock()
			continue outer
		}
	}
}

// Only the first pass of the outer loop holds the lock in the inner one.
func (n *nester) loop() {
	n.mu.Lock()
	n.locked = true
	for {
		for range 2 {
			batch := n.more
			n.more = nil
			send(batch)
		}
		if n.locked {
			n.mu.Unlock()
			n.locked = false
		}
	}
}

func (n *nester) Start() {
	go n.run()
	go n.loop()
}

type switcher struct {
	mu sync.Mutex
	mode int
	items []item
	pending []item
}

func (s *switcher) Put(value item) {
	s.mu.Lock()
	s.items = append(s.items, value)
	s.pending = append(s.pending, value)
	s.mu.Unlock()
}

// A switch without a default may lock in none of its cases.
func (s *switcher) run() {
	for {
		switch s.mode {
		case 1:
			s.mu.Lock()
		}
		batch := s.items
		s.items = nil
		send(batch)
		if s.mode == 1 {
			s.mu.Unlock()
		}
	}
}

// Only the first call of the range function's body holds the lock.
func (s *switcher) loop(each func(func(int) bool)) {
	s.mu.Lock()
	locked := true
	for range each {
		batch := s.pending
		s.pending = nil
		send(batch)
		if locked {
			s.mu.Unlock()
			locked = false
		}
	}
}

func (s *switcher) Start(each func(func(int) bool)) {
	go s.run()
	go s.loop(each)
}
`
	result := runOnePedanticRule(t, "mutex-as-queue", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("mutex-as-queue negative result = %#v", result)
	}
}

func TestMutexAsQueueAcrossFilesAndTests(t *testing.T) {
	t.Parallel()

	result := runMutexAsQueue(
		t,
		map[string]string{
			"queue.go": "package sample\n\nimport \"sync\"\n\ntype queue[T any] struct {\n\tmu sync.Mutex\n\titems []T\n\tseen []T\n}\n\nfunc (q *queue[T]) Add(value T) {\n\tq.mu.Lock()\n\tq.items = append(q.items, value)\n\tq.seen = append(q.seen, value)\n\tq.mu.Unlock()\n}\n",
			"drain.go": "package sample\n\nfunc (q *queue[T]) run() {\n\tfor {\n\t\tq.mu.Lock()\n\t\tbatch := q.items\n\t\tq.items = nil\n\t\tq.mu.Unlock()\n\t\t_ = batch\n\t}\n}\n\nfunc (q *queue[T]) Start() { go q.run() }\n",
			"queue_test.go": "package sample\n\nimport \"testing\"\n\nfunc TestQueue(t *testing.T) {\n\tq := &queue[int]{}\n\tgo func() {\n\t\tfor {\n\t\t\tq.mu.Lock()\n\t\t\t_ = q.seen\n\t\t\tq.seen = q.seen[:0]\n\t\t\tq.mu.Unlock()\n\t\t}\n\t}()\n}\n",
		},
	)
	reported := make(map[string]int)
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			reported[filepath.Base(file.Path)]++
			if len(diagnostic.Related) != 0 ||
				diagnostic.Message !=
					strings.Split(diagnostic.Message, " ")[0] +
						" is a queue built from a lock: Add appends to it under mu and this drains it" {
				t.Fatalf("mutex-as-queue diagnostic = %#v", diagnostic)
			}
		}
	}
	if !reflect.DeepEqual(reported, map[string]int{"drain.go": 1, "queue_test.go": 1}) {
		t.Fatalf("mutex-as-queue reports by file = %#v, result = %#v", reported, result)
	}
}

func runMutexAsQueue(t *testing.T, files map[string]string) analysis.PackageResult {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/mutexasqueue\n\ngo 1.25.0\n",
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
			Overrides: map[string]rules.Severity{"mutex-as-queue": rules.SeverityWarn},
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
	if len(result.LoadDiagnostics) != 0 || len(result.SourceProblems) != 0 {
		t.Fatalf(
			"mutex-as-queue package load = diagnostics %#v, source problems %#v",
			result.LoadDiagnostics,
			result.SourceProblems,
		)
	}
	return result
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
