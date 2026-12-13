package rulecatalog_test

import (
	"context"
	"go/token"
	"go/types"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

const persistedIotaEnumModel = `package model

type Status int

const (
	Pending Status = iota
	Shipped
)

type Explicit int

const (
	First Explicit = 1
	Second Explicit = 2
)
`

const persistedIotaEnumInput = `package sample

import (
	"database/sql/driver"

	"example.com/external"
	"example.com/persisted/model"
)

type Priority uint8

const (
	_ Priority = iota
	Low
	High
)

type Kind int

const (
	Small Kind = iota + 1
	Large
)

type Named int

const (
	Alpha Named = iota
	Beta
)

func (Named) MarshalText() ([]byte, error) { return nil, nil }

type Stored int

const (
	On Stored = iota
	Off
)

func (Stored) Value() (driver.Value, error) { return nil, nil }

type Binaried int

const (
	Zero Binaried = iota
	One
)

func (*Binaried) MarshalBinary() ([]byte, error) { return nil, nil }

type Jsoned int

const (
	Plain Jsoned = iota
	Fancy
)

func (Jsoned) MarshalJSON() ([]byte, error) { return nil, nil }

type Texted int

const (
	Draft Texted = iota
	Final
)

func (*Texted) MarshalText() ([]byte, error) { return nil, nil }

type Appended int

const (
	Opened Appended = iota
	Closed
)

func (Appended) AppendText(b []byte) ([]byte, error) { return b, nil }

type PointerAppended int

const (
	Queued PointerAppended = iota
	Sent
)

func (*PointerAppended) AppendText(b []byte) ([]byte, error) { return b, nil }

type Streamed int

const (
	Idle Streamed = iota
	Busy
)

func (Streamed) MarshalJSONTo(any) error { return nil }

type PointerStreamed int

const (
	Cold PointerStreamed = iota
	Warm
)

func (*PointerStreamed) MarshalJSONTo(any) error { return nil }

type KindAlias = Kind

type Single int

const Only Single = iota

type Word string

const (
	Yes Word = "yes"
	No Word = "no"
)

type Order struct {
	Status model.Status ` +
	"`json:\"status\"`" +
	`
	State model.Status ` +
	"`db:\"state\"`" +
	`
	Priority *Priority ` +
	"`json:\"priority,omitempty\"`" +
	`
	Kinds []Kind ` +
	"`xml:\"kind,attr\"`" +
	`
	ByName map[string]Kind ` +
	"`yaml:\"by_name\"`" +
	`
	Label Named ` +
	"`json:\"label\"`" +
	`
	Column Named ` +
	"`db:\"column\"`" +
	`
	Flag Stored ` +
	"`db:\"flag\"`" +
	`
	Explicit model.Explicit ` +
	"`json:\"explicit\"`" +
	`
	Hidden Kind ` +
	"`json:\"-\"`" +
	`
	Dash Kind ` +
	"`json:\"-,\"`" +
	`
	Untagged Kind
	Other Kind ` +
	"`validate:\"required\"`" +
	`
	One Single ` +
	"`json:\"one\"`" +
	`
	Answer Word ` +
	"`json:\"answer\"`" +
	`
	Keys map[Kind]string ` +
	"`json:\"keys\"`" +
	`
	Quoted Kind "json:\"quoted\""
	Pair [2]Kind ` +
	"`json:\"pair\"`" +
	`
	Foreign external.Level ` +
	"`json:\"foreign\"`" +
	`
	Packed Kind ` +
	"`msgpack:\"packed\"`" +
	`
	PackedName Named ` +
	"`msgpack:\"packed_name\"`" +
	`
	Binary Binaried ` +
	"`msgpack:\"binary\"`" +
	`
	BinaryJSON Binaried ` +
	"`json:\"binary\"`" +
	`
	JSONValue Jsoned ` +
	"`json:\"json_value\"`" +
	`
	JSONKeys map[Jsoned]int ` +
	"`json:\"json_keys\"`" +
	`
	PointerTextKeys map[Texted]int ` +
	"`json:\"pointer_text_keys\"`" +
	`
	NestedKeys []map[string]map[model.Status]bool ` +
	"`json:\"nested_keys\"`" +
	`
	NamedKeys map[Named]int ` +
	"`json:\"named_keys\"`" +
	`
	YAMLKeys map[Kind]int ` +
	"`yaml:\"yaml_keys\"`" +
	`
	HiddenKeys map[Kind]int ` +
	"`json:\"-\"`" +
	`
	WordKeys map[Word]int ` +
	"`json:\"word_keys\"`" +
	`
	ExplicitKeys map[model.Explicit]int ` +
	"`json:\"explicit_keys\"`" +
	`
	SingleKeys map[Single]int ` +
	"`json:\"single_keys\"`" +
	`
	PointerKeys map[*Kind]int ` +
	"`json:\"pointer_keys\"`" +
	`
	AppendKeys map[Appended]int ` +
	"`json:\"append_keys\"`" +
	`
	AliasKeys map[KindAlias]int ` +
	"`json:\"alias_keys\"`" +
	`
	PointerMap *map[Kind]int ` +
	"`json:\"pointer_map\"`" +
	`
	OmitKeys map[Kind]int ` +
	"`json:\",omitempty\"`" +
	`
	AppendValue Appended ` +
	"`json:\"append_value\"`" +
	`
	AppendPointer PointerAppended ` +
	"`json:\"append_pointer\"`" +
	`
	StreamValue Streamed ` +
	"`json:\"stream_value\"`" +
	`
	StreamPointer []PointerStreamed ` +
	"`json:\"stream_pointer\"`" +
	`
	AppendRow Appended ` +
	"`db:\"append_row\"`" +
	`
	StreamRow PointerStreamed ` +
	"`db:\"stream_row\"`" +
	`
}
`

func TestPersistedIotaEnumReportsEncodedIotaEnums(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/persisted\n\ngo 1.25.0\n\nrequire example.com/external v0.0.0\n\n" +
			"replace example.com/external => ./external\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "external", "go.mod"),
		"module example.com/external\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "external", "external.go"),
		"package external\n\ntype Level int\n\nconst (\n\tLow Level = iota\n\tHigh\n)\n",
	)
	writeFixture(t, filepath.Join(root, "model", "model.go"), persistedIotaEnumModel)
	writeFixture(t, filepath.Join(root, "sample.go"), persistedIotaEnumInput)
	writeFixture(
		t,
		filepath.Join(root, "sample_test.go"),
		"package sample\n\ntype fake struct {\n\tKind Kind `json:\"kind\"`\n}\n",
	)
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
				"persisted-iota-enum": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			ModuleMode: analysis.ModuleReadonly,
			Tests: true,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		field, key, type_, first string
		mapKey bool
	}{
		{"Status", "json", "Status", "Pending", false},
		{"State", "db", "Status", "Pending", false},
		{"Priority", "json", "Priority", "Low", false},
		{"Kinds", "xml", "Kind", "Small", false},
		{"ByName", "yaml", "Kind", "Small", false},
		{"Column", "db", "Named", "Alpha", false},
		{"Dash", "json", "Kind", "Small", false},
		{"Keys", "json", "Kind", "Small", true},
		{"Quoted", "json", "Kind", "Small", false},
		{"Pair", "json", "Kind", "Small", false},
		{"Packed", "msgpack", "Kind", "Small", false},
		{"BinaryJSON", "json", "Binaried", "Zero", false},
		{"NestedKeys", "json", "Status", "Pending", true},
		{"AliasKeys", "json", "Kind", "Small", true},
		{"PointerMap", "json", "Kind", "Small", true},
		{"OmitKeys", "json", "Kind", "Small", true},
		{"AppendRow", "db", "Appended", "Opened", false},
		{"StreamRow", "db", "PointerStreamed", "Cold", false},
	}
	diagnostics := make([]rules.Diagnostic, 0)
	var source string
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 && filepath.Base(file.Path) != "sample.go" {
			t.Fatalf("%s diagnostics = %#v", file.Path, file.Diagnostics)
		}
		if filepath.Base(file.Path) == "sample.go" {
			diagnostics = file.Diagnostics
			source = persistedIotaEnumInput
		}
	}
	if len(diagnostics) != len(want) {
		t.Fatalf("persisted-iota-enum diagnostics = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
		reported := source[diagnostic.Range.Start:diagnostic.Range.End]
		encoded := " tag as a number, but "
		if want[index].mapKey {
			encoded = " tag with " +
				want[index].type_ +
				" map keys written as numbers, but "
		}
		message := "field " +
			want[index].field +
			" is encoded under its " +
			want[index].key +
			encoded +
			want[index].type_ +
			" numbers its constants with iota from " +
			want[index].first +
			", so inserting or reordering a constant changes values already stored or sent"
		if diagnostic.RuleID != "persisted-iota-enum" ||
			diagnostic.MessageKey != "persisted-iota-enum" ||
			reported != want[index].field ||
			diagnostic.Message != message ||
			!strings.Contains(diagnostic.Help, "explicit value") {
			t.Fatalf("diagnostic[%d] = %#v covering %q", index, diagnostic, reported)
		}
	}
}

func TestPersistedIotaEnumNeedsAPackageInAModule(t *testing.T) {
	t.Parallel()

	rule := rules.NewPersistedIotaEnumRule().(rules.PackageRule)
	if _, err := rule.RunPackage(nil); err == nil {
		t.Fatal("persisted-iota-enum accepted a missing context")
	}
	loose := rules.NewPackageContext(
		token.NewFileSet(),
		"example.com/loose",
		types.NewPackage("example.com/loose", "loose"),
		&types.Info{},
		types.SizesFor("gc", "amd64"),
		false,
		nil,
		nil,
		rules.OptionSet{},
		rules.PackageTests{},
	)
	findings, err := rule.RunPackage(loose)
	if err != nil || len(findings) != 0 {
		t.Fatalf("RunPackage() = %#v, %v", findings, err)
	}
}
