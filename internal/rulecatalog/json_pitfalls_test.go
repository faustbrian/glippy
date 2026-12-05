package rulecatalog_test

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestJSONNumberPrecisionLossReportsFloatReadInterfaceDecodes(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"encoding/json"
	"io"
	"time"
)

type envelope struct {
	ID   any            ` +
		"`json:\"id\"`" +
		`
	Rest map[string]any ` +
		"`json:\"rest\"`" +
		`
}

type typed struct {
	ID int64 ` +
		"`json:\"id\"`" +
		`
}

type custom struct{ value any }

func (c *custom) UnmarshalJSON([]byte) error { return nil }

type hidden struct {
	value any
}

func unmarshalMap(body []byte) int64 {
	var payload map[string]any
	_ = json.Unmarshal(body, &payload)
	return int64(payload["id"].(float64))
}

func decodeSlice(reader io.Reader) int {
	var items []any
	_ = json.NewDecoder(reader).Decode(&items)
	count, _ := items[0].(float64)
	return int(count)
}

func floatOnly(body []byte) float64 {
	var payload map[string]any
	_ = json.Unmarshal(body, &payload)
	ratio := payload["ratio"].(float64)
	return ratio * 2
}

func decodeStruct(reader io.Reader) int64 {
	var value envelope
	decoder := json.NewDecoder(reader)
	_ = decoder.Decode(&value)
	switch id := value.ID.(type) {
	case float64:
		return int64(id)
	}
	return 0
}

func usesNumber(reader io.Reader) float64 {
	var payload map[string]any
	decoder := json.NewDecoder(reader)
	decoder.UseNumber()
	_ = decoder.Decode(&payload)
	value, _ := payload["ratio"].(float64)
	return float64(int64(value))
}

func neverReadsNumbers(body []byte) string {
	var payload map[string]any
	_ = json.Unmarshal(body, &payload)
	return payload["name"].(string)
}

func typedTarget(body []byte) float64 {
	var value typed
	_ = json.Unmarshal(body, &value)
	var other any = 1.5
	return float64(int(other.(float64)))
}

func customTarget(body []byte) float64 {
	var value custom
	_ = json.Unmarshal(body, &value)
	var other any = 1.5
	return other.(float64)
}

func unexportedField(body []byte) float64 {
	var value hidden
	_ = json.Unmarshal(body, &value)
	var other any = time.Second
	return other.(float64)
}
`
	result := runOnePedanticRule(t, "json-number-precision-loss", input)
	assertRuleRanges(
		t,
		input,
		result,
		"json-number-precision-loss",
		"json-number-precision-loss",
		[]string{
			"json.Unmarshal(body, &payload)",
			"json.NewDecoder(reader).Decode(&items)",
			"decoder.Decode(&value)",
		},
	)
	diagnostic := result.Files[0].Diagnostics[0]
	if !strings.Contains(diagnostic.Message, "rounds integers above 2^53") ||
		!strings.Contains(diagnostic.Help, "UseNumber") ||
		len(diagnostic.Fixes) != 0 {
		t.Fatalf("json-number-precision-loss diagnostic = %#v", diagnostic)
	}
}

func TestPromotedJSONMarshalerReportsEmbeddedMarshalers(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"
)

type Event struct {
	time.Time
	Name string ` +
		"`json:\"name\"`" +
		`
}

type Invoice struct {
	Money
	Number string ` +
		"`json:\"number\"`" +
		`
}

type Money struct{ cents int64 }

func (m Money) MarshalJSON() ([]byte, error) { return json.Marshal(m.cents) }

func (m *Money) UnmarshalJSON(b []byte) error { return json.Unmarshal(b, &m.cents) }

type Inbound struct {
	raw
	Kind string
}

type raw struct{}

func (*raw) UnmarshalJSON([]byte) error { return nil }

type Label struct {
	text
	Count int
}

type text struct{ value string }

func (t text) MarshalText() ([]byte, error) { return []byte(t.value), nil }

type Nested struct {
	time.Time
	meta
}

type meta struct{ Name string }

type Stamp struct {
	*time.Time
	note string ` +
		"`json:\"note\"`" +
		`
}

type Locked struct {
	time.Time
	sync.Mutex
}

type Declared struct {
	time.Time
	Name string
}

func (d Declared) MarshalJSON() ([]byte, error) { return json.Marshal(d.Name) }

func (d *Declared) UnmarshalJSON([]byte) error { return nil }

type Alone struct {
	time.Time
}

type Private struct {
	time.Time
	name string
	Skip string ` +
		"`json:\"-\"`" +
		`
}

type Named struct {
	At   time.Time
	Name string
}

type first struct{}

func (first) MarshalJSON() ([]byte, error) { return nil, nil }

type second struct{}

func (second) MarshalJSON() ([]byte, error) { return nil, nil }

type Ambiguous struct {
	first
	second
	Name string
}

type secret struct{}

var errRefused = errors.New("refused")

func (secret) MarshalJSON() ([]byte, error) { return nil, errRefused }

func (*secret) UnmarshalJSON([]byte) error { return errors.New("refused") }

type Guarded struct {
	secret
	Name string
}

type box[T any] struct{ value T }

func (box[T]) MarshalJSON() ([]byte, error) { return nil, errRefused }

type GenericGuarded struct {
	box[int]
	Name string
}

type redacted struct{}

func (redacted) MarshalJSON() ([]byte, error) { return json.Marshal("[redacted]") }

func (redacted) Format(state fmt.State, _ rune) { fmt.Fprint(state, "[redacted]") }

func (redacted) LogValue() slog.Value { return slog.StringValue("[redacted]") }

type Credentials struct {
	redacted
	Password string
}

type Order struct {
	kindTag
	ID string
}

type kindTag struct{}

func (kindTag) MarshalJSON() ([]byte, error) { return []byte("{\"kind\":\"order\"}"), nil }

type Payload struct {
	version
	Data string
}

type version struct{}

func (version) MarshalJSON() ([]byte, error) { return json.Marshal(2) }

type Price struct {
	zeroMoney
	Currency string
}

type zeroMoney struct{}

func (zeroMoney) MarshalText() ([]byte, error) { return []byte("0"), nil }

type PtrNested struct {
	time.Time
	*meta
}

var errLater error

type Maybe struct {
	maybe
	Name string
}

type maybe struct{}

func (maybe) MarshalJSON() ([]byte, error) { return nil, errLater }

type Partial struct {
	halfRedacted
	Secret string
}

type halfRedacted struct{}

func (halfRedacted) MarshalJSON() ([]byte, error) { return json.Marshal("[redacted]") }

func (halfRedacted) LogValue() slog.Value { return slog.StringValue("[redacted]") }
`
	result := runOnePedanticRule(t, "promoted-json-marshaler", input)
	assertRuleRanges(
		t,
		input,
		result,
		"promoted-json-marshaler",
		"promoted-json-marshaler",
		[]string{
			"time.Time",
			"Money",
			"raw",
			"text",
			"time.Time",
			"kindTag",
			"version",
			"zeroMoney",
			"time.Time",
			"maybe",
			"halfRedacted",
		},
	)
	want := []string{
		"embedded time.Time promotes MarshalJSON and UnmarshalJSON to Event, so encoding/json uses only the embedded value and drops the other fields",
		"embedded Money promotes MarshalJSON and UnmarshalJSON to Invoice, so encoding/json uses only the embedded value and drops the other fields",
		"embedded raw promotes UnmarshalJSON to Inbound, so encoding/json uses only the embedded value and drops the other fields",
		"embedded text promotes MarshalText to Label, so encoding/json uses only the embedded value and drops the other fields",
		"embedded time.Time promotes MarshalJSON and UnmarshalJSON to Nested, so encoding/json uses only the embedded value and drops the other fields",
		"embedded kindTag promotes MarshalJSON to Order, so encoding/json uses only the embedded value and drops the other fields",
		"embedded version promotes MarshalJSON to Payload, so encoding/json uses only the embedded value and drops the other fields",
		"embedded zeroMoney promotes MarshalText to Price, so encoding/json uses only the embedded value and drops the other fields",
		"embedded time.Time promotes MarshalJSON and UnmarshalJSON to PtrNested, so encoding/json uses only the embedded value and drops the other fields",
		"embedded maybe promotes MarshalJSON to Maybe, so encoding/json uses only the embedded value and drops the other fields",
		"embedded halfRedacted promotes MarshalJSON to Partial, so encoding/json uses only the embedded value and drops the other fields",
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message != want[index] || len(diagnostic.Fixes) != 0 {
			t.Fatalf("promoted-json-marshaler diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestJSONNumberPrecisionLossTiesEvidenceToTheTarget(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"encoding/json"
	"io"
)

type client struct{ dec *json.Decoder }

type hidden struct {
	Skipped any ` +
		"`json:\"-\"`" +
		`
}

type tag string

type tagged struct {
	tag
}

func fieldDecoder(c *client) int64 {
	var payload map[string]any
	_ = c.dec.Decode(&payload)
	return int64(payload["id"].(float64))
}

func fieldDecoderUsesNumber(c *client) int64 {
	var payload map[string]any
	c.dec.UseNumber()
	_ = c.dec.Decode(&payload)
	return int64(payload["id"].(float64))
}

func unrelatedConversion(body []byte, other any) int64 {
	var payload map[string]any
	_ = json.Unmarshal(body, &payload)
	return int64(other.(float64))
}

func skippedField(body []byte) int64 {
	var value hidden
	_ = json.Unmarshal(body, &value)
	return int64(value.Skipped.(float64))
}

func embeddedNonStruct(reader io.Reader) int64 {
	var value tagged
	_ = json.NewDecoder(reader).Decode(&value)
	var other any = 1.0
	return int64(other.(float64))
}
`
	result := runOnePedanticRule(t, "json-number-precision-loss", input)
	assertRuleRanges(
		t,
		input,
		result,
		"json-number-precision-loss",
		"json-number-precision-loss",
		[]string{"c.dec.Decode(&payload)"},
	)
}

func TestJSONPitfallRulesInTestFiles(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/jsontests\n\ngo 1.25.0\n",
	)
	writeFixture(t, filepath.Join(root, "sample.go"), "package sample\n")
	writeFixture(
		t,
		filepath.Join(root, "sample_test.go"),
		`package sample

import (
	"encoding/json"
	"testing"
	"time"
)

type Event struct {
	time.Time
	Name string
}

func TestDecode(t *testing.T) {
	var payload map[string]any
	_ = json.Unmarshal([]byte("{}"), &payload)
	_ = int64(payload["id"].(float64))
}
`,
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"json-number-precision-loss": rules.SeverityWarn,
				"promoted-json-marshaler": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
			Tests: true,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	var reported []string
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			reported = append(
				reported,
				filepath.Base(file.Path) + ": " + diagnostic.RuleID,
			)
		}
	}
	want := []string{"sample_test.go: promoted-json-marshaler"}
	if !slices.Equal(reported, want) {
		t.Fatalf("test-file diagnostics = %q, want %q", reported, want)
	}
}

func TestIneffectiveArrayOmitemptyReportsFixedArrays(t *testing.T) {
	t.Parallel()

	input := "package sample\n\n" +
		"type digest [32]byte\n\n" +
		"type Record struct {\n" +
		"\tHash [32]byte `json:\"hash,omitempty\"`\n" +
		"\tSum digest `json:\",omitempty\" xml:\"sum\"`\n" +
		"\tEmpty [0]int `json:\"empty,omitempty\"`\n" +
		"\tItems []int `json:\"items,omitempty\"`\n" +
		"\tPlain [4]int `json:\"plain\"`\n" +
		"\tZero [4]int `json:\"zero,omitzero\"`\n" +
		"\tOther [4]int `xml:\"other,omitempty\"`\n" +
		"\thidden [4]int `json:\"hidden,omitempty\"`\n" +
		"\tNested struct {\n" +
		"\t\tBytes [2]byte `json:\"bytes,string,omitempty\"`\n" +
		"\t}\n" +
		"}\n"
	result := runOnePedanticRule(t, "ineffective-array-omitempty", input)
	assertRuleRanges(
		t,
		input,
		result,
		"ineffective-array-omitempty",
		"ineffective-array-omitempty",
		[]string{
			"`json:\"hash,omitempty\"`",
			"`json:\",omitempty\" xml:\"sum\"`",
			"`json:\"bytes,string,omitempty\"`",
		},
	)
}
