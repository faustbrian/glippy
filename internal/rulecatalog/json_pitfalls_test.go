package rulecatalog_test

import (
	"strings"
	"testing"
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
	ID   any            ` + "`json:\"id\"`" + `
	Rest map[string]any ` + "`json:\"rest\"`" + `
}

type typed struct {
	ID int64 ` + "`json:\"id\"`" + `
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
	"time"
)

type Event struct {
	time.Time
	Name string ` + "`json:\"name\"`" + `
}

type Stamp struct {
	*time.Time
	note string ` + "`json:\"note\"`" + `
}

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

type text struct{}

func (text) MarshalText() ([]byte, error) { return nil, nil }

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
	Skip string ` + "`json:\"-\"`" + `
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

func (secret) MarshalJSON() ([]byte, error) { return nil, errRefused }

var errRefused = json.Unmarshal(nil, nil)

type Guarded struct {
	secret
	Name string
}
`
	result := runOnePedanticRule(t, "promoted-json-marshaler", input)
	assertRuleRanges(
		t,
		input,
		result,
		"promoted-json-marshaler",
		"promoted-json-marshaler",
		[]string{"time.Time", "*time.Time", "raw", "text"},
	)
	want := []string{
		"embedded time.Time promotes MarshalJSON and UnmarshalJSON to Event, so encoding/json uses only the embedded value and drops the other fields",
		"embedded *time.Time promotes MarshalJSON and UnmarshalJSON to Stamp, so encoding/json uses only the embedded value and drops the other fields",
		"embedded raw promotes UnmarshalJSON to Inbound, so encoding/json uses only the embedded value and drops the other fields",
		"embedded text promotes MarshalText to Label, so encoding/json uses only the embedded value and drops the other fields",
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message != want[index] || len(diagnostic.Fixes) != 0 {
			t.Fatalf("promoted-json-marshaler diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}
