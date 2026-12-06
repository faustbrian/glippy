package rulecatalog_test

import (
	"reflect"
	"testing"

	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestCopiedBufferReportsCopySites(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"bytes"
	"fmt"
	"strings"
)

type report struct {
	out  strings.Builder
	name string
}

type pair [2]bytes.Buffer

func (r report) title() string { //@ diag value receiver
	return r.name
}

func write(out strings.Builder) {} //@ diag value parameter

func copies(builder *strings.Builder, buffer bytes.Buffer, r *report, ch chan bytes.Buffer) bytes.Buffer { //@ diag buffer parameter
	copied := *builder //@ diag dereference
	_ = copied
	var declared = r.out //@ diag field
	_ = declared
	fmt.Println(buffer) //@ diag argument
	ch <- buffer //@ diag send
	kept := report{out: r.out} //@ diag composite literal element
	_ = kept
	var pairs []pair
	for _, p := range pairs { //@ diag range value
		_ = p
	}
	whole := *r //@ diag struct holding a builder
	_ = whole
	if len(pairs) > 0 {
		return pairs[0][0] //@ diag return of a shared element
	}
	return buffer
}
`
	got, want, messages := runAnnotatedRule(
		t,
		"copied-buffer",
		map[string]string{"sample.go": input},
	)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("copied-buffer lines = %v, want %v (%v)", got, want, messages)
	}
	for key, message := range
		map[string]string{
			"sample.go:20": "this parameter copies a strings.Builder by value: writing to the copy panics once the original has been used | strings.Builder",
			"sample.go:27": "this call copies a bytes.Buffer by value: the copy shares its contents with the original | buffer",
		} {
		if messages[key] != message {
			t.Fatalf("copied-buffer %s = %q, want %q", key, messages[key], message)
		}
	}
}

func TestCopiedBufferIgnoresPointersAndNewValues(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"bytes"
	"strings"
	"unsafe"
)

type holder struct {
	out *strings.Builder
	parts []bytes.Buffer
	byName map[string]bytes.Buffer
}

func newBuffer() bytes.Buffer { return bytes.Buffer{} }

func freshBuffer() *bytes.Buffer { return new(bytes.Buffer) }

func moved() bytes.Buffer {
	var local bytes.Buffer
	local.WriteString("x")
	fresh := *freshBuffer()
	_ = unsafe.Sizeof(fresh)
	return local
}

func (h *holder) write(builder *strings.Builder) string {
	builder.WriteString("x")
	fresh := strings.Builder{}
	_ = fresh.Len()
	made := newBuffer()
	_ = made.Len()
	other := h
	_ = other
	_ = len(h.parts)
	for index := range h.parts {
		h.parts[index].Reset()
	}
	for _, part := range h.byName {
		_ = part.Len()
	}
	return builder.String()
}
`
	got, _, messages := runAnnotatedRule(
		t,
		"copied-buffer",
		map[string]string{"sample.go": input},
	)
	if len(got) != 1 || got[0] != "sample.go:39" {
		t.Fatalf("copied-buffer near misses = %v (%v)", got, messages)
	}
}

func TestCopiedBufferReportsLoopVariablesAndSharedReturns(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"bytes"
	"strings"
)

type both struct {
	buffer  bytes.Buffer
	builder strings.Builder
}

func loop(n int) {
	for out := (strings.Builder{}); out.Len() < n; out.WriteString("x") { //@ diag loop variable
	}
}

func captured() func() bytes.Buffer {
	var shared bytes.Buffer
	return func() bytes.Buffer {
		return shared //@ diag captured buffer is not this function's own
	}
}

func mixed() both {
	var value both
	return value //@ diag holds a builder too
}

func moved() bytes.Buffer {
	var local bytes.Buffer
	return local
}

var kept *bytes.Buffer

func addressed() bytes.Buffer {
	var local bytes.Buffer
	kept = &local
	return local //@ diag the address lives on
}

type holder struct{ buf bytes.Buffer }

func fieldAddressed() holder {
	var h holder
	kept = &h.buf
	return h //@ diag a field's address lives on
}

func elementAddressed() [1]bytes.Buffer {
	var a [1]bytes.Buffer
	kept = &a[0]
	return a //@ diag an element's address lives on
}

func sliced() [1]bytes.Buffer {
	var a [1]bytes.Buffer
	keptAll = a[:]
	return a //@ diag a slice of the array lives on
}

var keptAll []bytes.Buffer

func methodValue() (bytes.Buffer, func(string) (int, error)) {
	var b bytes.Buffer
	write := b.WriteString
	return b, write //@ diag the method value holds its address
}

func calledMethod() bytes.Buffer {
	var b bytes.Buffer
	b.WriteString("x")
	return b
}

type embedded struct{ bytes.Buffer }

func promotedCall() embedded {
	var e embedded
	e.WriteString("x")
	return e
}

type sink struct{ buf bytes.Buffer }

var sinks []*sink

func (s *sink) register() { sinks = append(sinks, s) }

func registered() sink {
	var s sink
	s.register()
	return s //@ diag a pointer method may keep its receiver
}

type counter struct{ n int }

func (c *counter) inc() { c.n++ }

type msg struct {
	buf   bytes.Buffer
	meta  map[string]string
	count counter
	ids   [2]int
	next  *sink
}

func decode(data []byte, scan func(any)) msg {
	var m msg
	scan(&m.meta)
	m.count.inc()
	tick := m.count.inc
	tick()
	_ = m.ids[:]
	register := m.next.register
	register()
	return m
}

type embeddedCounter struct {
	buf bytes.Buffer
	counter
}

func promotedCounter() embeddedCounter {
	var m embeddedCounter
	m.inc()
	tick := m.inc
	tick()
	return m
}

type keeper struct{ buf bytes.Buffer }

var keepers []*keeper

func (k *keeper) keep() { keepers = append(keepers, k) }

type embeddedKeeper struct {
	keeper
	name string
}

func promotedKeeper() embeddedKeeper {
	var e embeddedKeeper
	e.keep()
	return e //@ diag the embedded helper holds the buffer and keeps its address
}

type viaPointer struct {
	buf bytes.Buffer
	*sink
}

func promotedThroughPointer() viaPointer {
	var v viaPointer
	register := v.register
	register()
	return v
}

func closed() (bytes.Buffer, func()) {
	var local bytes.Buffer
	write := func() { local.WriteString("x") }
	return local, write //@ diag a closure keeps using it
}
`
	got, want, messages := runAnnotatedRule(
		t,
		"copied-buffer",
		map[string]string{"sample.go": input},
	)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("copied-buffer lines = %v, want %v (%v)", got, want, messages)
	}
}

func TestCopiedBufferMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	rule, found := registry.Lookup("copied-buffer")
	if !found {
		t.Fatal("copied-buffer is not registered")
	}
	metadata := rule.Metadata()
	if metadata.Requirement != rules.RequireTypes ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetSuspicious}) ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		len(metadata.Examples) != 1 {
		t.Fatalf("copied-buffer metadata = %#v", metadata)
	}
}
