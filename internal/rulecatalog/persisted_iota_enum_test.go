package rulecatalog_test

import (
	"context"
	"go/token"
	"go/types"
	"os"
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

const persistedIotaEnumKeyTypes = `package keys

type Plain int

const (
	PlainA Plain = iota
	PlainB
)

type Jsoned int

const (
	JsonedA Jsoned = iota
	JsonedB
)

func (Jsoned) MarshalJSON() ([]byte, error) { return nil, nil }

type Streamed int

const (
	StreamedA Streamed = iota
	StreamedB
)

func (Streamed) MarshalJSONTo(any) error { return nil }

type PointerTexted int

const (
	PointerTextedA PointerTexted = iota
	PointerTextedB
)

func (*PointerTexted) MarshalText() ([]byte, error) { return nil, nil }

type PointerAppended int

const (
	PointerAppendedA PointerAppended = iota
	PointerAppendedB
)

func (*PointerAppended) AppendText(b []byte) ([]byte, error) { return b, nil }

type Texted int

const (
	TextedA Texted = iota
	TextedB
)

func (Texted) MarshalText() ([]byte, error) { return nil, nil }

type Appended int

const (
	AppendedA Appended = iota
	AppendedB
)

func (Appended) AppendText(b []byte) ([]byte, error) { return b, nil }
`

// persistedIotaEnumKeyPayload declares a struct whose map keys cover each
// key method, in a package with the given imports and body.
func persistedIotaEnumKeyPayload(name, imports, body string) string {
	tag := func(key string) string {
		return "`json:\"" + key + "\"`"
	}
	return "package " +
		name +
		"\n\nimport (\n" +
		imports +
		"\n\t\"example.com/keys\"\n)\n\ntype Payload struct {\n" +
		"\tPlainKeys map[keys.Plain]int " +
		tag("plain_keys") +
		"\n" +
		"\tJSONKeys map[keys.Jsoned]int " +
		tag("json_keys") +
		"\n" +
		"\tStreamKeys map[keys.Streamed]int " +
		tag("stream_keys") +
		"\n" +
		"\tPointerTextKeys map[keys.PointerTexted]int " +
		tag("pointer_text_keys") +
		"\n" +
		"\tPointerAppendKeys map[keys.PointerAppended]int " +
		tag("pointer_append_keys") +
		"\n" +
		"\tTextKeys map[keys.Texted]int " +
		tag("text_keys") +
		"\n" +
		"\tAppendKeys map[keys.Appended]int " +
		tag("append_keys") +
		"\n" +
		"}\n\n" +
		body
}

// writePersistedIotaEnumKeyModule writes a module whose packages write
// the same payload through encoding/json, encoding/json/v2 or neither.
func writePersistedIotaEnumKeyModule(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/keys\n\ngo 1.25.0\n")
	writeFixture(t, filepath.Join(root, "keys.go"), persistedIotaEnumKeyTypes)
	packages := []struct {
		name, imports, body string
	}{
		{
			"legacy",
			"\t\"encoding/json\"",
			"func Encode(p Payload) ([]byte, error) { return json.Marshal([1]Payload{p}) }\n",
		},
		{
			"streaming",
			"\t\"encoding/json\"\n\t\"io\"",
			"func Encode(w io.Writer, p Payload) error { return json.NewEncoder(w).Encode(&p) }\n",
		},
		{
			"indented",
			"\t\"encoding/json\"",
			"type inner struct {\n\tItems map[string][]*Payload\n\tNext *inner\n}\n\n" +
				"type Envelope struct{ *inner }\n\n" +
				"func Indent(e Envelope) ([]byte, error) { return json.MarshalIndent(e, \"\", \" \") }\n",
		},
		{
			"mixed",
			"\t\"encoding/json\"\n\tjsonv2 \"encoding/json/v2\"",
			"func Old(p Payload) ([]byte, error) { return json.Marshal(p) }\n\n" +
				"func New(p Payload) ([]byte, error) { return jsonv2.Marshal(p) }\n",
		},
		{
			"unrelated",
			"\t\"encoding/json\"\n\tjsonv2 \"encoding/json/v2\"",
			"func Counts(c map[string]int) ([]byte, error) { return json.Marshal(c) }\n\n" +
				"func New(p Payload) ([]byte, error) { return jsonv2.Marshal(p) }\n",
		},
		{
			"hidden",
			"\t\"encoding/json\"\n\t\"io\"",
			"type Skipped struct {\n\tBody Payload `json:\"-\"`\n}\n\n" +
				"type private struct{ body Payload }\n\n" +
				"type Custom struct{ Body Payload }\n\n" +
				"func (Custom) MarshalJSON() ([]byte, error) { return nil, nil }\n\n" +
				"type byID map[string]Payload\n\n" +
				"type Embedded struct{ byID }\n\n" +
				"func Any(v any) ([]byte, error) { return json.Marshal(v) }\n\n" +
				"type Tree map[string]Tree\n\ntype List []List\n\n" +
				"type Ptr *Ptr\n\ntype Chain []*Chain\n\n" +
				"type Legacy struct{}\n\n" +
				"func (Legacy) MarshalJSON() ([]byte, error) { return nil, nil }\n\n" +
				"type Base struct {\n\tShadowed map[keys.Jsoned]int `json:\"Counts\"`\n}\n\n" +
				"type Wire struct {\n\tBase\n\tCounts map[string]int\n}\n\n" +
				"type Box struct {\n\tClash map[keys.Jsoned]int `json:\"clash\"`\n}\n\n" +
				"type Boxed struct {\n\tBox `json:\"box\"`\n\tOuter map[string]int `json:\"clash\"`\n}\n\n" +
				"type First struct {\n\tWinner map[keys.Jsoned]int `json:\"Keys\"`\n}\n\n" +
				"type Second struct {\n\tKeys map[keys.Streamed]int `json:\",omitempty\"`\n}\n\n" +
				"type Left struct {\n\tTie map[keys.Jsoned]int `json:\"tie\"`\n}\n\n" +
				"type Right struct {\n\tTie map[keys.Jsoned]int `json:\"tie\"`\n}\n\n" +
				"type Shared struct {\n\tTwice map[keys.Jsoned]int `json:\"twice\"`\n}\n\n" +
				"type ViaA struct{ Shared }\n\ntype ViaB struct{ Shared }\n\n" +
				"type Loop struct {\n\t*Loop\n\tFirst\n\tSecond\n\tLeft\n\tRight\n\tViaA\n\tViaB\n}\n\n" +
				"type Quirk struct {\n\tOdd map[keys.Jsoned]int `json:\"Odd\"`\n}\n\n" +
				"type Quirky struct {\n\tQuirk\n\tOdd int `json:\"a'b\"`\n}\n\n" +
				"type Pair struct {\n\ta, B map[keys.Plain]int `json:\"pair\"`\n}\n\n" +
				"type quiet struct {\n\tcounts map[keys.Plain]int `json:\"counts\"`\n" +
				"\tlevel keys.Plain `db:\"level\"`\n}\n\n" +
				"func Write(w io.Writer) {\n" +
				"\t_, _ = json.Marshal(Skipped{})\n" +
				"\t_, _ = json.Marshal(private{})\n" +
				"\t_, _ = json.Marshal(Custom{})\n" +
				"\t_, _ = json.Marshal(Embedded{})\n" +
				"\t_ = json.NewEncoder(w)\n" +
				"\t_, _ = json.Marshal(Tree{})\n" +
				"\t_, _ = json.Marshal(List{})\n" +
				"\t_, _ = json.Marshal(Ptr(nil))\n" +
				"\t_, _ = json.Marshal(Chain{})\n" +
				"\t_, _ = json.Marshal(struct {\n\t\tLegacy\n" +
				"\t\tPromoted map[keys.Jsoned]int `json:\"promoted\"`\n\t}{})\n" +
				"\t_, _ = json.Marshal(Wire{})\n" +
				"\t_, _ = json.Marshal(Boxed{})\n" +
				"\t_, _ = json.Marshal(Loop{})\n" +
				"\t_, _ = json.Marshal(quiet{})\n" +
				"\t_, _ = json.Marshal(Quirky{})\n" +
				"\t_, _ = Any(Payload{})\n" +
				"\tfunc() {}()\n" +
				"\tfunc(int) {}(1)\n" +
				"\t_ = len(\"\")\n" +
				"}\n",
		},
		{
			"modern",
			"\tjson \"encoding/json/v2\"",
			"func Encode(p Payload) ([]byte, error) { return json.Marshal(p) }\n",
		},
		{
			"decoded",
			"\t\"encoding/json\"\n\t\"io\"",
			"func Decode(b []byte, p *Payload) error { return json.Unmarshal(b, p) }\n\n" +
				"func Read(r io.Reader, p *Payload) error { return json.NewDecoder(r).Decode(p) }\n",
		},
	}
	for _, package_ := range packages {
		writeFixture(
			t,
			filepath.Join(root, package_.name, package_.name + ".go"),
			persistedIotaEnumKeyPayload(package_.name, package_.imports, package_.body),
		)
	}
	return root
}

// runPersistedIotaEnumKeys returns the map-key fields reported in each
// package of the key module.
func runPersistedIotaEnumKeys(t *testing.T, patterns, env []string) map[string][]string {
	t.Helper()
	root := writePersistedIotaEnumKeyModule(t)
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
			Patterns: patterns,
			ModuleMode: analysis.ModuleReadonly,
			Tests: true,
			Env: env,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	reported := make(map[string][]string)
	for _, file := range result.Files {
		content, err := os.ReadFile(file.Path)
		if err != nil {
			t.Fatal(err)
		}
		for _, diagnostic := range file.Diagnostics {
			field, _, _ := strings.Cut(
				strings.TrimPrefix(diagnostic.Message, "field "),
				" ",
			)
			if diagnostic.RuleID != "persisted-iota-enum" ||
				!strings.Contains(
					diagnostic.Message,
					" map keys written as numbers, but ",
				) ||
				string(content[diagnostic.Range.Start:diagnostic.Range.End]) !=
					field {
				t.Fatalf("%s diagnostic = %#v", file.Path, diagnostic)
			}
			package_ := filepath.Base(filepath.Dir(file.Path))
			reported[package_] = append(reported[package_], field)
		}
	}
	return reported
}

func TestPersistedIotaEnumFollowsTheJSONAPIForMapKeys(t *testing.T) {
	t.Parallel()

	reported := runPersistedIotaEnumKeys(t, []string{"./..."}, nil)
	v1 := []string{
		"PlainKeys",
		"JSONKeys",
		"StreamKeys",
		"PointerTextKeys",
		"PointerAppendKeys",
	}
	want := map[string][]string{
		"legacy": v1,
		"streaming": v1,
		"indented": v1,
		"mixed": v1,
		"unrelated": {"PlainKeys"},
		"hidden": {"PlainKeys", "Clash", "Winner", "B"},
		"modern": {"PlainKeys"},
		"decoded": {"PlainKeys"},
	}
	if len(reported) != len(want) {
		t.Fatalf("reported = %v", reported)
	}
	for package_, fields := range want {
		if strings.Join(reported[package_], ",") != strings.Join(fields, ",") {
			t.Fatalf("reported = %v, want %v", reported, want)
		}
	}
}

func TestPersistedIotaEnumReportsAppendTextKeysForTheLegacyEncoder(t *testing.T) {
	t.Parallel()

	reported := runPersistedIotaEnumKeys(
		t,
		[]string{"./legacy"},
		append(os.Environ(), "GOEXPERIMENT=nojsonv2"),
	)
	want := "PlainKeys,JSONKeys,StreamKeys,PointerTextKeys,PointerAppendKeys,AppendKeys"
	if len(reported) != 1 || strings.Join(reported["legacy"], ",") != want {
		t.Fatalf("reported = %v", reported)
	}
}

const persistedIotaEnumEmbedded = `package embedded

import "example.com/embedded/model"

type level int

const (
	lowLevel level = iota
	highLevel
)

type Kind int

const (
	Small Kind = iota
	Large
)

type kindAlias = Kind

type Hidden struct {
	level "json:\"level\""
}

type HiddenPointer struct {
	*level "json:\"level\""
}

type HiddenAlias struct {
	kindAlias "json:\"kind\""
}

type Both struct {
	level "json:\"level\" xml:\"level\""
}

type Shown struct {
	Kind "json:\"kind\""
}

type ShownPointer struct {
	*Kind "json:\"kind\""
}

type Imported struct {
	model.Status "json:\"status\""
}

type Named struct {
	Level level "json:\"level\""
}

type keys = map[level]string

type HiddenKeys struct {
	keys "json:\"keys\""
}

type HiddenKeysPointer struct {
	*keys "json:\"keys\""
}

type lvl[T any] = level

type HiddenGeneric struct {
	lvl[int] "json:\"level\""
}

type vec[T any] = []T

type HiddenGenericPointer struct {
	*vec[level] "json:\"levels\""
}

type pair[K comparable, V any] = map[K]V

type HiddenGenericKeys struct {
	pair[level, string] "json:\"pairs\""
}

type Vec[T any] = []T

type ShownGeneric struct {
	*Vec[level] "json:\"levels\""
}

type Pair[K comparable, V any] = map[K]V

type ShownGenericKeys struct {
	Pair[level, string] "json:\"pairs\""
}
`

func TestPersistedIotaEnumSkipsUnexportedEmbeddedFieldsForJSON(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/embedded\n\ngo 1.25.0\n")
	writeFixture(t, filepath.Join(root, "embedded.go"), persistedIotaEnumEmbedded)
	writeFixture(t, filepath.Join(root, "model", "model.go"), persistedIotaEnumModel)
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
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		label, covered, key, type_, first string
	}{
		{"embedded field", "level", "xml", "level", "lowLevel"},
		{"embedded field", "Kind", "json", "Kind", "Small"},
		{"embedded field", "*Kind", "json", "Kind", "Small"},
		{"embedded field", "model.Status", "json", "Status", "Pending"},
		{"field Level", "Level", "json", "level", "lowLevel"},
		{"embedded field", "*Vec[level]", "json", "level", "lowLevel"},
		{"embedded field", "Pair[level, string]", "json", "level", "lowLevel"},
	}
	diagnostics := make([]rules.Diagnostic, 0)
	for _, file := range result.Files {
		diagnostics = append(diagnostics, file.Diagnostics...)
	}
	if len(diagnostics) != len(want) {
		t.Fatalf("persisted-iota-enum diagnostics = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
		reported := persistedIotaEnumEmbedded[diagnostic.Range.Start:diagnostic.Range.End]
		encoded := " tag as a number, but "
		if strings.HasPrefix(want[index].covered, "Pair[") {
			encoded = " tag with level map keys written as numbers, but "
		}
		message := want[index].label +
			" is encoded under its " +
			want[index].key +
			encoded +
			want[index].type_ +
			" numbers its constants with iota from " +
			want[index].first +
			", so inserting or reordering a constant changes values already stored or sent"
		if diagnostic.RuleID != "persisted-iota-enum" ||
			reported != want[index].covered ||
			diagnostic.Message != message {
			t.Fatalf("diagnostic[%d] = %#v covering %q", index, diagnostic, reported)
		}
	}
}
