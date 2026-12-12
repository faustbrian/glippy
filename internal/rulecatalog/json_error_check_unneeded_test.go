package rulecatalog_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

const jsonErrorCheckInput = `package sample

import (
	"encoding/json"
	"io"
	"time"
)

type Leaf struct{ ID int }

type Plain struct {
	Name    string ` +
	"`json:\"name,omitempty,omitzero\"`" +
	`
	Count   int
	Tags    []string
	Meta    map[string]int
	Next    *Leaf
	Raw     []byte
	Flags   [2]bool
	private float64
	Skipped float64 ` +
	"`json:\"-\"`" +
	`
}

type inner struct{ Ratio float64 }

type Outer struct{ inner }

type Node struct{ Next *Node }

type List []List

type Stamp struct{ At time.Time }

type Custom struct{ Value Level }

type Level int

func (*Level) MarshalJSON() ([]byte, error) { return nil, nil }

type Code int

func (Code) MarshalText() ([]byte, error) { return nil, nil }

type Keys map[Code]int

type Number struct{ N json.Number }

func Marshal(any) ([]byte, error) { return nil, nil }

type Byte uint8

func (*Byte) MarshalJSON() ([]byte, error) { return nil, nil }

type Appender struct{}

func (Appender) AppendText(b []byte) ([]byte, error) { return b, nil }

type Streamer struct{}

// MarshalJSONTo takes a *jsontext.Encoder in encoding/json/v2; the rule
// matches the method by name, result and parameter count only.

func (Streamer) MarshalJSONTo(*struct{}) error { return nil }

type Chain[T any] struct{ Next *Chain[T] }

type ViaPointer struct{ *Leaf }

type Self struct {
	*Self
	ID int
}

type shadowed struct {
	Name string ` +
	"`json:\",format:x\"`" +
	`
}

type Shadow struct {
	Name string
	shadowed
}

type Euro struct {
	Count int ` +
	"`json:\"€\"`" +
	`
}

type Inline struct {
	Value string ` +
	"`json:\"value,format:x\"`" +
	`
	Tagged string ` +
	"`json:\"tagged,omitempty,omitzero,string\"`" +
	`
}

func reports(p Plain) error {
	b, err := json.Marshal(p)
	_ = b
	var indented, failure = json.MarshalIndent(&p, "", " ")
	_, _ = indented, failure
	b, err = json.Marshal(map[int]bool{1: true})
	b, err = json.Marshal(Custom{})
	b, err = json.Marshal(nil)
	b, err = json.Marshal([2]Level{})
	b, err = json.Marshal(ViaPointer{})
	b, err = json.Marshal(Self{})
	_ = b
	return err
}

func skips(w io.Writer, p Plain, value any, n *Node) ([]byte, error) {
	_, _ = json.Marshal(p)
	_, err := json.Marshal(3.5)
	_, err = json.Marshal(value)
	_, err = json.Marshal(n)
	_, err = json.Marshal(List{})
	_, err = json.Marshal(Outer{})
	_, err = json.Marshal(Stamp{})
	_, err = json.Marshal(&Custom{})
	_, ok := value.(int)
	_ = ok
	_, err = json.Marshal(Keys{})
	_, err = json.Marshal(Number{})
	_, err = json.Marshal(Code(1))
	_, err = json.Marshal([]Byte{})
	_, err = json.Marshal(map[float64]int{})
	_, err = json.Marshal(map[string]float64{})
	_, err = json.Marshal(Appender{})
	_, err = json.Marshal(Streamer{})
	_, err = json.Marshal(Chain[int]{})
	_, err = json.Marshal(map[json.Number]int{})
	_, err = json.Marshal(Inline{})
	_, err = json.Marshal(Shadow{})
	_, err = json.Marshal(Euro{})
	_, err = json.Marshal(make(chan int))
	_, err = Marshal(p)
	err = json.NewEncoder(w).Encode(p)
	_ = err
	return json.Marshal(p)
}

func generic[T any](value T) error {
	_, err := json.Marshal(value)
	return err
}
`

func TestJSONErrorCheckUnneededReportsErrorFreeEncoding(t *testing.T) {
	t.Parallel()

	diagnostics := runJSONErrorCheckUnneeded(t, jsonErrorCheckInput)
	want := []struct {
		call, function, typ string
	}{
		{"json.Marshal(p)", "json.Marshal", "Plain"},
		{"json.MarshalIndent(&p, \"\", \" \")", "json.MarshalIndent", "*Plain"},
		{"json.Marshal(map[int]bool{1: true})", "json.Marshal", "map[int]bool"},
		{"json.Marshal(Custom{})", "json.Marshal", "Custom"},
		{"json.Marshal(nil)", "json.Marshal", "untyped nil"},
		{"json.Marshal([2]Level{})", "json.Marshal", "[2]Level"},
		{"json.Marshal(ViaPointer{})", "json.Marshal", "ViaPointer"},
		{"json.Marshal(Self{})", "json.Marshal", "Self"},
	}
	if len(diagnostics) != len(want) {
		t.Fatalf("diagnostics = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
		start := strings.Index(jsonErrorCheckInput, want[index].call)
		if diagnostic.RuleID != "json-error-check-unneeded" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(want[index].call) ||
			diagnostic.Message !=
				want[index].function +
					" cannot fail for " +
					want[index].typ +
					", so checking its error is unneeded" ||
			diagnostic.Help !=
				"drop the error result, or keep it if the type may later gain a field that can fail" {
			t.Fatalf("diagnostic[%d] = %#v, want start %d", index, diagnostic, start)
		}
	}
}

func TestJSONErrorCheckUnneededRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewJSONErrorCheckUnneededRule().(rules.TypesRule)
	if _, err := rule.RunTypes(nil, nil); err == nil {
		t.Fatal("RunTypes(nil, nil) error = nil")
	}
}

func runJSONErrorCheckUnneeded(t *testing.T, input string) []rules.Diagnostic {
	t.Helper()
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/sample\n\ngo 1.25.0\n")
	writeFixture(t, filepath.Join(root, "sample.go"), input)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := runFixturePackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"json-error-check-unneeded": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil || len(result.LoadDiagnostics) != 0 || len(result.Files) != 1 {
		t.Fatalf("fixture = %#v, %v", result, err)
	}
	return result.Files[0].Diagnostics
}
