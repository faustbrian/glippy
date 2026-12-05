package rulecatalog_test

import (
	"reflect"
	"testing"

	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestLeakedGuardedStateReportsGuardedFields(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"maps"
	"slices"
	"sync"
)

type cache struct {
	mu      sync.RWMutex
	keys    []string
	entries map[string]int
	config  []string
	count   int
}

func (c *cache) Add(key string, value int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.keys = append(c.keys, key)
	c.entries[key] = value
	c.count++
}

func (c *cache) Keys() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.keys //@ diag returned under a deferred unlock
}

func (c *cache) Entries() map[string]int {
	c.mu.Lock()
	entries := c.entries
	if len(entries) == 0 {
		return c.entries //@ diag map returned while locked
	}
	c.mu.Unlock()
	return entries
}

func (c *cache) Prefix(n int) []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.keys[:n] //@ diag slice expression shares the array
}

type locked struct {
	sync.Mutex
	items []int
}

func (l *locked) Push(item int) {
	l.Lock()
	l.items = append(l.items, item)
	l.Unlock()
}

func (l *locked) Items() []int {
	l.Lock()
	defer l.Unlock()
	return l.items //@ diag embedded mutex
}

func (c *cache) CopiedKeys() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return slices.Clone(c.keys)
}

func (c *cache) CopiedEntries() map[string]int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return maps.Clone(c.entries)
}

func (c *cache) Config() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.config
}

func (c *cache) Unlocked() []string {
	return c.keys
}

func (c *cache) Released() []string {
	c.mu.Lock()
	c.mu.Unlock()
	return c.keys
}

func (c *cache) Count() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.count
}

func (c *cache) Other(other *cache) []string {
	other.mu.Lock()
	defer other.mu.Unlock()
	return c.keys
}
`
	got, want, messages := runAnnotatedRule(
		t,
		"leaked-guarded-state",
		map[string]string{"sample.go": input},
	)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("leaked-guarded-state lines = %v, want %v (%v)", got, want, messages)
	}
	if message := messages["sample.go:28"];
		message !=
			"keys is returned while mu is locked, so the caller keeps using the guarded slice after the lock is released | c.keys" {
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

func TestGuardedStateAndLockOrderMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"leaked-guarded-state", "lock-order-inversion"} {
		rule, found := registry.Lookup(id)
		if !found {
			t.Fatalf("%s is not registered", id)
		}
		metadata := rule.Metadata()
		if metadata.Requirement != rules.RequireTypes ||
			!reflect.DeepEqual(
				metadata.Presets,
				[]rules.Preset{rules.PresetSuspicious},
			) ||
			metadata.DefaultSeverity != rules.SeverityWarn ||
			len(metadata.Examples) != 1 {
			t.Fatalf("%s metadata = %#v", id, metadata)
		}
	}
}
