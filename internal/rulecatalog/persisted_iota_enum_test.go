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
	result, err := analysis.RunPackages(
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
	}{
		{"Status", "json", "Status", "Pending"},
		{"State", "db", "Status", "Pending"},
		{"Priority", "json", "Priority", "Low"},
		{"Kinds", "xml", "Kind", "Small"},
		{"ByName", "yaml", "Kind", "Small"},
		{"Column", "db", "Named", "Alpha"},
		{"Dash", "json", "Kind", "Small"},
		{"Quoted", "json", "Kind", "Small"},
		{"Pair", "json", "Kind", "Small"},
		{"Packed", "msgpack", "Kind", "Small"},
		{"BinaryJSON", "json", "Binaried", "Zero"},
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
		message := "field " +
			want[index].field +
			" is encoded under its " +
			want[index].key +
			" tag as a number, but " +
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
