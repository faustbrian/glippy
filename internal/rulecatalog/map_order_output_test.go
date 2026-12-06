package rulecatalog_test

import (
	"go/ast"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

const mapOrderOutputInput = `package sample

import (
	"bytes"
	"crypto/sha256"
	"encoding/csv"
	"encoding/gob"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"hash"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
)

type cache struct{ key strings.Builder }

type summer struct{}

func (*summer) Write(p []byte) (int, error) { return len(p), nil }
func (*summer) Sum(b []byte) []byte { return b }
func (*summer) Reset() {}
func (*summer) BlockSize() int { return 1 }

func helper(string) {}

func builder() *strings.Builder { return &strings.Builder{} }

type Labels map[string]string

func sinks(m map[string]string, labels Labels, w io.Writer, h hash.Hash, c *cache, keys []strings.Builder) {
	var b strings.Builder
	for k, v := range m {
		fmt.Fprintf(&b, "%s=%s;", k, v)
	}
	var buffer bytes.Buffer
	for k := range labels {
		buffer.WriteString(k)
	}
	digest := sha256.New()
	for k := range m {
		digest.Write([]byte(k))
	}
	for k := range m {
		h.Write([]byte(k))
	}
	for k := range m {
		io.WriteString(w, k)
		c.key.WriteByte(k[0])
	}
	for _, v := range m {
		keys[0].WriteRune(rune(v[0]))
	}
	encoder := json.NewEncoder(w)
	for _, v := range m {
		_ = encoder.Encode(v)
	}
	gobs := gob.NewEncoder(w)
	for _, v := range m {
		_ = gobs.Encode(v)
	}
	xmls := xml.NewEncoder(w)
	for _, v := range m {
		_ = xmls.EncodeElement(v, xml.StartElement{})
	}
	records := csv.NewWriter(w)
	for k, v := range m {
		_ = records.Write([]string{k, v})
	}
	for k := range m {
		fmt.Fprintln(h, k)
	}
	var s summer
	for k := range m {
		s.Write([]byte(k))
	}
	pointer := &buffer
	for k := range m {
		(*pointer).WriteString(k)
	}
}

func nearMisses(m map[string]string, w io.Writer, h hash.Hash, values []string) {
	for k := range m {
		var inner strings.Builder
		inner.WriteString(k)
		_ = inner.String()
		fmt.Fprintln(w, k)
		_, _ = w.Write([]byte(k))
	}
	var b strings.Builder
	for _, k := range slices.Sorted(maps.Keys(m)) {
		b.WriteString(k)
	}
	for _, v := range values {
		b.WriteString(v)
	}
	for k := range m {
		go func() { b.WriteString(k) }()
	}
	for k := range m {
		fmt.Println(k)
		_ = strings.ToUpper(k)
		h.Reset()
	}
	call := func() {}
	for range m {
		call()
	}
	var anon interface{ io.Writer } = w
	for k := range m {
		helper(k)
		fmt.Fprintln(anon, k)
		fmt.Fprintln(os.Stdout, k)
		builder().WriteString(k)
	}
	var bytesOnly bytes.Buffer
	for k := range m {
		_ = bytesOnly.Len()
		_ = k
	}
}
`

func TestMapOrderOutputReportsOrderedWritesFromMapRanges(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "map-order-output", mapOrderOutputInput)
	want := []struct {
		text, sink string
	}{
		{"m", "a strings.Builder"},
		{"labels", "a bytes.Buffer"},
		{"m", "a strings.Builder"},
		{"m", "a strings.Builder"},
		{"m", "an encoder"},
		{"m", "an encoder"},
		{"m", "an encoder"},
		{"m", "a CSV writer"},
		{"m", "a bytes.Buffer"},
	}
	assertMapOrderDiagnostics(t, result.Files[0].Diagnostics, "map-order-output", want)
}

const mapOrderHashInput = `package sample

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"hash"
	"hash/fnv"
	"io"
	"maps"
	"strings"
)

var Shared = sha256.New()

func fed(m map[string]string, h hash.Hash, key ed25519.PrivateKey, private *ecdsa.PrivateKey) {
	digest := sha256.New()
	for k := range m {
		digest.Write([]byte(k))
	}
	for k := range maps.Keys(m) {
		io.WriteString(h, k)
	}
	for v := range maps.Values(m) {
		_ = binary.Write(h, binary.BigEndian, int64(len(v)))
	}
	for k := range m {
		Shared.Write([]byte(k))
	}
	var payload bytes.Buffer
	for k, v := range m {
		payload.WriteString(k + "=" + v)
	}
	_ = ed25519.Sign(key, payload.Bytes())
	var text strings.Builder
	for k := range maps.All(m) {
		text.WriteString(k)
	}
	_ = sha256.Sum256([]byte(text.String()))
	var raw []byte
	for k := range m {
		raw = append(raw, k...)
	}
	_, _ = ecdsa.SignASN1(nil, private, raw)
	var streamed bytes.Buffer
	for k := range m {
		streamed.WriteString(k)
	}
	h.Write(streamed.Bytes())
	sign := func() []byte {
		var inner bytes.Buffer
		for k := range m {
			inner.WriteString(k)
		}
		return ed25519.Sign(key, inner.Bytes())
	}
	_ = sign
}

func perEntry(m map[string]string, n uint64, hashes map[string]hash.Hash, key ed25519.PrivateKey) map[string]uint64 {
	sums := make(map[string]uint64)
	h := fnv.New64a()
	for k, v := range m {
		h.Reset()
		h.Write([]byte(v))
		sums[k] = h.Sum64()
	}
	var acc uint64
	for k := range m {
		h.Write([]byte(k))
		acc ^= h.Sum64()
	}
	for k := range m {
		hashes[k].Write([]byte(k))
	}
	for k := range m {
		each := fnv.New64a()
		each.Write([]byte(k))
		_ = each.Sum64() % n
	}
	var early bytes.Buffer
	_ = ed25519.Sign(key, early.Bytes())
	for k := range m {
		early.WriteString(k)
	}
	var unsigned bytes.Buffer
	for k := range m {
		unsigned.WriteString(k)
	}
	_ = unsigned.String()
	var other bytes.Buffer
	for k := range m {
		other.WriteString(k)
	}
	_ = sha256.Sum256(nil)
	_ = len(other.Bytes())
	var counted []byte
	for k := range m {
		counted = append(make([]byte, 0), k...)
		raw := []byte(k)
		raw = append(raw, k...)
	}
	_ = counted
	for range m {
	}
	_ = acc
	return sums
}
`

func TestMapOrderHashReportsEntriesThatReachDigestsInMapOrder(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "map-order-hash", mapOrderHashInput)
	fed := "this map range writes entries to a hash in iteration order, so the digest differs between runs"
	built := func(name, digest string) string {
		return "this map range builds " +
			name +
			" in iteration order, and " +
			digest +
			" then digests it, so the result differs between runs"
	}
	want := []struct {
		text, message string
	}{
		{"m", fed},
		{"maps.Keys(m)", fed},
		{"maps.Values(m)", fed},
		{"m", fed},
		{"m", built("payload", "ed25519.Sign")},
		{"maps.All(m)", built("text", "sha256.Sum256")},
		{"m", built("raw", "ecdsa.SignASN1")},
		{"m", built("streamed", "a hash's Write")},
		{"m", built("inner", "ed25519.Sign")},
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("map-order-hash diagnostics = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
		reported := mapOrderHashInput[diagnostic.Range.Start:diagnostic.Range.End]
		if diagnostic.RuleID != "map-order-hash" ||
			diagnostic.MessageKey != "map-order-hash" ||
			reported != want[index].text ||
			diagnostic.Message != want[index].message {
			t.Fatalf("diagnostic[%d] = %#v covering %q", index, diagnostic, reported)
		}
	}
	output := runOnePedanticRule(t, "map-order-hash", mapOrderOutputInput)
	if got := len(output.Files[0].Diagnostics); got != 4 {
		t.Fatalf("map-order-hash diagnostics on the output fixture = %d, want 4", got)
	}
}

func assertMapOrderDiagnostics(
	t *testing.T,
	diagnostics []rules.Diagnostic,
	ruleID string,
	want []struct {
		text, sink string
	},
) {
	t.Helper()
	if len(diagnostics) != len(want) {
		t.Fatalf("%s diagnostics = %#v", ruleID, diagnostics)
	}
	for index, diagnostic := range diagnostics {
		reported := mapOrderOutputInput[diagnostic.Range.Start:diagnostic.Range.End]
		message := "this map range writes entries to " +
			want[index].sink +
			" in iteration order, which differs between runs"
		if diagnostic.RuleID != ruleID ||
			diagnostic.MessageKey != ruleID ||
			reported != want[index].text ||
			diagnostic.Message != message {
			t.Fatalf("diagnostic[%d] = %#v covering %q", index, diagnostic, reported)
		}
	}
}

func TestMapOrderOutputRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	for _, rule := range
		[]rules.Rule{rules.NewMapOrderOutputRule(), rules.NewMapOrderHashRule()} {
		if _, err := rule.(rules.TypesRule).RunTypes(nil, &ast.RangeStmt{}); err == nil {
			t.Fatalf("%s accepted a missing context", rule.Metadata().ID)
		}
	}
}
