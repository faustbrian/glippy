package rulecatalog_test

import (
	"strings"
	"testing"
)

const mapOrderHashEmbeddedInput = `package sample

import (
	"bytes"
	"crypto/sha256"
	"hash"
)

type Inner struct {
	log bytes.Buffer
	sum hash.Hash
}

func (*Inner) rebuild() {}

type Outer struct {
	Inner
	other Inner
}

type Linked struct{ *Inner }

type Generic[T any] struct {
	Inner
	value T
}

var held Outer

func normalize() {
	held.Inner.log.Reset()
}

func resetThroughEmbedded(m map[string]string, h *Outer) {
	for k := range m {
		h.log.WriteString(k)
	}
	h.Inner.rebuild()
	_ = sha256.Sum256(h.log.Bytes())
}

func writeThroughEmbedded(m map[string]string, h *Outer) {
	for k := range m {
		h.sum.Reset()
		h.Inner.sum.Write([]byte(k))
	}
	_ = h.sum.Sum(nil)
}

func resetPromoted(m map[string]string, h *Outer) {
	for k := range m {
		h.Inner.log.WriteString(k)
	}
	h.log.Reset()
	_ = sha256.Sum256(h.Inner.log.Bytes())
}

func handedOff(m map[string]string, h Outer) {
	p := &h.Inner
	for k := range m {
		h.log.WriteString(k)
	}
	_ = p
	_ = sha256.Sum256(h.log.Bytes())
}

func linked(m map[string]string, l Linked, keep func(Linked)) {
	for k := range m {
		l.log.WriteString(k)
	}
	keep(l)
	_ = sha256.Sum256(l.log.Bytes())
}

func generic(m map[string]string, g *Generic[int]) {
	for k := range m {
		g.log.WriteString(k)
	}
	g.Inner.rebuild()
	_ = sha256.Sum256(g.log.Bytes())
}

func packaged(m map[string]string) {
	for k := range m {
		held.log.WriteString(k)
	}
	_ = sha256.Sum256(held.log.Bytes())
}

func digestedPromoted(m map[string]string, h *Outer) {
	for k := range m {
		h.Inner.log.WriteString(k)
	}
	_ = sha256.Sum256(h.log.Bytes())
}

func resetElsewhere(m map[string]string, h *Outer) {
	for k := range m {
		h.log.WriteString(k)
	}
	h.other.rebuild()
	h.other.log.Reset()
	_ = sha256.Sum256(h.Inner.log.Bytes())
}
`

func TestMapOrderHashExpandsEmbeddedFields(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "map-order-hash", mapOrderHashEmbeddedInput)
	built := func(name string) string {
		return "this map range builds " +
			name +
			" in iteration order, and sha256.Sum256 then digests it, so the result differs between runs"
	}
	want := []string{built("h.Inner.log"), built("h.log")}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		for _, d := range diagnostics {
			t.Log(
				strings.Count(mapOrderHashEmbeddedInput[:d.Range.Start], "\n") + 1,
				d.Message,
			)
		}
		t.Fatalf("map-order-hash diagnostics = %d, want %d", len(diagnostics), len(want))
	}
	for index, diagnostic := range diagnostics {
		if diagnostic.Message != want[index] {
			t.Fatalf(
				"diagnostic[%d] = %q, want %q",
				index,
				diagnostic.Message,
				want[index],
			)
		}
	}
}
