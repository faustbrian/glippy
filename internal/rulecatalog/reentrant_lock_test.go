package rulecatalog_test

import (
	"reflect"
	"testing"

	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestReentrantLockReportsLocksTakenAgainWhileHeld(t *testing.T) {
	t.Parallel()

	input := `package sample

import "sync"

type cache struct {
	mu    sync.Mutex
	state sync.RWMutex
	items map[string]int
	inner child
	sync.Mutex
}

type child struct {
	mu sync.Mutex
}

var registry sync.Mutex

func (c *cache) Get(key string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.items[key]
}

func (c *cache) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.items)
}

func (c *cache) Sum(keys []string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	total := 0
	for _, key := range keys {
		total += c.Get(key) //@ diag direct callee
	}
	return total
}

func (c *cache) size() int {
	return c.Len()
}

func (c *cache) Describe() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.size() //@ diag transitive callee
}

func (c *cache) Twice() {
	c.mu.Lock()
	c.mu.Lock() //@ diag same function
	c.mu.Unlock()
	c.mu.Unlock()
}

func (c *cache) read() int {
	c.state.RLock()
	defer c.state.RUnlock()
	return len(c.items)
}

func (c *cache) ReadTwice() int {
	c.state.RLock()
	defer c.state.RUnlock()
	return c.read() //@ diag recursive read lock
}

func (c *cache) embedded() {
	c.Lock()
	defer c.Unlock()
	c.lockEmbedded() //@ diag promoted mutex
}

func (c *cache) lockEmbedded() {
	c.Lock()
	c.Unlock()
}

func (k *child) touch() {
	k.mu.Lock()
	k.mu.Unlock()
}

func (c *cache) Nested() {
	c.inner.mu.Lock()
	defer c.inner.mu.Unlock()
	c.inner.touch() //@ diag field receiver
}

func lockRegistry() {
	registry.Lock()
	registry.Unlock()
}

func Register() {
	registry.Lock()
	defer registry.Unlock()
	lockRegistry() //@ diag package mutex
}

// Near misses.

func (c *cache) Released() int {
	c.mu.Lock()
	count := len(c.items)
	c.mu.Unlock()
	return count + c.Len()
}

func (c *cache) Branch(fast bool) int {
	c.mu.Lock()
	if fast {
		c.mu.Unlock()
		return c.Len()
	}
	defer c.mu.Unlock()
	return len(c.items)
}

func (c *cache) Other(other *cache) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return other.Len()
}

func (c *cache) DifferentMutex() int {
	c.state.Lock()
	defer c.state.Unlock()
	return c.Len()
}

func (c *cache) Async() {
	c.mu.Lock()
	defer c.mu.Unlock()
	go c.Len()
	go func() { c.Len() }()
}

func (c *cache) unlockFirst() {
	c.mu.Unlock()
	c.mu.Lock()
}

func (c *cache) Handoff() {
	c.mu.Lock()
	c.unlockFirst()
	c.mu.Unlock()
}

func (c *cache) Literal() func() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return func() int { return c.Len() }
}

func (k *child) Sibling(other *cache) {
	k.mu.Lock()
	defer k.mu.Unlock()
	other.inner.touch()
}

func (c *cache) TwoInstances(a, b *cache) {
	a.mu.Lock()
	b.mu.Lock()
	b.mu.Unlock()
	a.mu.Unlock()
}

func (c *cache) recurse(depth int) int {
	if depth == 0 {
		return c.Len()
	}
	return c.recurse(depth - 1)
}

func (c *cache) Loop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.loopHelper()
}

func (c *cache) loopHelper() {
	c.loopHelper2()
}

func (c *cache) loopHelper2() {
	c.loopHelper()
}
`
	got, want, messages := runAnnotatedRule(
		t,
		"reentrant-lock",
		map[string]string{"sample.go": input},
	)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("reentrant-lock lines = %v, want %v (%v)", got, want, messages)
	}
	for line, message := range
		map[string]string{
			"sample.go:36": "c.Get locks c.mu, which Sum already holds, so the call deadlocks | c.Get(key)",
			"sample.go:48": "c.size locks c.mu, which Describe already holds, so the call deadlocks | c.size()",
			"sample.go:53": "Twice locks c.mu again while holding it, so it deadlocks | c.mu.Lock()",
			"sample.go:67": "c.read read-locks c.state, which ReadTwice already holds; a waiting writer makes a recursive read lock deadlock | c.read()",
			"sample.go:100": "lockRegistry locks registry, which Register already holds, so the call deadlocks | lockRegistry()",
		} {
		if messages[line] != message {
			t.Fatalf("reentrant-lock %s = %q, want %q", line, messages[line], message)
		}
	}
}

func TestReentrantLockLinksTheHeldLock(t *testing.T) {
	t.Parallel()

	input := `package sample

import "sync"

type cache struct{ mu sync.Mutex }

func (c *cache) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return 0
}

func (c *cache) Sum() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.Len()
}
`
	result := runRulesOnSource(t, input, "reentrant-lock")
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != 1 || len(diagnostics[0].Related) != 2 {
		t.Fatalf("reentrant-lock diagnostics = %#v", diagnostics)
	}
	held := diagnostics[0].Related[0]
	again := diagnostics[0].Related[1]
	if input[held.Range.Start:held.Range.End] != "c.mu.Lock()" ||
		held.Label != "c.mu locked here" ||
		input[again.Range.Start:again.Range.End] != "c.mu.Lock()" ||
		again.Label != "and locked again here" ||
		again.Range.Start >= held.Range.Start {
		t.Fatalf("reentrant-lock related = %#v", diagnostics[0].Related)
	}
}

func TestLockingAndChannelRulesMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	for id, preset := range map[string]rules.Preset{"reentrant-lock": rules.PresetSuspicious} {
		rule, found := registry.Lookup(id)
		if !found {
			t.Fatalf("%s is not registered", id)
		}
		metadata := rule.Metadata()
		if !reflect.DeepEqual(metadata.Presets, []rules.Preset{preset}) ||
			metadata.DefaultSeverity != rules.SeverityWarn ||
			len(metadata.Examples) != 1 {
			t.Fatalf("%s metadata = %#v", id, metadata)
		}
	}
}
