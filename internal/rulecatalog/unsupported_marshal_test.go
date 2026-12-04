package rulecatalog_test

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

// staticcheckMarshalFixture is Staticcheck's SA1026 fixture without its
// expectation comments.
const staticcheckMarshalFixture = "package pkg\n\nimport (\n\t\"encoding/json\"\n\t\"encoding/xml\"\n\t\"time\"\n)\n\ntype T1 struct {\n\tA int\n\tB func() `json:\"-\" xml:\"-\"`\n\tc chan int\n}\n\ntype T2 struct {\n\tT1\n}\n\ntype T3 struct {\n\tCh chan int\n}\n\ntype T4 struct {\n\tC ValueMarshaler\n}\n\ntype T5 struct {\n\tB func() `xml:\"-\"`\n}\n\ntype T6 struct {\n\tB func() `json:\"-\"`\n}\n\ntype T7 struct {\n\tA int\n\tB int\n\tT3\n}\n\ntype T8 struct {\n\tC int\n\t*T7\n}\n\ntype T9 struct {\n\tF PointerMarshaler\n}\n\ntype T10 struct {\n\tF *struct {\n\t\tPointerMarshaler\n\t}\n}\n\ntype Recursive struct {\n\tField *Recursive\n}\n\ntype ValueMarshaler chan int\n\nfunc (ValueMarshaler) MarshalText() ([]byte, error) { return nil, nil }\n\ntype PointerMarshaler chan int\n\nfunc (*PointerMarshaler) MarshalText() ([]byte, error) { return nil, nil }\n\nfunc fn() {\n\tvar t1 T1\n\tvar t2 T2\n\tvar t3 T3\n\tvar t4 T4\n\tvar t5 T5\n\tvar t6 T6\n\tvar t8 T8\n\tvar t9 T9\n\tvar t10 T10\n\tvar t11 Recursive\n\tjson.Marshal(t1)\n\tjson.Marshal(t2)\n\tjson.Marshal(t3)\n\tjson.Marshal(t4)\n\tjson.Marshal(t5)\n\tjson.Marshal(t6)\n\t(*json.Encoder)(nil).Encode(t1)\n\t(*json.Encoder)(nil).Encode(t2)\n\t(*json.Encoder)(nil).Encode(t3)\n\t(*json.Encoder)(nil).Encode(t4)\n\t(*json.Encoder)(nil).Encode(t5)\n\t(*json.Encoder)(nil).Encode(t6)\n\n\txml.Marshal(t1)\n\txml.Marshal(t2)\n\txml.Marshal(t3)\n\txml.Marshal(t4)\n\txml.Marshal(t5)\n\txml.Marshal(t6)\n\t(*xml.Encoder)(nil).Encode(t1)\n\t(*xml.Encoder)(nil).Encode(t2)\n\t(*xml.Encoder)(nil).Encode(t3)\n\t(*xml.Encoder)(nil).Encode(t4)\n\t(*xml.Encoder)(nil).Encode(t5)\n\t(*xml.Encoder)(nil).Encode(t6)\n\n\tjson.Marshal(t8)\n\tjson.Marshal(t9)\n\tjson.Marshal(&t9) // this is fine, t9 is addressable, therefore T9.D is, too\n\tjson.Marshal(t10) // this is fine, T10.F.D is addressable\n\n\txml.Marshal(t8)\n\txml.Marshal(t9)\n\txml.Marshal(&t9) // this is fine, t9 is addressable, therefore T9.D is, too\n\txml.Marshal(t10) // this is fine, T10.F.D is addressable\n\n\tjson.Marshal(t11)\n\txml.Marshal(t11)\n}\n\nfunc addressabilityJSON() {\n\tvar a PointerMarshaler\n\tvar b []PointerMarshaler\n\tvar c struct {\n\t\tF PointerMarshaler\n\t}\n\tvar d [4]PointerMarshaler\n\tjson.Marshal(a)\n\tjson.Marshal(&a)\n\tjson.Marshal(b)\n\tjson.Marshal(&b)\n\tjson.Marshal(c)\n\tjson.Marshal(&c)\n\tjson.Marshal(d)\n\tjson.Marshal(&d)\n\n\tvar m1 map[string]PointerMarshaler\n\tjson.Marshal(m1)\n\tjson.Marshal(&m1)\n\tjson.Marshal([]map[string]PointerMarshaler{m1})\n\n\tvar m2 map[string]*PointerMarshaler\n\tjson.Marshal(m2)\n\tjson.Marshal(&m2)\n\tjson.Marshal([]map[string]*PointerMarshaler{m2})\n}\n\nfunc addressabilityXML() {\n\tvar a PointerMarshaler\n\tvar b []PointerMarshaler\n\tvar c struct {\n\t\tXMLName xml.Name `json:\"foo\"`\n\t\tF       PointerMarshaler\n\t}\n\tvar d [4]PointerMarshaler\n\txml.Marshal(a)\n\txml.Marshal(&a)\n\txml.Marshal(b)\n\txml.Marshal(&b)\n\txml.Marshal(c)\n\txml.Marshal(&c)\n\txml.Marshal(d)\n\txml.Marshal(&d)\n}\n\nfunc mapsJSON() {\n\tvar good map[int]string\n\tvar bad map[interface{}]string\n\t// the map key has to be statically known good; it must be a number or a string\n\tjson.Marshal(good)\n\tjson.Marshal(bad)\n\n\tvar m1 map[string]PointerMarshaler\n\tjson.Marshal(m1)\n\tjson.Marshal(&m1)\n\tjson.Marshal([]map[string]PointerMarshaler{m1})\n\n\tvar m2 map[string]*PointerMarshaler\n\tjson.Marshal(m2)\n\tjson.Marshal(&m2)\n\tjson.Marshal([]map[string]*PointerMarshaler{m2})\n\n\tvar m3 map[string]ValueMarshaler\n\tjson.Marshal(m3)\n\tjson.Marshal(&m3)\n\tjson.Marshal([]map[string]ValueMarshaler{m3})\n\n\tvar m4 map[string]*ValueMarshaler\n\tjson.Marshal(m4)\n\tjson.Marshal(&m4)\n\tjson.Marshal([]map[string]*ValueMarshaler{m4})\n\n\tvar m5 map[ValueMarshaler]string\n\tvar m6 map[*ValueMarshaler]string\n\tvar m7 map[PointerMarshaler]string\n\tvar m8 map[*PointerMarshaler]string\n\n\tjson.Marshal(m5)\n\tjson.Marshal(m6)\n\tjson.Marshal(m7)\n\tjson.Marshal(m8)\n}\n\nfunc mapsXML() {\n\t// encoding/xml doesn't support any maps\n\tvar bad map[string]string\n\txml.Marshal(bad)\n}\n\nfunc fieldPriorityJSON() {\n\t// In this example, the channel doesn't matter, because T1.F has higher priority than T1.T2.F\n\ttype lT2 struct {\n\t\tF chan int\n\t}\n\ttype lT1 struct {\n\t\tF int\n\t\tlT2\n\t}\n\tjson.Marshal(lT1{})\n\n\t// In this example, it does matter\n\ttype lT4 struct {\n\t\tC chan int\n\t}\n\ttype lT3 struct {\n\t\tF int\n\t\tlT4\n\t}\n\tjson.Marshal(lT3{})\n}\n\nfunc fieldPriorityXML() {\n\t// In this example, the channel doesn't matter, because T1.F has higher priority than T1.T2.F\n\ttype lT2 struct {\n\t\tF chan int\n\t}\n\ttype lT1 struct {\n\t\tF int\n\t\tlT2\n\t}\n\txml.Marshal(lT1{})\n\n\t// In this example, it does matter\n\ttype lT4 struct {\n\t\tC chan int\n\t}\n\ttype lT3 struct {\n\t\tF int\n\t\tlT4\n\t}\n\txml.Marshal(lT3{})\n}\n\nfunc longPathJSON() {\n\tvar foo struct {\n\t\tField struct {\n\t\t\tField2 []struct {\n\t\t\t\tMap map[string]chan int\n\t\t\t}\n\t\t}\n\t}\n\tjson.Marshal(foo)\n}\n\nfunc otherPackageJSON() {\n\tvar x time.Ticker\n\tjson.Marshal(x)\n}\n\nfunc longPathXML() {\n\tvar foo struct {\n\t\tField struct {\n\t\t\tField2 []struct {\n\t\t\t\tMap map[string]chan int\n\t\t\t}\n\t\t}\n\t}\n\txml.Marshal(foo)\n}\n\nfunc otherPackageXML() {\n\tvar x time.Ticker\n\txml.Marshal(x)\n}\n\ntype ToplevelPointerMarshalerXML struct {\n\tField map[string]string\n}\n\nfunc (*ToplevelPointerMarshalerXML) MarshalXML(*xml.Encoder, xml.StartElement) error {\n\treturn nil\n}\n\ntype ToplevelPointerMarshalerText struct {\n\tField map[string]string\n}\n\nfunc (*ToplevelPointerMarshalerText) MarshalText() ([]byte, error) {\n\treturn nil, nil\n}\n\nfunc toplevelPointer() {\n\txml.Marshal(&ToplevelPointerMarshalerXML{})\n\txml.Marshal(&ToplevelPointerMarshalerText{})\n\txml.Marshal(ToplevelPointerMarshalerXML{})\n\txml.Marshal(ToplevelPointerMarshalerText{})\n}\n\nfunc cyclicPointer() {\n\ttype P *P\n\ttype S2 struct {\n\t\tBar P\n\t}\n\ttype S1 struct {\n\t\tFoo S2\n\t}\n\tvar s S1\n\txml.Marshal(s)\n}\n\nfunc functionAsArgument(arg T1) {\n\t// https://staticcheck.io/issues/1660\n\n\tjson.Marshal(functionAsArgument)\n\txml.Marshal(functionAsArgument)\n}\n\nfunc indent() {\n\tjson.MarshalIndent(functionAsArgument, \"\", \"  \")\n\txml.MarshalIndent(functionAsArgument, \"\", \"  \")\n}\n"

const staticcheckMarshalGenericsFixture = "package pkg\n\nimport (\n\t\"encoding/json\"\n\t\"encoding/xml\"\n)\n\ntype LMap[K comparable, V any] struct {\n\tM1 map[K]V\n\tM2 map[K]chan int\n}\n\nfunc (lm *LMap[K, V]) MarshalJSON() {\n\tjson.Marshal(lm.M1)\n\tjson.Marshal(lm.M2)\n}\n\nfunc recursiveGeneric() {\n\t// don't recurse infinitely\n\tvar t Tree[int]\n\tjson.Marshal(t)\n\txml.Marshal(t)\n}\n\ntype Tree[T any] struct {\n\tNode *Node[T]\n}\n\ntype Node[T any] struct {\n\tTree *Tree[T]\n}\n"

// extraMarshalFixture covers the remaining encoder rules; its expected
// output below is also Staticcheck v0.8.1's.
const extraMarshalFixture = "package extra\n\nimport (\n\t\"encoding/base64\"\n\t\"encoding/json\"\n\t\"encoding/xml\"\n)\n\ntype D struct{ Ch chan int }\ntype B struct{ D }\ntype C struct{ D }\ntype Twice struct {\n\tB\n\tC\n}\n\ntype E1 struct {\n\tF chan int `json:\"V\"`\n}\ntype E2 struct{ V int }\ntype Tagged struct {\n\tE1\n\tE2\n}\n\ntype E3 struct{ V chan int }\ntype E4 struct{ V chan int }\ntype Clash struct {\n\tE3\n\tE4\n}\n\ntype Names struct {\n\tOdd   chan int `json:\"a'b\"`\n\tPunct int      `json:\"a!b\"`\n\thidden chan int\n\tunexportedEmbedded\n}\n\ntype unexportedEmbedded int\n\ntype TaggedEmbed struct {\n\tD `json:\"d\"`\n}\n\ntype PointerEmbed struct {\n\t*D\n}\n\ntype Iface struct {\n\tI any\n}\n\ntype Text int\n\nfunc (Text) MarshalText() ([]byte, error) { return nil, nil }\n\ntype AttrMarshaler chan int\n\nfunc (AttrMarshaler) MarshalXMLAttr(xml.Name) (xml.Attr, error) { return xml.Attr{}, nil }\n\ntype ElementMarshaler chan int\n\nfunc (ElementMarshaler) MarshalXML(*xml.Encoder, xml.StartElement) error { return nil }\n\ntype Attrs struct {\n\tA chan int        `xml:\"a,attr\"`\n}\ntype AttrsOK struct {\n\tM AttrMarshaler   `xml:\"m,attr\"`\n\tT Text            `xml:\"t,attr\"`\n\tP *int            `xml:\"p,attr\"`\n\tX xml.Attr        `xml:\",any,attr\"`\n\tS []int           `xml:\"s,attr\"`\n\tBs []byte         `xml:\"b,attr\"`\n\tE ElementMarshaler\n}\ntype AttrSlice struct {\n\tS []chan int `xml:\"s,attr\"`\n}\ntype Modes struct {\n\tData    chan int  `xml:\",chardata\"`\n\tCData   chan int  `xml:\",cdata\"`\n\tComment []byte    `xml:\",comment\"`\n\tInner   string    `xml:\",innerxml\"`\n\tInnerP  *[]byte   `xml:\",innerxml\"`\n\tAny     chan int  `xml:\",any\"`\n}\ntype InnerBad struct {\n\tInner chan int `xml:\",innerxml\"`\n}\ntype Spaced struct {\n\tF chan int `xml:\"urn:x f\"`\n}\ntype Parents struct {\n\tF chan int `xml:\"a>b>c\"`\n}\ntype ParentsDefault struct {\n\tF chan int `xml:\">c\"`\n}\ntype Named struct {\n\tXMLName xml.Name `xml:\"named\"`\n\tV       int\n}\ntype UsesNamed struct {\n\tN  Named\n\tCh chan int\n}\ntype NamedBadXML struct {\n\tXMLName xml.Name `xml:\",attr\"`\n}\ntype UsesNamedBad struct {\n\tN  NamedBadXML\n\tCh chan int\n}\ntype TagErrXMLNameOption struct {\n\tXMLName xml.Name `xml:\",attr\"`\n\tCh      chan int\n}\ntype TagErrNameOption struct {\n\tCh chan int `xml:\"name,chardata\"`\n}\ntype TagErrCombo struct {\n\tCh chan int `xml:\",attr,chardata\"`\n}\ntype TagErrOmit struct {\n\tCh chan int `xml:\",chardata,omitempty\"`\n}\ntype TagErrNamespace struct {\n\tCh chan int `xml:\"ns ,attr\"`\n}\ntype TagErrTrailing struct {\n\tCh chan int `xml:\"a>\"`\n}\ntype TagErrChain struct {\n\tCh chan int `xml:\"a>b,attr\"`\n}\ntype TagErrConflict struct {\n\tN  Named    `xml:\"other\"`\n\tCh chan int\n}\ntype Dup1 struct{ V chan int }\ntype Dup2 struct{ V chan int }\ntype TagErrSameDepth struct {\n\tDup1\n\tDup2\n}\ntype Shallow struct {\n\tV int\n\tDup1\n}\ntype Deep struct {\n\tDup1\n\tV int\n}\ntype EmbedErr struct {\n\tTagErrTrailing\n}\ntype EmbedPointer struct {\n\t*Dup1\n}\ntype ParentConflict struct {\n\tA int      `xml:\"x>y\"`\n\tB chan int `xml:\"x\"`\n}\ntype ParentConflict2 struct {\n\tB chan int `xml:\"x\"`\n\tA int      `xml:\"x>y\"`\n}\ntype ParentMismatch struct {\n\tA int      `xml:\"p>y\"`\n\tB chan int `xml:\"q>z\"`\n}\ntype Spaces struct {\n\tA chan int `xml:\"urn:a v\"`\n\tB int      `xml:\"urn:b v\"`\n}\ntype Cycle *Cycle\n\ntype WrongArity chan int\n\nfunc (WrongArity) MarshalJSON() []byte { return nil }\n\ntype WrongType chan int\n\nfunc (WrongType) MarshalJSON() (string, error) { return \"\", nil }\n\nfunc three() (any, string, string) { return nil, \"\", \"\" }\n\ntype FuncMarshaler func()\n\nfunc (FuncMarshaler) MarshalJSON() ([]uint8, error) { return nil, nil }\n\ntype Bytes = []byte\n\ntype Key struct{ K int }\n\nfunc (Key) MarshalText() (Bytes, error) { return nil, nil }\n\ntype AnyAttr struct {\n\tA AttrMarshaler `xml:\",any,attr\"`\n}\n\ntype ItemA struct {\n\tXMLName xml.Name `xml:\"urn:a item\"`\n}\ntype ItemB struct {\n\tXMLName xml.Name `xml:\"urn:b item\"`\n}\ntype Items struct {\n\tA  ItemA\n\tB  ItemB\n\tCh chan int\n}\n\ntype CommentBad struct {\n\tC  string `xml:\",comment\"`\n\tCh chan int\n}\n\ntype AX struct{ Ch chan int }\ntype AS struct{ AX }\ntype AB struct{ AS }\ntype AC struct{ *AS }\ntype Addressed struct {\n\tAB\n\tAC\n}\n\ntype W struct{ D }\ntype Nest struct {\n\tD\n\tW\n}\n\ntype Omit struct {\n\tV chan int `xml:\"v,omitempty\"`\n}\n\nfunc fn() {\n\tjson.Marshal(Twice{})\n\tjson.Marshal(WrongArity(nil))\n\tjson.Marshal(WrongType(nil))\n\tjson.MarshalIndent(three())\n\txml.MarshalIndent(three())\n\tjson.Marshal(FuncMarshaler(nil))\n\tjson.Marshal(map[Key]int{})\n\txml.Marshal(AnyAttr{})\n\txml.Marshal(Items{})\n\txml.Marshal(CommentBad{})\n\tjson.Marshal(Addressed{})\n\tjson.Marshal([]byte{})\n\tjson.Marshal(Nest{})\n\txml.Marshal(Omit{})\n\tjson.Marshal(Tagged{})\n\tjson.Marshal(Clash{})\n\tjson.Marshal(Names{})\n\tjson.Marshal(TaggedEmbed{})\n\tjson.Marshal(PointerEmbed{})\n\tjson.Marshal(Iface{})\n\tjson.Marshal(map[Text]chan int{})\n\tjson.Marshal([]Text{})\n\tjson.MarshalIndent(complex(1, 2), \"\", \"\")\n\tvar enc *json.Encoder\n\tenc.SetIndent(\"\", \"\")\n\tjson.Valid(nil)\n\tbase64.StdEncoding.Encode(nil, nil)\n\t_ = len(\"x\")\n\n\txml.Marshal(Attrs{})\n\txml.Marshal(AttrsOK{})\n\txml.Marshal(AttrSlice{})\n\txml.Marshal(Modes{})\n\txml.Marshal(InnerBad{})\n\txml.Marshal(Spaced{})\n\txml.Marshal(Parents{})\n\txml.Marshal(ParentsDefault{})\n\txml.Marshal(UsesNamed{})\n\txml.Marshal(UsesNamedBad{})\n\txml.Marshal(TagErrXMLNameOption{})\n\txml.Marshal(TagErrNameOption{})\n\txml.Marshal(TagErrCombo{})\n\txml.Marshal(TagErrOmit{})\n\txml.Marshal(TagErrNamespace{})\n\txml.Marshal(TagErrTrailing{})\n\txml.Marshal(TagErrChain{})\n\txml.Marshal(TagErrConflict{})\n\txml.Marshal(TagErrSameDepth{})\n\txml.Marshal(Shallow{})\n\txml.Marshal(Deep{})\n\txml.Marshal(EmbedErr{})\n\txml.Marshal(EmbedPointer{})\n\txml.Marshal(ParentConflict{})\n\txml.Marshal(ParentConflict2{})\n\txml.Marshal(ParentMismatch{})\n\txml.Marshal(Spaces{})\n\txml.Marshal([]byte{})\n\txml.Marshal([4]byte{})\n\txml.Marshal([]chan int{})\n\txml.MarshalIndent(Iface{}, \"\", \"\")\n\txml.Marshal(xml.Name{})\n\tvar c Cycle\n\txml.Marshal(c)\n\txml.Marshal(func() {})\n}\n"

func runUnsupportedMarshal(t *testing.T, files map[string]string) []string {
	t.Helper()
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/marshal\n\ngo 1.25.0\n")
	for name, content := range files {
		writeFixture(t, filepath.Join(root, name), content)
	}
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
				"unsupported-marshal": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil || len(result.LoadDiagnostics) != 0 {
		t.Fatalf("unsupported-marshal result = %#v, %v", result, err)
	}
	found := make([]string, 0)
	for _, file := range result.Files {
		name := filepath.ToSlash(strings.TrimPrefix(file.Path, root + "/"))
		content := files[name]
		for _, diagnostic := range file.Diagnostics {
			line := strings.Count(content[:diagnostic.Range.Start], "\n") + 1
			column := diagnostic.Range.Start -
				strings.LastIndex(content[:diagnostic.Range.Start], "\n")
			if diagnostic.Help !=
				"exclude the field with a \"-\" tag, change its type, or give the type a Marshal method" {
				t.Fatalf("unsupported-marshal help = %q", diagnostic.Help)
			}
			found = append(
				found,
				fmt.Sprintf("%s:%d:%d: %s", name, line, column, diagnostic.Message),
			)
		}
	}
	sort.Strings(found)
	return found
}

func TestUnsupportedMarshalMatchesStaticcheckOnItsFixtures(t *testing.T) {
	t.Parallel()

	got := runUnsupportedMarshal(
		t,
		map[string]string{
			"a/CheckUnsupportedMarshal.go": staticcheckMarshalFixture,
			"b/generics.go": staticcheckMarshalGenericsFixture,
			"c/extra.go": extraMarshalFixture,
		},
	)
	// Staticcheck v0.8.1's output on the same files, verbatim.
	want := []string{
		"a/CheckUnsupportedMarshal.go:100:29: trying to marshal unsupported type chan int, via x.Ch",
		"a/CheckUnsupportedMarshal.go:103:29: trying to marshal unsupported type func(), via x.B",
		"a/CheckUnsupportedMarshal.go:105:15: trying to marshal unsupported type chan int, via x.T7.T3.Ch",
		"a/CheckUnsupportedMarshal.go:106:15: trying to marshal unsupported type PointerMarshaler, via x.F",
		"a/CheckUnsupportedMarshal.go:110:14: trying to marshal unsupported type chan int, via x.T7.T3.Ch",
		"a/CheckUnsupportedMarshal.go:111:14: trying to marshal unsupported type PointerMarshaler, via x.F",
		"a/CheckUnsupportedMarshal.go:126:15: trying to marshal unsupported type PointerMarshaler",
		"a/CheckUnsupportedMarshal.go:130:15: trying to marshal unsupported type PointerMarshaler, via x.F",
		"a/CheckUnsupportedMarshal.go:132:15: trying to marshal unsupported type PointerMarshaler, via x[0]",
		"a/CheckUnsupportedMarshal.go:136:15: trying to marshal unsupported type PointerMarshaler, via x[k]",
		"a/CheckUnsupportedMarshal.go:137:15: trying to marshal unsupported type PointerMarshaler, via x[k]",
		"a/CheckUnsupportedMarshal.go:138:15: trying to marshal unsupported type PointerMarshaler, via x[0][k]",
		"a/CheckUnsupportedMarshal.go:154:14: trying to marshal unsupported type PointerMarshaler",
		"a/CheckUnsupportedMarshal.go:158:14: trying to marshal unsupported type PointerMarshaler, via x.F",
		"a/CheckUnsupportedMarshal.go:160:14: trying to marshal unsupported type PointerMarshaler, via x[0]",
		"a/CheckUnsupportedMarshal.go:169:15: trying to marshal unsupported type map[interface{}]string",
		"a/CheckUnsupportedMarshal.go:172:15: trying to marshal unsupported type PointerMarshaler, via x[k]",
		"a/CheckUnsupportedMarshal.go:173:15: trying to marshal unsupported type PointerMarshaler, via x[k]",
		"a/CheckUnsupportedMarshal.go:174:15: trying to marshal unsupported type PointerMarshaler, via x[0][k]",
		"a/CheckUnsupportedMarshal.go:198:15: trying to marshal unsupported type map[PointerMarshaler]string",
		"a/CheckUnsupportedMarshal.go:205:14: trying to marshal unsupported type map[string]string",
		"a/CheckUnsupportedMarshal.go:227:15: trying to marshal unsupported type chan int, via x.lT4.C",
		"a/CheckUnsupportedMarshal.go:249:14: trying to marshal unsupported type chan int, via x.lT4.C",
		"a/CheckUnsupportedMarshal.go:260:15: trying to marshal unsupported type chan int, via x.Field.Field2[0].Map[k]",
		"a/CheckUnsupportedMarshal.go:265:15: trying to marshal unsupported type <-chan time.Time, via x.C",
		"a/CheckUnsupportedMarshal.go:276:14: trying to marshal unsupported type map[string]chan int, via x.Field.Field2[0].Map",
		"a/CheckUnsupportedMarshal.go:281:14: trying to marshal unsupported type <-chan time.Time, via x.C",
		"a/CheckUnsupportedMarshal.go:303:14: trying to marshal unsupported type map[string]string, via x.Field",
		"a/CheckUnsupportedMarshal.go:304:14: trying to marshal unsupported type map[string]string, via x.Field",
		"a/CheckUnsupportedMarshal.go:316:14: trying to marshal cyclic type P, via x.Foo.Bar",
		"a/CheckUnsupportedMarshal.go:322:15: trying to marshal unsupported type func(arg T1)",
		"a/CheckUnsupportedMarshal.go:323:14: trying to marshal unsupported type func(arg T1)",
		"a/CheckUnsupportedMarshal.go:327:21: trying to marshal unsupported type func(arg T1)",
		"a/CheckUnsupportedMarshal.go:328:20: trying to marshal unsupported type func(arg T1)",
		"a/CheckUnsupportedMarshal.go:81:15: trying to marshal unsupported type chan int, via x.Ch",
		"a/CheckUnsupportedMarshal.go:83:15: trying to marshal unsupported type func(), via x.B",
		"a/CheckUnsupportedMarshal.go:87:30: trying to marshal unsupported type chan int, via x.Ch",
		"a/CheckUnsupportedMarshal.go:89:30: trying to marshal unsupported type func(), via x.B",
		"a/CheckUnsupportedMarshal.go:94:14: trying to marshal unsupported type chan int, via x.Ch",
		"a/CheckUnsupportedMarshal.go:97:14: trying to marshal unsupported type func(), via x.B",
		"b/generics.go:15:15: trying to marshal unsupported type chan int, via x[k]",
		"c/extra.go:242:15: trying to marshal unsupported type WrongArity",
		"c/extra.go:243:15: trying to marshal unsupported type WrongType",
		"c/extra.go:249:14: trying to marshal unsupported type chan int, via x.Ch",
		"c/extra.go:253:15: trying to marshal unsupported type chan int, via x.D.Ch",
		"c/extra.go:254:14: trying to marshal unsupported type chan int, via x.V",
		"c/extra.go:255:15: trying to marshal unsupported type chan int, via x.E1.F",
		"c/extra.go:257:15: trying to marshal unsupported type chan int, via x.Odd",
		"c/extra.go:258:15: trying to marshal unsupported type chan int, via x.D.Ch",
		"c/extra.go:259:15: trying to marshal unsupported type chan int, via x.D.Ch",
		"c/extra.go:261:15: trying to marshal unsupported type chan int, via x[k]",
		"c/extra.go:270:14: trying to marshal unsupported type chan int, via x.A",
		"c/extra.go:272:14: trying to marshal unsupported type chan int, via x.S[0]",
		"c/extra.go:273:14: trying to marshal unsupported type chan int, via x.Any",
		"c/extra.go:274:14: trying to marshal unsupported type chan int, via x.Inner",
		"c/extra.go:275:14: trying to marshal unsupported type chan int, via x.F",
		"c/extra.go:276:14: trying to marshal unsupported type chan int, via x.F",
		"c/extra.go:277:14: trying to marshal unsupported type chan int, via x.F",
		"c/extra.go:278:14: trying to marshal unsupported type chan int, via x.Ch",
		"c/extra.go:292:14: trying to marshal unsupported type chan int, via x.Dup1.V",
		"c/extra.go:295:14: trying to marshal unsupported type chan int, via x.B",
		"c/extra.go:296:14: trying to marshal unsupported type chan int, via x.A",
		"c/extra.go:299:14: trying to marshal unsupported type chan int, via x[0]",
		"c/extra.go:303:14: trying to marshal cyclic type Cycle",
		"c/extra.go:304:14: trying to marshal unsupported type func()",
	}
	sort.Strings(want)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("unsupported-marshal = %q", got)
	}
}
