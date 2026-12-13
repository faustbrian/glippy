package rulecatalog_test

import (
	"path/filepath"
	"reflect"
	"strings"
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

func (c *cache) ElseReturns(ok bool) int {
	if ok {
		c.mu.Lock()
	} else {
		return 0
	}
	defer c.mu.Unlock()
	return c.Len() //@ diag else branch returns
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

func (c *cache) Exclusive(path string) {
	if path == "a" {
		c.mu.Lock()
		defer c.mu.Unlock()
	}
	if path == "b" {
		c.mu.Lock()
		defer c.mu.Unlock()
	}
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

// Only mutex-as-queue follows a mutex reached through an index.
func (c *cache) Indexed(children []child, i int) {
	children[i].mu.Lock()
	children[i].mu.Lock()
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

func TestReentrantLockFollowsPromotedMethodsAndClauseReleases(t *testing.T) {
	t.Parallel()

	first := `package sample

import "sync"

type base struct{ mu sync.Mutex }

func (b *base) bump() {
	b.mu.Lock()
	b.mu.Unlock()
}

type shared struct{ mu sync.Mutex }

func (s *shared) touch() {
	s.mu.Lock()
	s.mu.Unlock()
}

type counter int

func (n *counter) inc() { *n++ }

type cache struct {
	base
	*shared
	mu    sync.Mutex
	state sync.RWMutex
}

func (c *cache) self() *cache { return c }

func (c *cache) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return 0
}

func (c *cache) Promoted() {
	c.base.mu.Lock()
	defer c.base.mu.Unlock()
	c.bump() //@ diag promoted method
}

func (c *cache) PromotedPointer() {
	c.shared.mu.Lock()
	defer c.shared.mu.Unlock()
	c.touch() //@ diag promoted through a pointer
}

func (c *cache) ReadAgain() {
	c.state.RLock()
	c.state.RLock() //@ diag recursive read lock in one function
	c.state.RUnlock()
	c.state.RUnlock()
}

// Near misses.

func (c *cache) Expression() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return (*cache).Len(c)
}

func (c *cache) ThroughResult() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.self().Len()
}

func (c *cache) NonStruct(n *counter) {
	c.mu.Lock()
	defer c.mu.Unlock()
	n.inc()
}

func (c *cache) switchRelease(fast bool) {
	switch {
	case fast:
		c.mu.Unlock()
		c.mu.Lock()
	}
}

func (c *cache) selectRelease(done chan struct{}) {
	select {
	case <-done:
		c.mu.Unlock()
		c.mu.Lock()
	}
}

func (c *cache) Handoffs(done chan struct{}) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.switchRelease(true)
	c.selectRelease(done)
}

func (c *cache) labeledUnlock(again bool) {
unlock:
	c.mu.Unlock()
	if again {
		again = false
		goto unlock
	}
	c.mu.Lock()
}
`
	second := `package sample

func (c *cache) Other() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.Len() //@ diag across files
}
`
	got, want, messages := runAnnotatedRule(
		t,
		"reentrant-lock",
		map[string]string{"a.go": first, "b.go": second},
	)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("reentrant-lock lines = %v, want %v (%v)", got, want, messages)
	}
	if message := messages["a.go:52"];
		message !=
			"ReadAgain read-locks c.state again while holding it; a waiting writer makes a recursive read lock deadlock | c.state.RLock()" {
		t.Fatalf("reentrant-lock read message = %q", message)
	}
	result := runRulesInDirectory(t, writeReentrantFixture(t, second, first), "reentrant-lock")
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			if strings.HasSuffix(file.Path, "b.go") && len(diagnostic.Related) != 1 {
				t.Fatalf(
					"reentrant-lock across files related = %#v",
					diagnostic.Related,
				)
			}
		}
	}
}

func writeReentrantFixture(t *testing.T, second, first string) string {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/reentrant\n\ngo 1.25.0\n",
	)
	writeFixture(t, filepath.Join(root, "a.go"), first)
	writeFixture(t, filepath.Join(root, "b.go"), second)
	return root
}

func TestReentrantLockRejectsMissingContext(t *testing.T) {
	t.Parallel()

	rule := rules.NewReentrantLockRule().(rules.PackageRule)
	if _, err := rule.RunPackage(nil); err == nil {
		t.Fatal("reentrant-lock accepted a missing context")
	}
}

func TestReentrantLockSettlesOnMethodsReachedThroughTheirOwnType(t *testing.T) {
	t.Parallel()

	// Walk calls itself through next, so each round of summaries could lift
	// Walk's lock one field further; the rule must still finish, and a lock
	// lifted through a field must still match a held lock of that depth,
	// whether a method or a function literal holds it.
	input := `package sample

import "sync"

type node struct {
	mu   sync.Mutex
	next *node
	peer *node
	kids []*node
}

func (n *node) Walk() {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.next != nil {
		n.next.Walk()
	}
	for _, kid := range n.kids {
		kid.Walk()
	}
}

func (n *node) Again() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.Walk() //@ diag still reported
}

func (n *node) WalkNext() {
	n.next.Walk()
}

func (n *node) HoldNext() {
	n.next.mu.Lock()
	defer n.next.mu.Unlock()
	n.WalkNext() //@ diag lifted through next
}

func (n *node) WalkPeer() {
	n.peer.Walk()
}

func (n *node) HoldPeerInLiteral() {
	run := func() {
		n.peer.mu.Lock()
		defer n.peer.mu.Unlock()
		n.WalkPeer() //@ diag lifted through peer in a literal
	}
	run()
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
}

func TestReentrantLockSkipsFunctionsWithoutABody(t *testing.T) {
	t.Parallel()

	// A function implemented in assembly has a declaration but no body.
	input := `package sample

import "sync"

type cache struct {
	mu sync.Mutex
}

func external()

func (c *cache) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return 0
}

func (c *cache) Get() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	external()
	return c.Len() //@ diag still reported beside a body-less function
}
`
	got, want, messages := runAnnotatedRule(
		t,
		"reentrant-lock",
		map[string]string{
			"sample.go": input,
			"external.s": "#include \"textflag.h\"\n\nTEXT ·external(SB),NOSPLIT,$0-0\n\tRET\n",
		},
	)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("reentrant-lock lines = %v, want %v (%v)", got, want, messages)
	}
}
