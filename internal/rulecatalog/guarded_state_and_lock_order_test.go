package rulecatalog_test

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestLeakedGuardedStateReportsInPlaceGuardedFields(t *testing.T) {
	t.Parallel()

	files := map[string]string{
		"sample.go": `package sample

import (
	"maps"
	"slices"
	"sync"
)

type cache struct {
	mu       sync.RWMutex
	entries  map[string]int
	ordered  []string
	keys     []string
	snapshot []string
	lazy     map[string]int
	remote   []string
	config   []string
}

func (c *cache) Put(key string, value int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries[key] = value
	c.ordered = append(c.ordered, key)
	slices.Sort(c.ordered)
	c.keys = append(c.keys, key)
	c.snapshot = append(slices.Clone(c.snapshot), key)
	if c.lazy == nil {
		c.lazy = make(map[string]int)
	}
}

func (c *cache) Entries() map[string]int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.entries //@ diag map changed in place
}

func (c *cache) Ordered(n int) []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.ordered[:n] //@ diag slice sorted in place
}

func (c *cache) Keys() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.keys
}

func (c *cache) Snapshot() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.snapshot
}

func (c *cache) Lazy() map[string]int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.lazy
}

func (c *cache) Remote() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.remote
}

func (c *cache) Config() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.config
}

func (c *cache) Copied() map[string]int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return maps.Clone(c.entries)
}

func (c *cache) Released() map[string]int {
	c.mu.Lock()
	c.mu.Unlock()
	return c.entries
}

func (c *cache) Early(skip bool) map[string]int {
	if skip {
		c.mu.Lock()
		c.mu.Unlock()
		return nil
	}
	return c.entries
}

type registry struct {
	mu      sync.Mutex
	entries map[string]int
	pending []int
	loaded  []string
}

func (r *registry) Set(key string, value int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.entries = maps.Clone(r.entries)
	r.entries[key] = value
}

func (r *registry) Entries() map[string]int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.entries
}

func (r *registry) Pop() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	head := r.pending[0]
	r.pending = r.pending[1:]
	return head
}

func (r *registry) Pending() []int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.pending
}

func (r *registry) Reload(names []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.loaded = r.loaded[:len(r.loaded):len(r.loaded)]
	r.loaded = append(r.loaded, names...)
}

func (r *registry) Loaded() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.loaded
}

type queue struct {
	sync.Mutex
	items []int
}

func (q *queue) Reset() {
	q.Lock()
	q.items = q.items[:0]
	q.Unlock()
}

func (q *queue) Items() []int {
	q.Lock()
	defer q.Unlock()
	return q.items //@ diag truncated in place under an embedded mutex
}

type store struct {
	mu     sync.Mutex
	index  map[string]int
	buf    []byte
	window []int
}

func (s *store) Add(key string, value int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.index == nil {
		s.index = make(map[string]int)
	}
	s.index[key] = value
}

func (s *store) Index() map[string]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.index //@ diag written after a lazy initialization
}

func (s *store) Fill(data []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.buf = append(s.buf[:0], data...)
}

func (s *store) Buf() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf //@ diag overwritten through append to a truncation
}

func (s *store) Slide(value int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.window = s.window[1:]
	s.window[0] = value
}

func (s *store) Window() []int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.window //@ diag a reslice still shares the array
}

type cow struct {
	mu sync.Mutex
	m  map[string]int
}

func (c *cow) Set(kind int, key string, value int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch kind {
	case 1:
		c.m = maps.Clone(c.m)
		c.m[key] = value
	}
}

func (c *cow) All() map[string]int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.m
}

type ring struct {
	mu      sync.Mutex
	backing []int
	window  []int
	clipped []int
	joined  []int
	fresh   []int
}

func (r *ring) Load(n int, values []int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.window = r.backing[:n]
	r.window[0] = n
	r.clipped = slices.Clip(r.clipped)
	r.clipped[0] = n
	r.joined = append(r.backing[:0], values...)
	r.joined[0] = n
	r.fresh = append(r.fresh[:0:0], values...)
	r.fresh[0] = n
}

func (r *ring) Window() []int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.window //@ diag a slice of another field shares its array
}

func (r *ring) Clipped() []int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.clipped //@ diag slices.Clip keeps the array
}

func (r *ring) Joined() []int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.joined //@ diag append to a truncation of another field keeps its array
}

func (r *ring) Fresh() []int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.fresh
}
`,
		"remote.go": `package sample

func (c *cache) SetRemote(i int, value string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.remote[i] = value
}
`,
	}
	got, want, messages := runAnnotatedRule(t, "leaked-guarded-state", files)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("leaked-guarded-state lines = %v, want %v (%v)", got, want, messages)
	}
	entriesKey := ""
	for key, message := range messages {
		if strings.HasSuffix(message, "| c.entries") {
			entriesKey = key
		}
	}
	for key, message := range messages {
		if strings.HasSuffix(message, "| q.items") &&
			message !=
				"items is returned while q is locked, so the caller keeps using the guarded slice after the lock is released | q.items" {
			t.Fatalf("leaked-guarded-state embedded message %s = %q", key, message)
		}
	}
	if message := messages[entriesKey];
		message !=
			"entries is returned while mu is locked, so the caller keeps using the guarded map after the lock is released | c.entries" {
		t.Fatalf("leaked-guarded-state message = %q", message)
	}
}

func TestLockOrderInversionReportsOppositeOrders(t *testing.T) {
	t.Parallel()

	input := `package sample

import "sync"

type store struct {
	accounts sync.Mutex
	ledger   sync.RWMutex
	audit    sync.Mutex
}

var registry sync.Mutex

func (s *store) move() {
	s.accounts.Lock()
	defer s.accounts.Unlock()
	s.ledger.Lock() //@ diag accounts then ledger
	s.ledger.Unlock()
}

func (s *store) report() {
	s.ledger.RLock()
	s.accounts.Lock() //@ diag ledger then accounts
	s.accounts.Unlock()
	s.ledger.RUnlock()
}

func (s *store) register() {
	s.audit.Lock()
	defer s.audit.Unlock()
	s.lockRegistry() //@ diag through a call
}

func (s *store) lockRegistry() {
	registry.Lock()
	defer registry.Unlock()
}

func (s *store) sweep() {
	registry.Lock()
	defer registry.Unlock()
	s.audit.Lock() //@ diag registry then audit
	s.audit.Unlock()
}

func (s *store) consistent() {
	s.accounts.Lock()
	s.audit.Lock()
	s.audit.Unlock()
	s.accounts.Unlock()
}

func (s *store) alsoConsistent() {
	s.accounts.Lock()
	s.audit.Lock()
	s.audit.Unlock()
	s.accounts.Unlock()
}

func (s *store) sequential() {
	s.audit.Lock()
	s.audit.Unlock()
	s.accounts.Lock()
	s.accounts.Unlock()
}

func transfer(from, to *store) {
	from.accounts.Lock()
	to.accounts.Lock()
	to.accounts.Unlock()
	from.accounts.Unlock()
}
`
	got, want, messages := runAnnotatedRule(
		t,
		"lock-order-inversion",
		map[string]string{"sample.go": input},
	)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("lock-order-inversion lines = %v, want %v (%v)", got, want, messages)
	}
	if message := messages["sample.go:16"];
		message !=
			"move acquires s.ledger while holding s.accounts, but report acquires s.accounts while holding s.ledger, so the two can deadlock | s.ledger.Lock()" {
		t.Fatalf("lock-order-inversion message = %q", message)
	}
}

func TestLockOrderInversionFollowsBranchesGoroutinesAndFieldChains(t *testing.T) {
	t.Parallel()

	input := `package sample

import "sync"

type store struct {
	accounts sync.Mutex
	ledger   sync.Mutex
	audit    sync.Mutex
	cache    sync.Mutex
}

func (s *store) move() {
	s.accounts.Lock()
	defer s.accounts.Unlock()
	s.ledger.Lock() //@ diag accounts then ledger
	s.ledger.Unlock()
	s.audit.Lock() //@ diag accounts then audit
	s.audit.Unlock()
	s.cache.Lock()
	s.cache.Unlock()
}

func (s *store) closure() func() {
	return func() {
		s.ledger.Lock()
		s.accounts.Lock() //@ diag inside a function literal
		s.accounts.Unlock()
		s.ledger.Unlock()
	}
}

func (s *store) takeAccounts() {
	s.accounts.Lock()
	s.accounts.Unlock()
}

func (s *store) started() {
	s.ledger.Lock()
	defer s.ledger.Unlock()
	go s.takeAccounts()
}

func (s *store) tried() {
	if s.ledger.TryLock() {
		s.accounts.Lock()
		s.accounts.Unlock()
		s.ledger.Unlock()
	}
}

func (s *store) read(first bool) {
	if first {
		s.cache.Lock()
		defer s.cache.Unlock()
		return
	}
	s.accounts.Lock()
	s.accounts.Unlock()
}

func (s *store) conditional(audited bool) {
	if audited {
		s.audit.Lock()
		defer s.audit.Unlock()
	}
	s.accounts.Lock() //@ diag held after a branch that falls through
	s.accounts.Unlock()
}

type table struct{ sync.Mutex }

type database struct {
	users  table
	orders table
	meta   sync.Mutex
}

func (d *database) usersThenMeta() {
	d.users.Lock()
	d.meta.Lock()
	d.meta.Unlock()
	d.users.Unlock()
}

func (d *database) metaThenOrders() {
	d.meta.Lock()
	d.orders.Lock()
	d.orders.Unlock()
	d.meta.Unlock()
}

type SafeMap[V any] struct {
	mu     sync.Mutex
	values map[string]V
}

type registry struct {
	names  SafeMap[string]
	counts SafeMap[int]
	guard  sync.Mutex
}

func (r *registry) namesThenGuard() {
	r.names.mu.Lock()
	r.guard.Lock()
	r.guard.Unlock()
	r.names.mu.Unlock()
}

func (r *registry) guardThenCounts() {
	r.guard.Lock()
	r.counts.mu.Lock()
	r.counts.mu.Unlock()
	r.guard.Unlock()
}
`
	got, want, messages := runAnnotatedRule(
		t,
		"lock-order-inversion",
		map[string]string{"sample.go": input},
	)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("lock-order-inversion lines = %v, want %v (%v)", got, want, messages)
	}
}

func TestLockOrderInversionFollowsBreaksAndCalleeReleases(t *testing.T) {
	t.Parallel()

	input := `package sample

import "sync"

type bus struct {
	cache sync.Mutex
	audit sync.Mutex
	queue sync.Mutex
	log   sync.Mutex
}

func done() bool { return true }

func (b *bus) auditThenCache() {
	b.audit.Lock()
	b.cache.Lock()
	b.cache.Unlock()
	b.audit.Unlock()
}

func (b *bus) unlockThenBreak() {
	b.cache.Lock()
	for {
		if done() {
			b.cache.Unlock()
			break
		}
	}
	b.audit.Lock()
	b.audit.Unlock()
}

func (b *bus) labeledBreak() {
	b.cache.Lock()
outer:
	for {
		for {
			if done() {
				b.cache.Unlock()
				break outer
			}
		}
	}
	b.audit.Lock()
	b.audit.Unlock()
}

func (b *bus) switchBreak(kind int) {
	b.cache.Lock()
	switch kind {
	case 1:
		b.cache.Unlock()
		break
	default:
		b.cache.Unlock()
	}
	b.audit.Lock()
	b.audit.Unlock()
}

func (b *bus) logThenQueue() {
	b.log.Lock()
	b.queue.Lock()
	b.queue.Unlock()
	b.log.Unlock()
}

func (b *bus) publish() {
	b.queue.Lock()
	b.unlockAndNotify()
}

func (b *bus) unlockAndNotify() {
	b.queue.Unlock()
	b.log.Lock()
	b.log.Unlock()
}

func (b *bus) flushing() {
	b.queue.Lock()
	b.flush()
	b.queue.Unlock()
}

func (b *bus) flush() {
	if done() {
		b.queue.Unlock()
		b.log.Lock()
		b.log.Unlock()
		b.queue.Lock()
	}
}
`
	got, _, messages := runAnnotatedRule(
		t,
		"lock-order-inversion",
		map[string]string{"sample.go": input},
	)
	if len(got) != 0 {
		t.Fatalf("lock-order-inversion near misses = %v (%v)", got, messages)
	}
}

func TestLockOrderInversionCountsOnlyUnconditionalCalleeReleases(t *testing.T) {
	t.Parallel()

	input := `package sample

import "sync"

type bus struct {
	queue sync.Mutex
	log   sync.Mutex
}

func failed() bool { return false }

func (b *bus) logThenQueue() {
	b.log.Lock()
	b.queue.Lock() //@ diag log then queue
	b.queue.Unlock()
	b.log.Unlock()
}

func (b *bus) publish() {
	b.queue.Lock()
	b.record() //@ diag queue then log, the release is only an abort branch
	b.queue.Unlock()
}

func (b *bus) record() {
	if failed() {
		b.queue.Unlock()
		return
	}
	b.log.Lock()
	b.log.Unlock()
}
`
	got, want, messages := runAnnotatedRule(
		t,
		"lock-order-inversion",
		map[string]string{"sample.go": input},
	)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("lock-order-inversion lines = %v, want %v (%v)", got, want, messages)
	}
}

func TestLockOrderInversionLinksTheOppositeSite(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/lockorder\n\ngo 1.25.0\n",
	)
	input := `package sample

import "sync"

type pair struct {
	a sync.Mutex
	b sync.Mutex
}

func (p *pair) ab() {
	p.a.Lock()
	p.b.Lock()
	p.b.Unlock()
	p.a.Unlock()
}

func (p *pair) ba() {
	p.b.Lock()
	p.a.Lock()
	p.a.Unlock()
	p.b.Unlock()
}
`
	writeFixture(t, filepath.Join(root, "sample.go"), input)
	result := runOneRulePackages(t, root, "lock-order-inversion")
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 2 {
		t.Fatalf("lock-order-inversion result = %#v", result)
	}
	for _, diagnostic := range result.Files[0].Diagnostics {
		if len(diagnostic.Related) != 1 ||
			diagnostic.Related[0].Message != "the opposite order is taken here" {
			t.Fatalf("lock-order-inversion related = %#v", diagnostic.Related)
		}
		site := input[diagnostic.Range.Start:diagnostic.Range.End]
		related := input[diagnostic.Related[0].Range.Start:diagnostic.Related[0].Range.End]
		if site == related || (site != "p.b.Lock()" && site != "p.a.Lock()") {
			t.Fatalf("lock-order-inversion site %q related %q", site, related)
		}
	}
}

func TestGuardedStateAndLockOrderMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	for id, preset := range
		map[string]rules.Preset{
			"leaked-guarded-state": rules.PresetRestriction,
			"lock-order-inversion": rules.PresetSuspicious,
		} {
		rule, found := registry.Lookup(id)
		if !found {
			t.Fatalf("%s is not registered", id)
		}
		metadata := rule.Metadata()
		if metadata.Requirement != rules.RequireTypes ||
			!reflect.DeepEqual(metadata.Presets, []rules.Preset{preset}) ||
			metadata.DefaultSeverity != rules.SeverityWarn ||
			len(metadata.Examples) != 1 {
			t.Fatalf("%s metadata = %#v", id, metadata)
		}
	}
}
