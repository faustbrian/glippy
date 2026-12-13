package rulecatalog_test

import (
	"strings"
	"testing"
)

const mapOrderHashReorderInput = `package sample

import (
	"bytes"
	"crypto/sha256"
	"slices"
	"sort"
	"strings"
)

type byteOrder []byte

func (b byteOrder) Len() int { return len(b) }
func (b byteOrder) Less(i, j int) bool { return b[i] < b[j] }
func (b byteOrder) Swap(i, j int) { b[i], b[j] = b[j], b[i] }

type holder struct{ log bytes.Buffer }

func (*holder) rebuild() {}

func (holder) peek() {}

type wrapper struct{ inner holder }

func less(a, b byte) int { return int(a) - int(b) }

func fresh() []byte { return nil }

func two() ([]byte, error) { return nil, nil }

func wrap(order sort.Interface) sort.Interface { return order }

func instantiated(m map[string]string) {
	var generic []byte
	for k := range m {
		generic = append(generic, k...)
	}
	slices.Sort[[]byte](generic)
	_ = sha256.Sum256(generic)
	var listed []byte
	for k := range m {
		listed = append(listed, k...)
	}
	slices.SortFunc[[]byte, byte](listed, less)
	_ = sha256.Sum256(listed)
	var descending []byte
	for k := range m {
		descending = append(descending, k...)
	}
	sort.Sort(sort.Reverse(byteOrder(descending)))
	_ = sha256.Sum256(descending)
}

func wrapped(m map[string]string) {
	var hidden []byte
	for k := range m {
		hidden = append(hidden, k...)
	}
	sort.Sort(wrap(byteOrder(hidden)))
	_ = sha256.Sum256(hidden)
}

func sorted(m map[string]string) {
	var tags []byte
	for k := range m {
		tags = append(tags, k...)
	}
	slices.Sort(tags)
	_ = sha256.Sum256(tags)
	var funced []byte
	for k := range m {
		funced = append(funced, k...)
	}
	slices.SortFunc(funced[1:], less)
	_ = sha256.Sum256(funced)
	var stable []byte
	for k := range m {
		stable = append(stable, k...)
	}
	slices.SortStableFunc(stable, less)
	_ = sha256.Sum256(stable)
	var sliced []byte
	for k := range m {
		sliced = append(sliced, k...)
	}
	sort.Slice(sliced, func(i, j int) bool { return sliced[i] < sliced[j] })
	_ = sha256.Sum256(sliced)
	var kept []byte
	for k := range m {
		kept = append(kept, k...)
	}
	sort.SliceStable(kept, func(i, j int) bool { return kept[i] < kept[j] })
	_ = sha256.Sum256(kept)
	var ordered []byte
	for k := range m {
		ordered = append(ordered, k...)
	}
	sort.Sort(byteOrder(ordered))
	_ = sha256.Sum256(ordered)
	var buf bytes.Buffer
	for k := range m {
		buf.WriteString(k)
	}
	sort.Stable(byteOrder(buf.Bytes()[1:]))
	_ = sha256.Sum256(buf.Bytes())
	var viewed bytes.Buffer
	for k := range m {
		viewed.WriteString(k)
	}
	view := viewed.Bytes()
	slices.Sort(view)
	_ = sha256.Sum256(viewed.Bytes())
	var declared bytes.Buffer
	for k := range m {
		declared.WriteString(k)
	}
	var tail = declared.Bytes()[2:]
	slices.Sort(tail)
	_ = sha256.Sum256(declared.Bytes())
}

func rebuilt(m map[string]string, h *holder) {
	for k := range m {
		h.log.WriteString(k)
	}
	h.rebuild()
	_ = sha256.Sum256(h.log.Bytes())
}

func valued(m map[string]string) {
	var w wrapper
	for k := range m {
		w.inner.log.WriteString(k)
	}
	w.inner.rebuild()
	_ = sha256.Sum256(w.inner.log.Bytes())
}

func prepared(m map[string]string) {
	var h holder
	h.rebuild()
	for k := range m {
		h.log.WriteString(k)
	}
	_ = sha256.Sum256(h.log.Bytes())
}

func bound(m map[string]string, h *holder) {
	for k := range m {
		h.log.WriteString(k)
	}
	again := h.rebuild
	again()
	_ = sha256.Sum256(h.log.Bytes())
}

func copied(m map[string]string, hv holder, b *strings.Builder) {
	var tags []byte
	for k := range m {
		tags = append(tags, k...)
	}
	c := slices.Clone(tags)
	slices.Sort(c)
	_ = sha256.Sum256(tags)
	var reversed []byte
	for k := range m {
		reversed = append(reversed, k...)
	}
	slices.Reverse(reversed)
	_ = sha256.Sum256(reversed)
	var early []byte
	slices.Sort(early)
	for k := range m {
		early = append(early, k...)
	}
	_ = sha256.Sum256(early)
	for k := range m {
		b.WriteString(k)
	}
	slices.Sort([]byte(b.String()))
	_ = sha256.Sum256([]byte(b.String()))
	for k := range m {
		hv.log.WriteString(k)
	}
	hv.peek()
	hv.log.Grow(1)
	_ = sha256.Sum256(hv.log.Bytes())
	var other, unrelated []byte
	for k := range m {
		other = append(other, k...)
	}
	slices.Sort(unrelated)
	slices.Sort(fresh())
	sort.IntSlice(nil).Sort()
	var failure error
	_ = failure.Error()
	spare, _ := two()
	var first, second = two()
	var empty []byte
	unbound := &holder{}
	unbound.rebuild()
	_, _, _, _ = spare, first, second, empty
	_ = sha256.Sum256(other)
}
`

func TestMapOrderHashSkipsInPlaceReordersAndPointerMethods(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "map-order-hash", mapOrderHashReorderInput)
	built := func(name string) string {
		return "this map range builds " +
			name +
			" in iteration order, and sha256.Sum256 then digests it, so the result differs between runs"
	}
	want := []string{
		built("hidden"),
		built("tags"),
		built("reversed"),
		built("early"),
		built("b"),
		built("hv.log"),
		built("other"),
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		for _, d := range diagnostics {
			t.Log(
				strings.Count(mapOrderHashReorderInput[:d.Range.Start], "\n") + 1,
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
