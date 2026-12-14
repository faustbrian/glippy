package rulecatalog_test

import (
	"strings"
	"testing"
)

const mapOrderHashResetInput = `package sample

import (
	"bytes"
	"crypto/sha256"
	"slices"
	"sort"
)

type byteOrder []byte

func (b byteOrder) Len() int { return len(b) }
func (b byteOrder) Less(i, j int) bool { return b[i] < b[j] }
func (b byteOrder) Swap(i, j int) { b[i], b[j] = b[j], b[i] }

func view(b []byte) []byte { return b }

func sortedEachEntry(m map[string]string) {
	var tags []byte
	for k := range m {
		tags = append(tags, k...)
		slices.Sort(tags)
	}
	_ = sha256.Sum256(tags)
	var buf bytes.Buffer
	for k := range m {
		buf.WriteString(k)
		sort.Sort(sort.Reverse(byteOrder(buf.Bytes())))
	}
	_ = sha256.Sum256(buf.Bytes())
}

func sortedSometimes(m map[string]string) {
	var part []byte
	for k := range m {
		part = append(part, k...)
		slices.Sort(part[1:])
	}
	_ = sha256.Sum256(part)
	var guarded []byte
	for k := range m {
		guarded = append(guarded, k...)
		if len(k) > 1 {
			slices.Sort(guarded)
		}
	}
	_ = sha256.Sum256(guarded)
	var later []byte
	for k := range m {
		later = append(later, k...)
		slices.Sort(later)
		later = append(later, '!')
	}
	_ = sha256.Sum256(later)
	var skipped []byte
	for k := range m {
		skipped = append(skipped, k...)
		if k == "" {
			continue
		}
		slices.Sort(skipped)
	}
	_ = sha256.Sum256(skipped)
	var viewed []byte
	for k := range m {
		viewed = append(viewed, k...)
		slices.Sort(view(viewed))
	}
	_ = sha256.Sum256(viewed)
	var reset []byte
	for k := range m {
		reset = append(reset[:0], k...)
		slices.Sort(reset)
	}
	_ = sha256.Sum256(reset)
	var resetBuf bytes.Buffer
	for k := range m {
		resetBuf.Reset()
		resetBuf.WriteString(k)
		slices.Sort(resetBuf.Bytes())
	}
	_ = sha256.Sum256(resetBuf.Bytes())
	var copiedSort []byte
	for k := range m {
		copiedSort = append(copiedSort, k...)
		slices.Sort([]byte(string(copiedSort)))
	}
	_ = sha256.Sum256(copiedSort)
	var viewedLater []byte
	for k := range m {
		viewedLater = append(viewedLater, k...)
		alias := viewedLater
		slices.Sort(viewedLater)
		alias[0] = k[0]
	}
	_ = sha256.Sum256(viewedLater)
	var declaredLater []byte
	for k := range m {
		declaredLater = append(declaredLater, k...)
		var alias = declaredLater
		slices.Sort(declaredLater)
		alias[0] = k[0]
	}
	_ = sha256.Sum256(declaredLater)
	var chained []byte
	for k := range m {
		chained = append(chained, k...)
		first := chained
		second := first
		slices.Sort(chained)
		second[0] = k[0]
	}
	_ = sha256.Sum256(chained)
	var called []byte
	for k := range m {
		called = append(called, k...)
		_ = len(called)
	}
	_ = sha256.Sum256(called)
}

func cleared(m map[string]string) {
	var zeroed []byte
	for k := range m {
		zeroed = append(zeroed, k...)
	}
	clear(zeroed)
	_ = sha256.Sum256(zeroed)
	var tail []byte
	for k := range m {
		tail = append(tail, k...)
	}
	clear(tail[:])
	_ = sha256.Sum256(tail)
	var buf bytes.Buffer
	for k := range m {
		buf.WriteString(k)
	}
	clear(buf.Bytes())
	_ = sha256.Sum256(buf.Bytes())
	var copied []byte
	for k := range m {
		copied = append(copied, k...)
	}
	clear(slices.Clone(copied))
	_ = sha256.Sum256(copied)
	var throughString []byte
	for k := range m {
		throughString = append(throughString, k...)
	}
	clear([]byte(string(throughString)))
	_ = sha256.Sum256(throughString)
}
`

func TestMapOrderHashSkipsSortsInTheLoopAndClears(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "map-order-hash", mapOrderHashResetInput)
	built := func(name string) string {
		return "this map range builds " +
			name +
			" in iteration order, and sha256.Sum256 then digests it, so the result differs between runs"
	}
	resetEach := func(name string) string {
		return "this map range resets " +
			name +
			" for each entry, so after the loop it holds only the last entry in iteration order, and sha256.Sum256 then digests it, so the result differs between runs"
	}
	want := []string{
		built("part"),
		built("guarded"),
		built("later"),
		built("skipped"),
		built("viewed"),
		resetEach("reset"),
		resetEach("resetBuf"),
		built("copiedSort"),
		built("viewedLater"),
		built("declaredLater"),
		built("chained"),
		built("called"),
		built("copied"),
		built("throughString"),
	}
	diagnostics := result.Files[0].Diagnostics
	got := make([]string, 0, len(diagnostics))
	for _, diagnostic := range diagnostics {
		got = append(got, diagnostic.Message)
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf(
			"map-order-hash diagnostics:\n%s\nwant:\n%s",
			strings.Join(got, "\n"),
			strings.Join(want, "\n"),
		)
	}
}
