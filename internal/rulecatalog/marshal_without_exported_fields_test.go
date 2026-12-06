package rulecatalog_test

import (
	"fmt"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

// staticcheckNoopMarshalFixture is Staticcheck's SA9005 fixture with its
// expectation comments kept: each "//@ diag" line must be reported.
const staticcheckNoopMarshalFixture = "package pkg\n\nimport (\n\t\"encoding/json\"\n\t\"encoding/xml\"\n)\n\ntype T1 struct{}\ntype T2 struct{ x int }\ntype T3 struct{ X int }\ntype T4 struct{ T3 }\ntype t5 struct{ X int }\ntype T6 struct{ t5 }\ntype T7 struct{ x int }\n\nfunc (T7) MarshalJSON() ([]byte, error) { return nil, nil }\nfunc (*T7) UnmarshalJSON([]byte) error  { return nil }\n\ntype T8 struct{ x int }\n\nfunc (T8) MarshalXML() ([]byte, error)                         { return nil, nil }\nfunc (*T8) UnmarshalXML(*xml.Decoder, *xml.StartElement) error { return nil }\n\ntype T9 struct{}\n\nfunc (T9) MarshalText() ([]byte, error) { return nil, nil }\nfunc (*T9) UnmarshalText([]byte) error  { return nil }\n\ntype T10 struct{}\ntype T11 struct{ T10 }\ntype T12 struct{ T7 }\ntype t13 struct{}\n\nfunc (t13) MarshalJSON() ([]byte, error) { return nil, nil }\n\ntype T14 struct{ t13 }\ntype T15 struct{ *t13 }\ntype T16 struct{ *T3 }\ntype T17 struct{ *T17 }\ntype T18 struct {\n\tT17\n\tActual int\n}\n\ntype t19 string\ntype T20 string\n\ntype T21 struct{ t19 }\ntype T22 struct{ T20 }\ntype T23 struct{ *T20 }\n\nfunc fn() {\n\t// don't flag structs with no fields\n\tjson.Marshal(T1{})\n\t// no exported fields\n\tjson.Marshal(T2{})                 //@ diag(`struct type 'example.com/CheckNoopMarshal.T2' doesn't have any exported fields, nor custom marshaling`)\n\tjson.MarshalIndent(T2{}, \"\", \"  \") //@ diag(`struct type 'example.com/CheckNoopMarshal.T2' doesn't have any exported fields, nor custom marshaling`)\n\t// pointer vs non-pointer makes no difference\n\tjson.Marshal(&T2{}) //@ diag(`struct type 'example.com/CheckNoopMarshal.T2' doesn't have any exported fields, nor custom marshaling`)\n\t// exported field\n\tjson.Marshal(T3{})\n\t// exported field, pointer makes no difference\n\tjson.Marshal(&T3{})\n\t// embeds struct with exported fields\n\tjson.Marshal(T4{})\n\t// exported field\n\tjson.Marshal(t5{})\n\t// embeds unexported type, but said type does have exported fields\n\tjson.Marshal(T6{})\n\t// MarshalJSON\n\tjson.Marshal(T7{})\n\t// MarshalXML does not apply to JSON\n\tjson.Marshal(T8{}) //@ diag(`struct type 'example.com/CheckNoopMarshal.T8' doesn't have any exported fields, nor custom marshaling`)\n\t// MarshalText\n\tjson.Marshal(T9{})\n\t// embeds exported struct, but it has no fields\n\tjson.Marshal(T11{}) //@ diag(`struct type 'example.com/CheckNoopMarshal.T11' doesn't have any exported fields, nor custom marshaling`)\n\t// embeds type with MarshalJSON\n\tjson.Marshal(T12{})\n\t// embeds type with MarshalJSON and type isn't exported\n\tjson.Marshal(T14{})\n\t// embedded pointer with MarshalJSON\n\tjson.Marshal(T15{})\n\t// embedded pointer to struct with exported fields\n\tjson.Marshal(T16{})\n\t// don't recurse forever on recursive data structure\n\tjson.Marshal(T17{}) //@ diag(`struct type 'example.com/CheckNoopMarshal.T17' doesn't have any exported fields, nor custom marshaling`)\n\tjson.Marshal(T18{})\n\n\t// embedding an unexported, non-struct type\n\tjson.Marshal(T21{}) //@ diag(`struct type 'example.com/CheckNoopMarshal.T21' doesn't have any exported fields, nor custom marshaling`)\n\t// embedding an exported, non-struct type\n\tjson.Marshal(T22{})\n\t// embedding an exported, non-struct type\n\tjson.Marshal(T23{})\n\n\t// MarshalJSON does not apply to XML\n\txml.Marshal(T7{})                 //@ diag(`struct type 'example.com/CheckNoopMarshal.T7' doesn't have any exported fields, nor custom marshaling`)\n\txml.MarshalIndent(T7{}, \"\", \"  \") //@ diag(`struct type 'example.com/CheckNoopMarshal.T7' doesn't have any exported fields, nor custom marshaling`)\n\t// MarshalXML\n\txml.Marshal(T8{})\n\n\tvar t2 T2\n\tvar t3 T3\n\tvar t7 T7\n\tvar t8 T8\n\tvar t9 T9\n\t// check that all other variations of methods also work\n\tjson.Unmarshal(nil, &t2) //@ diag(`struct type 'example.com/CheckNoopMarshal.T2' doesn't have any exported fields, nor custom marshaling`)\n\tjson.Unmarshal(nil, &t3)\n\tjson.Unmarshal(nil, &t9)\n\txml.Unmarshal(nil, &t2) //@ diag(`struct type 'example.com/CheckNoopMarshal.T2' doesn't have any exported fields, nor custom marshaling`)\n\txml.Unmarshal(nil, &t3)\n\txml.Unmarshal(nil, &t9)\n\t(*json.Decoder)(nil).Decode(&t2) //@ diag(`struct type 'example.com/CheckNoopMarshal.T2' doesn't have any exported fields, nor custom marshaling`)\n\t(*json.Decoder)(nil).Decode(&t3)\n\t(*json.Decoder)(nil).Decode(&t9)\n\t(*json.Encoder)(nil).Encode(t2) //@ diag(`struct type 'example.com/CheckNoopMarshal.T2' doesn't have any exported fields, nor custom marshaling`)\n\t(*json.Encoder)(nil).Encode(t3)\n\t(*json.Encoder)(nil).Encode(t9)\n\t(*xml.Decoder)(nil).Decode(&t2) //@ diag(`struct type 'example.com/CheckNoopMarshal.T2' doesn't have any exported fields, nor custom marshaling`)\n\t(*xml.Decoder)(nil).Decode(&t3)\n\t(*xml.Decoder)(nil).Decode(&t9)\n\t(*xml.Encoder)(nil).Encode(t2) //@ diag(`struct type 'example.com/CheckNoopMarshal.T2' doesn't have any exported fields, nor custom marshaling`)\n\t(*xml.Encoder)(nil).Encode(t3)\n\t(*xml.Encoder)(nil).Encode(t9)\n\n\t(*json.Decoder)(nil).Decode(&t7)\n\t(*json.Decoder)(nil).Decode(&t8) //@ diag(`struct type 'example.com/CheckNoopMarshal.T8' doesn't have any exported fields, nor custom marshaling`)\n\t(*json.Encoder)(nil).Encode(t7)\n\t(*json.Encoder)(nil).Encode(t8) //@ diag(`struct type 'example.com/CheckNoopMarshal.T8' doesn't have any exported fields, nor custom marshaling`)\n\t(*xml.Decoder)(nil).Decode(&t7) //@ diag(`struct type 'example.com/CheckNoopMarshal.T7' doesn't have any exported fields, nor custom marshaling`)\n\t(*xml.Decoder)(nil).Decode(&t8)\n\t(*xml.Encoder)(nil).Encode(t7) //@ diag(`struct type 'example.com/CheckNoopMarshal.T7' doesn't have any exported fields, nor custom marshaling`)\n\t(*xml.Encoder)(nil).Encode(t8)\n\n}\n\nvar _, _ = json.Marshal(T9{})\n"

// runAnnotatedRule runs one rule over a module of files and returns the
// reported file:line pairs, sorted, together with the lines whose source
// carries a Staticcheck "//@ diag" expectation.
func runAnnotatedRule(
	t *testing.T,
	ruleID string,
	files map[string]string,
) (got, want []string, messages map[string]string) {
	t.Helper()
	return runAnnotatedFixture(t, ruleID, files, false)
}

// runIllTypedAnnotatedRule runs one rule over a fixture that is meant not
// to type-check, and fails unless the load reports that it doesn't.
func runIllTypedAnnotatedRule(
	t *testing.T,
	ruleID string,
	files map[string]string,
) (got, want []string, messages map[string]string) {
	t.Helper()
	return runAnnotatedFixture(t, ruleID, files, true)
}

func runAnnotatedFixture(
	t *testing.T,
	ruleID string,
	files map[string]string,
	illTyped bool,
) (got, want []string, messages map[string]string) {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/annotated\n\ngo 1.25.0\n",
	)
	for name, content := range files {
		writeFixture(t, filepath.Join(root, name), content)
		for index, line := range strings.Split(content, "\n") {
			if strings.Contains(line, "//@ diag") {
				want = append(want, fmt.Sprintf("%s:%d", name, index + 1))
			}
		}
	}
	result := runOneRulePackages(t, root, ruleID)
	// A fixture that doesn't type-check is skipped by every rule, so its
	// expectations would prove nothing unless it is meant to be ill-typed.
	if illTyped != (len(result.LoadDiagnostics) != 0) {
		t.Fatalf(
			"%s fixture load diagnostics = %v, want ill-typed %t",
			ruleID,
			result.LoadDiagnostics,
			illTyped,
		)
	}
	messages = make(map[string]string)
	for _, file := range result.Files {
		name := filepath.ToSlash(strings.TrimPrefix(file.Path, root + "/"))
		content := files[name]
		for _, diagnostic := range file.Diagnostics {
			if diagnostic.MessageKey != ruleID {
				t.Fatalf("%s diagnostic = %#v", ruleID, diagnostic)
			}
			key := fmt.Sprintf(
				"%s:%d",
				name,
				strings.Count(content[:diagnostic.Range.Start], "\n") + 1,
			)
			got = append(got, key)
			messages[key] = diagnostic.Message +
				" | " +
				content[diagnostic.Range.Start:diagnostic.Range.End]
		}
	}
	sort.Strings(got)
	sort.Strings(want)
	return got, want, messages
}

func TestMarshalWithoutExportedFieldsMatchesStaticcheckFixture(t *testing.T) {
	t.Parallel()

	got, want, messages := runAnnotatedRule(
		t,
		"marshal-without-exported-fields",
		map[string]string{"pkg.go": staticcheckNoopMarshalFixture},
	)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("marshal-without-exported-fields lines = %v, want %v", got, want)
	}
	for key, message := range
		map[string]string{
			"pkg.go:56": "struct type T2 has no exported fields and no MarshalJSON or MarshalText method, so json.Marshal encodes none of its contents | T2{}",
			"pkg.go:109": "struct type T2 has no exported fields and no UnmarshalJSON or UnmarshalText method, so json.Unmarshal decodes into none of its fields | &t2",
			"pkg.go:132": "struct type T7 has no exported fields and no UnmarshalXML or UnmarshalText method, so xml.Decoder.Decode decodes into none of its fields | &t7",
		} {
		if messages[key] != message {
			t.Fatalf(
				"marshal-without-exported-fields %s = %q, want %q",
				key,
				messages[key],
				message,
			)
		}
	}
}

func TestMarshalWithoutExportedFieldsNearMisses(t *testing.T) {
	t.Parallel()

	input := `package pkg

import (
	"encoding/json"
	"encoding/xml"
	"io"
)

type hidden struct{ x int }

type pointerMarshaler struct{ x int }

func (*pointerMarshaler) MarshalJSON() ([]byte, error) { return nil, nil }

type generic[T any] struct{ value T }

func values() ([]byte, any) { return nil, nil }

func pair() (hidden, string, string) { return hidden{}, "", "" }

func use[T any](value T, w io.Writer) {
	json.Marshal(value)
	json.Marshal(any(hidden{})) //@ diag explicit conversion keeps the dynamic type
	json.Marshal(any(json.Number("1")))
	var boxed any = hidden{}
	json.Marshal(boxed)
	json.Marshal(&pointerMarshaler{})
	json.Marshal(pointerMarshaler{}) //@ diag pointer receiver is not in the value's method set
	json.Unmarshal(values())
	json.MarshalIndent(pair()) //@ diag multi-value argument
	json.Marshal(generic[int]{}) //@ diag instantiated generic struct
	json.NewEncoder(w).Encode(&hidden{}) //@ diag
	xml.NewEncoder(w).Encode(struct{}{})
	(*json.Encoder).Encode(json.NewEncoder(w), hidden{}) //@ diag method expression
	(*json.Decoder).Decode(json.NewDecoder(nil), &generic[int]{}) //@ diag method expression decode
	(*xml.Encoder).Encode(xml.NewEncoder(w), struct{ X int }{})
	json.Valid(nil)
}
`
	got, want, messages := runAnnotatedRule(
		t,
		"marshal-without-exported-fields",
		map[string]string{"pkg.go": input},
	)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf(
			"marshal-without-exported-fields lines = %v, want %v (%v)",
			got,
			want,
			messages,
		)
	}
	if message := messages["pkg.go:31"];
		message !=
			"struct type generic[int] has no exported fields and no MarshalJSON or MarshalText method, so json.Marshal encodes none of its contents | generic[int]{}" {
		t.Fatalf("generic message = %q", message)
	}
	if message := messages["pkg.go:34"]; !strings.HasPrefix(message, "struct type hidden ") {
		t.Fatalf("method expression message = %q", message)
	}
}

func TestMarshalWithoutExportedFieldsMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	metadata, found := registry.Metadata("marshal-without-exported-fields")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetSuspicious}) ||
		metadata.Requirement != rules.RequireTypes ||
		!reflect.DeepEqual(metadata.NodeInterests, []rules.NodeKind{rules.NodeCallExpr}) ||
		metadata.RunOnGenerated ||
		len(metadata.Fixes) != 0 {
		t.Fatalf(
			"marshal-without-exported-fields metadata = %#v, found = %v",
			metadata,
			found,
		)
	}
	rule := rules.NewMarshalWithoutExportedFieldsRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil) = %v, %v", findings, err)
	}
}

func BenchmarkMarshalWithoutExportedFieldsPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"marshal-without-exported-fields",
		"package sample\nimport \"encoding/json\"\ntype event struct{ name string }\nfunc Run() { _, _ = json.Marshal(event{}) }\n",
	)
}
