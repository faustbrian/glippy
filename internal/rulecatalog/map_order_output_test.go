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

func TestMapOrderHashReportsHashesFedFromMapRanges(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "map-order-hash", mapOrderOutputInput)
	assertMapOrderDiagnostics(
		t,
		result.Files[0].Diagnostics,
		"map-order-hash",
		[]struct {
			text, sink string
		}{{"m", "a hash"}, {"m", "a hash"}, {"m", "a hash"}, {"m", "a hash"}},
	)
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
			diagnostic.MessageKey != "map-order-output" ||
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
