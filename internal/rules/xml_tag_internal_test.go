package rules

import (
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"testing"
)

const xmlTagProbeSource = `package sample

import "encoding/xml"

type Plain struct{ A int }

type Named struct {
	XMLName xml.Name ` +
	"`xml:\"foo\"`" +
	`
}

type Spaced struct {
	XMLName xml.Name ` +
	"`xml:\"urn:x foo\"`" +
	`
}

type BadName struct {
	XMLName xml.Name ` +
	"`xml:\"foo,attr\"`" +
	`
}

type Diverge struct {
	XMLName xml.Name ` +
	"`json:\"\\q\" xml:\"foo\"`" +
	`
}

type Fields struct {
	I       int
	P       Plain
	N       Named
	NP      *Named
	NPP     **Named
	S       Spaced
	B       BadName
	D       Diverge
	XMLName xml.Name
}
`

var xmlTagProbeTags = []string{
	"",
	"a",
	"a,attr",
	"a,omitempty",
	",omitempty",
	",attr",
	",chardata",
	",cdata",
	",innerxml",
	",comment",
	",any",
	",any,attr",
	",attr,innerxml",
	",chardata,omitempty",
	",comment,omitempty",
	",any,omitempty",
	"a,chardata",
	"a,innerxml",
	"a,any",
	"ns a",
	"ns ",
	"ns ,attr",
	"a>b",
	"a>",
	">a",
	">",
	"a>b,attr",
	"a>b,omitempty",
	"a>b,any",
	"a,unknown",
	"a,,",
	",",
	"foo",
	"bar",
	"urn:x foo",
	"urn:y bar",
	"a b c",
	"a,attr,any",
	"a,cdata,chardata",
	"a>b>c,",
	"-",
	"-,",
	"a,attr,omitempty",
	"x>foo",
}

func xmlTagProbeFields(t *testing.T) (*types.Package, []*types.Var) {
	t.Helper()
	fileSet := token.NewFileSet()
	syntax, err := parser.ParseFile(fileSet, "sample.go", xmlTagProbeSource, 0)
	if err != nil {
		t.Fatal(err)
	}
	config := &types.Config{Importer: importer.ForCompiler(fileSet, "source", nil)}
	pkg, err := config.Check("example.com/sample", fileSet, []*ast.File{syntax}, nil)
	if err != nil {
		t.Fatal(err)
	}
	structure := pkg.Scope().Lookup("Fields").Type().Underlying().(*types.Struct)
	fields := make([]*types.Var, 0, structure.NumFields())
	for index := range structure.NumFields() {
		fields = append(fields, structure.Field(index))
	}
	return pkg, fields
}

// xmlTagCharacterization pins, for each probe field and tag, what the two
// xml tag parsers that encoding-tag-option and unsupported-marshal used
// before they were merged returned: unsupported-marshal's name, namespace,
// flags and parents, or "error", and encoding-tag-option's error message, or
// "" for a valid tag. The D rows pin the one place the two rules' XMLName
// lookups differ: Diverge's tag is malformed, so encoding/xml still reads
// its xml value but encoding-tag-option's tag parser reads none.
var xmlTagCharacterization = []struct {
	field, tag, unsupported, encoding string
}{
	{"D", "", "\"foo\" \"\" 1 []", ""},
	{"D", "a", "error", ""},
	{"D", "a,attr", "\"a\" \"\" 2 []", ""},
	{"D", "a,omitempty", "error", ""},
	{"D", ",omitempty", "\"foo\" \"\" 129 []", ""},
	{"D", ",attr", "\"foo\" \"\" 2 []", ""},
	{"D", ",chardata", "\"foo\" \"\" 8 []", ""},
	{"D", ",cdata", "\"foo\" \"\" 4 []", ""},
	{"D", ",innerxml", "\"foo\" \"\" 16 []", ""},
	{"D", ",comment", "\"foo\" \"\" 32 []", ""},
	{"D", ",any", "\"foo\" \"\" 65 []", ""},
	{"D", ",any,attr", "\"foo\" \"\" 66 []", ""},
	{"D", ",attr,innerxml", "error", "invalid combination of options: \",attr,innerxml\""},
	{"D", ",chardata,omitempty", "error", "can only use omitempty on elements and attributes"},
	{"D", ",comment,omitempty", "error", "can only use omitempty on elements and attributes"},
	{"D", ",any,omitempty", "\"foo\" \"\" 193 []", ""},
	{"D", "a,chardata", "error", "cannot specify name together with option ,chardata"},
	{"D", "a,innerxml", "error", "cannot specify name together with option ,innerxml"},
	{"D", "a,any", "error", "cannot specify name together with option ,any"},
	{"D", "ns a", "error", ""},
	{"D", "ns ", "error", "namespace without name: \"ns \""},
	{"D", "ns ,attr", "error", "namespace without name: \"ns ,attr\""},
	{"D", "a>b", "error", ""},
	{"D", "a>", "error", "trailing '>'"},
	{"D", ">a", "error", ""},
	{"D", ">", "error", "trailing '>'"},
	{"D", "a>b,attr", "error", "a>b chain not valid with attr flag"},
	{"D", "a>b,omitempty", "error", ""},
	{"D", "a>b,any", "error", "cannot specify name together with option ,any"},
	{"D", "a,unknown", "error", ""},
	{"D", "a,,", "error", ""},
	{"D", ",", "\"foo\" \"\" 1 []", ""},
	{"D", "foo", "\"foo\" \"\" 1 []", ""},
	{"D", "bar", "error", ""},
	{"D", "urn:x foo", "\"foo\" \"urn:x\" 1 []", ""},
	{"D", "urn:y bar", "error", ""},
	{"D", "a b c", "error", ""},
	{"D", "a,attr,any", "error", "cannot specify name together with option ,any,attr"},
	{"D", "a,cdata,chardata", "error", "invalid combination of options: \"a,cdata,chardata\""},
	{"D", "a>b>c,", "error", ""},
	{"D", "-", "error", ""},
	{"D", "-,", "error", ""},
	{"D", "a,attr,omitempty", "\"a\" \"\" 130 []", ""},
	{"D", "x>foo", "\"foo\" \"\" 1 [\"x\"]", ""},
	{"I", "", "\"I\" \"\" 1 []", ""},
	{"I", "a", "\"a\" \"\" 1 []", ""},
	{"I", "a,attr", "\"a\" \"\" 2 []", ""},
	{"I", "a,omitempty", "\"a\" \"\" 129 []", ""},
	{"I", ",omitempty", "\"I\" \"\" 129 []", ""},
	{"I", ",attr", "\"I\" \"\" 2 []", ""},
	{"I", ",chardata", "\"I\" \"\" 8 []", ""},
	{"I", ",cdata", "\"I\" \"\" 4 []", ""},
	{"I", ",innerxml", "\"I\" \"\" 16 []", ""},
	{"I", ",comment", "\"I\" \"\" 32 []", ""},
	{"I", ",any", "\"I\" \"\" 65 []", ""},
	{"I", ",any,attr", "\"I\" \"\" 66 []", ""},
	{"I", ",attr,innerxml", "error", "invalid combination of options: \",attr,innerxml\""},
	{"I", ",chardata,omitempty", "error", "can only use omitempty on elements and attributes"},
	{"I", ",comment,omitempty", "error", "can only use omitempty on elements and attributes"},
	{"I", ",any,omitempty", "\"I\" \"\" 193 []", ""},
	{"I", "a,chardata", "error", "cannot specify name together with option ,chardata"},
	{"I", "a,innerxml", "error", "cannot specify name together with option ,innerxml"},
	{"I", "a,any", "error", "cannot specify name together with option ,any"},
	{"I", "ns a", "\"a\" \"ns\" 1 []", ""},
	{"I", "ns ", "error", "namespace without name: \"ns \""},
	{"I", "ns ,attr", "error", "namespace without name: \"ns ,attr\""},
	{"I", "a>b", "\"b\" \"\" 1 [\"a\"]", ""},
	{"I", "a>", "error", "trailing '>'"},
	{"I", ">a", "\"a\" \"\" 1 [\"I\"]", ""},
	{"I", ">", "error", "trailing '>'"},
	{"I", "a>b,attr", "error", "a>b chain not valid with attr flag"},
	{"I", "a>b,omitempty", "\"b\" \"\" 129 [\"a\"]", ""},
	{"I", "a>b,any", "error", "cannot specify name together with option ,any"},
	{"I", "a,unknown", "\"a\" \"\" 1 []", ""},
	{"I", "a,,", "\"a\" \"\" 1 []", ""},
	{"I", ",", "\"I\" \"\" 1 []", ""},
	{"I", "foo", "\"foo\" \"\" 1 []", ""},
	{"I", "bar", "\"bar\" \"\" 1 []", ""},
	{"I", "urn:x foo", "\"foo\" \"urn:x\" 1 []", ""},
	{"I", "urn:y bar", "\"bar\" \"urn:y\" 1 []", ""},
	{"I", "a b c", "\"b c\" \"a\" 1 []", ""},
	{"I", "a,attr,any", "error", "cannot specify name together with option ,any,attr"},
	{"I", "a,cdata,chardata", "error", "invalid combination of options: \"a,cdata,chardata\""},
	{"I", "a>b>c,", "\"c\" \"\" 1 [\"a\" \"b\"]", ""},
	{"I", "-", "\"-\" \"\" 1 []", ""},
	{"I", "-,", "\"-\" \"\" 1 []", ""},
	{"I", "a,attr,omitempty", "\"a\" \"\" 130 []", ""},
	{"I", "x>foo", "\"foo\" \"\" 1 [\"x\"]", ""},
	{"P", "", "\"P\" \"\" 1 []", ""},
	{"P", "a", "\"a\" \"\" 1 []", ""},
	{"P", "a,attr", "\"a\" \"\" 2 []", ""},
	{"P", "a,omitempty", "\"a\" \"\" 129 []", ""},
	{"P", ",omitempty", "\"P\" \"\" 129 []", ""},
	{"P", ",attr", "\"P\" \"\" 2 []", ""},
	{"P", ",chardata", "\"P\" \"\" 8 []", ""},
	{"P", ",cdata", "\"P\" \"\" 4 []", ""},
	{"P", ",innerxml", "\"P\" \"\" 16 []", ""},
	{"P", ",comment", "\"P\" \"\" 32 []", ""},
	{"P", ",any", "\"P\" \"\" 65 []", ""},
	{"P", ",any,attr", "\"P\" \"\" 66 []", ""},
	{"P", ",attr,innerxml", "error", "invalid combination of options: \",attr,innerxml\""},
	{"P", ",chardata,omitempty", "error", "can only use omitempty on elements and attributes"},
	{"P", ",comment,omitempty", "error", "can only use omitempty on elements and attributes"},
	{"P", ",any,omitempty", "\"P\" \"\" 193 []", ""},
	{"P", "a,chardata", "error", "cannot specify name together with option ,chardata"},
	{"P", "a,innerxml", "error", "cannot specify name together with option ,innerxml"},
	{"P", "a,any", "error", "cannot specify name together with option ,any"},
	{"P", "ns a", "\"a\" \"ns\" 1 []", ""},
	{"P", "ns ", "error", "namespace without name: \"ns \""},
	{"P", "ns ,attr", "error", "namespace without name: \"ns ,attr\""},
	{"P", "a>b", "\"b\" \"\" 1 [\"a\"]", ""},
	{"P", "a>", "error", "trailing '>'"},
	{"P", ">a", "\"a\" \"\" 1 [\"P\"]", ""},
	{"P", ">", "error", "trailing '>'"},
	{"P", "a>b,attr", "error", "a>b chain not valid with attr flag"},
	{"P", "a>b,omitempty", "\"b\" \"\" 129 [\"a\"]", ""},
	{"P", "a>b,any", "error", "cannot specify name together with option ,any"},
	{"P", "a,unknown", "\"a\" \"\" 1 []", ""},
	{"P", "a,,", "\"a\" \"\" 1 []", ""},
	{"P", ",", "\"P\" \"\" 1 []", ""},
	{"P", "foo", "\"foo\" \"\" 1 []", ""},
	{"P", "bar", "\"bar\" \"\" 1 []", ""},
	{"P", "urn:x foo", "\"foo\" \"urn:x\" 1 []", ""},
	{"P", "urn:y bar", "\"bar\" \"urn:y\" 1 []", ""},
	{"P", "a b c", "\"b c\" \"a\" 1 []", ""},
	{"P", "a,attr,any", "error", "cannot specify name together with option ,any,attr"},
	{"P", "a,cdata,chardata", "error", "invalid combination of options: \"a,cdata,chardata\""},
	{"P", "a>b>c,", "\"c\" \"\" 1 [\"a\" \"b\"]", ""},
	{"P", "-", "\"-\" \"\" 1 []", ""},
	{"P", "-,", "\"-\" \"\" 1 []", ""},
	{"P", "a,attr,omitempty", "\"a\" \"\" 130 []", ""},
	{"P", "x>foo", "\"foo\" \"\" 1 [\"x\"]", ""},
	{"N", "", "\"foo\" \"\" 1 []", ""},
	{"N", "a", "error", "name \"a\" conflicts with name \"foo\" in Named.XMLName"},
	{"N", "a,attr", "\"a\" \"\" 2 []", ""},
	{"N", "a,omitempty", "error", "name \"a\" conflicts with name \"foo\" in Named.XMLName"},
	{"N", ",omitempty", "\"foo\" \"\" 129 []", ""},
	{"N", ",attr", "\"foo\" \"\" 2 []", ""},
	{"N", ",chardata", "\"foo\" \"\" 8 []", ""},
	{"N", ",cdata", "\"foo\" \"\" 4 []", ""},
	{"N", ",innerxml", "\"foo\" \"\" 16 []", ""},
	{"N", ",comment", "\"foo\" \"\" 32 []", ""},
	{"N", ",any", "\"foo\" \"\" 65 []", ""},
	{"N", ",any,attr", "\"foo\" \"\" 66 []", ""},
	{"N", ",attr,innerxml", "error", "invalid combination of options: \",attr,innerxml\""},
	{"N", ",chardata,omitempty", "error", "can only use omitempty on elements and attributes"},
	{"N", ",comment,omitempty", "error", "can only use omitempty on elements and attributes"},
	{"N", ",any,omitempty", "\"foo\" \"\" 193 []", ""},
	{"N", "a,chardata", "error", "cannot specify name together with option ,chardata"},
	{"N", "a,innerxml", "error", "cannot specify name together with option ,innerxml"},
	{"N", "a,any", "error", "cannot specify name together with option ,any"},
	{"N", "ns a", "error", "name \"a\" conflicts with name \"foo\" in Named.XMLName"},
	{"N", "ns ", "error", "namespace without name: \"ns \""},
	{"N", "ns ,attr", "error", "namespace without name: \"ns ,attr\""},
	{"N", "a>b", "error", "name \"b\" conflicts with name \"foo\" in Named.XMLName"},
	{"N", "a>", "error", "trailing '>'"},
	{"N", ">a", "error", "name \"a\" conflicts with name \"foo\" in Named.XMLName"},
	{"N", ">", "error", "trailing '>'"},
	{"N", "a>b,attr", "error", "a>b chain not valid with attr flag"},
	{"N", "a>b,omitempty", "error", "name \"b\" conflicts with name \"foo\" in Named.XMLName"},
	{"N", "a>b,any", "error", "cannot specify name together with option ,any"},
	{"N", "a,unknown", "error", "name \"a\" conflicts with name \"foo\" in Named.XMLName"},
	{"N", "a,,", "error", "name \"a\" conflicts with name \"foo\" in Named.XMLName"},
	{"N", ",", "\"foo\" \"\" 1 []", ""},
	{"N", "foo", "\"foo\" \"\" 1 []", ""},
	{"N", "bar", "error", "name \"bar\" conflicts with name \"foo\" in Named.XMLName"},
	{"N", "urn:x foo", "\"foo\" \"urn:x\" 1 []", ""},
	{"N", "urn:y bar", "error", "name \"bar\" conflicts with name \"foo\" in Named.XMLName"},
	{"N", "a b c", "error", "name \"b c\" conflicts with name \"foo\" in Named.XMLName"},
	{"N", "a,attr,any", "error", "cannot specify name together with option ,any,attr"},
	{"N", "a,cdata,chardata", "error", "invalid combination of options: \"a,cdata,chardata\""},
	{"N", "a>b>c,", "error", "name \"c\" conflicts with name \"foo\" in Named.XMLName"},
	{"N", "-", "error", "name \"-\" conflicts with name \"foo\" in Named.XMLName"},
	{"N", "-,", "error", "name \"-\" conflicts with name \"foo\" in Named.XMLName"},
	{"N", "a,attr,omitempty", "\"a\" \"\" 130 []", ""},
	{"N", "x>foo", "\"foo\" \"\" 1 [\"x\"]", ""},
	{"NP", "", "\"foo\" \"\" 1 []", ""},
	{"NP", "a", "error", "name \"a\" conflicts with name \"foo\" in *Named.XMLName"},
	{"NP", "a,attr", "\"a\" \"\" 2 []", ""},
	{"NP", "a,omitempty", "error", "name \"a\" conflicts with name \"foo\" in *Named.XMLName"},
	{"NP", ",omitempty", "\"foo\" \"\" 129 []", ""},
	{"NP", ",attr", "\"foo\" \"\" 2 []", ""},
	{"NP", ",chardata", "\"foo\" \"\" 8 []", ""},
	{"NP", ",cdata", "\"foo\" \"\" 4 []", ""},
	{"NP", ",innerxml", "\"foo\" \"\" 16 []", ""},
	{"NP", ",comment", "\"foo\" \"\" 32 []", ""},
	{"NP", ",any", "\"foo\" \"\" 65 []", ""},
	{"NP", ",any,attr", "\"foo\" \"\" 66 []", ""},
	{"NP", ",attr,innerxml", "error", "invalid combination of options: \",attr,innerxml\""},
	{"NP", ",chardata,omitempty", "error", "can only use omitempty on elements and attributes"},
	{"NP", ",comment,omitempty", "error", "can only use omitempty on elements and attributes"},
	{"NP", ",any,omitempty", "\"foo\" \"\" 193 []", ""},
	{"NP", "a,chardata", "error", "cannot specify name together with option ,chardata"},
	{"NP", "a,innerxml", "error", "cannot specify name together with option ,innerxml"},
	{"NP", "a,any", "error", "cannot specify name together with option ,any"},
	{"NP", "ns a", "error", "name \"a\" conflicts with name \"foo\" in *Named.XMLName"},
	{"NP", "ns ", "error", "namespace without name: \"ns \""},
	{"NP", "ns ,attr", "error", "namespace without name: \"ns ,attr\""},
	{"NP", "a>b", "error", "name \"b\" conflicts with name \"foo\" in *Named.XMLName"},
	{"NP", "a>", "error", "trailing '>'"},
	{"NP", ">a", "error", "name \"a\" conflicts with name \"foo\" in *Named.XMLName"},
	{"NP", ">", "error", "trailing '>'"},
	{"NP", "a>b,attr", "error", "a>b chain not valid with attr flag"},
	{
		"NP",
		"a>b,omitempty",
		"error",
		"name \"b\" conflicts with name \"foo\" in *Named.XMLName",
	},
	{"NP", "a>b,any", "error", "cannot specify name together with option ,any"},
	{"NP", "a,unknown", "error", "name \"a\" conflicts with name \"foo\" in *Named.XMLName"},
	{"NP", "a,,", "error", "name \"a\" conflicts with name \"foo\" in *Named.XMLName"},
	{"NP", ",", "\"foo\" \"\" 1 []", ""},
	{"NP", "foo", "\"foo\" \"\" 1 []", ""},
	{"NP", "bar", "error", "name \"bar\" conflicts with name \"foo\" in *Named.XMLName"},
	{"NP", "urn:x foo", "\"foo\" \"urn:x\" 1 []", ""},
	{"NP", "urn:y bar", "error", "name \"bar\" conflicts with name \"foo\" in *Named.XMLName"},
	{"NP", "a b c", "error", "name \"b c\" conflicts with name \"foo\" in *Named.XMLName"},
	{"NP", "a,attr,any", "error", "cannot specify name together with option ,any,attr"},
	{"NP", "a,cdata,chardata", "error", "invalid combination of options: \"a,cdata,chardata\""},
	{"NP", "a>b>c,", "error", "name \"c\" conflicts with name \"foo\" in *Named.XMLName"},
	{"NP", "-", "error", "name \"-\" conflicts with name \"foo\" in *Named.XMLName"},
	{"NP", "-,", "error", "name \"-\" conflicts with name \"foo\" in *Named.XMLName"},
	{"NP", "a,attr,omitempty", "\"a\" \"\" 130 []", ""},
	{"NP", "x>foo", "\"foo\" \"\" 1 [\"x\"]", ""},
	{"NPP", "", "\"foo\" \"\" 1 []", ""},
	{"NPP", "a", "error", "name \"a\" conflicts with name \"foo\" in **Named.XMLName"},
	{"NPP", "a,attr", "\"a\" \"\" 2 []", ""},
	{
		"NPP",
		"a,omitempty",
		"error",
		"name \"a\" conflicts with name \"foo\" in **Named.XMLName",
	},
	{"NPP", ",omitempty", "\"foo\" \"\" 129 []", ""},
	{"NPP", ",attr", "\"foo\" \"\" 2 []", ""},
	{"NPP", ",chardata", "\"foo\" \"\" 8 []", ""},
	{"NPP", ",cdata", "\"foo\" \"\" 4 []", ""},
	{"NPP", ",innerxml", "\"foo\" \"\" 16 []", ""},
	{"NPP", ",comment", "\"foo\" \"\" 32 []", ""},
	{"NPP", ",any", "\"foo\" \"\" 65 []", ""},
	{"NPP", ",any,attr", "\"foo\" \"\" 66 []", ""},
	{"NPP", ",attr,innerxml", "error", "invalid combination of options: \",attr,innerxml\""},
	{
		"NPP",
		",chardata,omitempty",
		"error",
		"can only use omitempty on elements and attributes",
	},
	{"NPP", ",comment,omitempty", "error", "can only use omitempty on elements and attributes"},
	{"NPP", ",any,omitempty", "\"foo\" \"\" 193 []", ""},
	{"NPP", "a,chardata", "error", "cannot specify name together with option ,chardata"},
	{"NPP", "a,innerxml", "error", "cannot specify name together with option ,innerxml"},
	{"NPP", "a,any", "error", "cannot specify name together with option ,any"},
	{"NPP", "ns a", "error", "name \"a\" conflicts with name \"foo\" in **Named.XMLName"},
	{"NPP", "ns ", "error", "namespace without name: \"ns \""},
	{"NPP", "ns ,attr", "error", "namespace without name: \"ns ,attr\""},
	{"NPP", "a>b", "error", "name \"b\" conflicts with name \"foo\" in **Named.XMLName"},
	{"NPP", "a>", "error", "trailing '>'"},
	{"NPP", ">a", "error", "name \"a\" conflicts with name \"foo\" in **Named.XMLName"},
	{"NPP", ">", "error", "trailing '>'"},
	{"NPP", "a>b,attr", "error", "a>b chain not valid with attr flag"},
	{
		"NPP",
		"a>b,omitempty",
		"error",
		"name \"b\" conflicts with name \"foo\" in **Named.XMLName",
	},
	{"NPP", "a>b,any", "error", "cannot specify name together with option ,any"},
	{"NPP", "a,unknown", "error", "name \"a\" conflicts with name \"foo\" in **Named.XMLName"},
	{"NPP", "a,,", "error", "name \"a\" conflicts with name \"foo\" in **Named.XMLName"},
	{"NPP", ",", "\"foo\" \"\" 1 []", ""},
	{"NPP", "foo", "\"foo\" \"\" 1 []", ""},
	{"NPP", "bar", "error", "name \"bar\" conflicts with name \"foo\" in **Named.XMLName"},
	{"NPP", "urn:x foo", "\"foo\" \"urn:x\" 1 []", ""},
	{
		"NPP",
		"urn:y bar",
		"error",
		"name \"bar\" conflicts with name \"foo\" in **Named.XMLName",
	},
	{"NPP", "a b c", "error", "name \"b c\" conflicts with name \"foo\" in **Named.XMLName"},
	{"NPP", "a,attr,any", "error", "cannot specify name together with option ,any,attr"},
	{
		"NPP",
		"a,cdata,chardata",
		"error",
		"invalid combination of options: \"a,cdata,chardata\"",
	},
	{"NPP", "a>b>c,", "error", "name \"c\" conflicts with name \"foo\" in **Named.XMLName"},
	{"NPP", "-", "error", "name \"-\" conflicts with name \"foo\" in **Named.XMLName"},
	{"NPP", "-,", "error", "name \"-\" conflicts with name \"foo\" in **Named.XMLName"},
	{"NPP", "a,attr,omitempty", "\"a\" \"\" 130 []", ""},
	{"NPP", "x>foo", "\"foo\" \"\" 1 [\"x\"]", ""},
	{"S", "", "\"foo\" \"urn:x\" 1 []", ""},
	{"S", "a", "error", "name \"a\" conflicts with name \"foo\" in Spaced.XMLName"},
	{"S", "a,attr", "\"a\" \"\" 2 []", ""},
	{"S", "a,omitempty", "error", "name \"a\" conflicts with name \"foo\" in Spaced.XMLName"},
	{"S", ",omitempty", "\"foo\" \"urn:x\" 129 []", ""},
	{"S", ",attr", "\"foo\" \"urn:x\" 2 []", ""},
	{"S", ",chardata", "\"foo\" \"urn:x\" 8 []", ""},
	{"S", ",cdata", "\"foo\" \"urn:x\" 4 []", ""},
	{"S", ",innerxml", "\"foo\" \"urn:x\" 16 []", ""},
	{"S", ",comment", "\"foo\" \"urn:x\" 32 []", ""},
	{"S", ",any", "\"foo\" \"urn:x\" 65 []", ""},
	{"S", ",any,attr", "\"foo\" \"urn:x\" 66 []", ""},
	{"S", ",attr,innerxml", "error", "invalid combination of options: \",attr,innerxml\""},
	{"S", ",chardata,omitempty", "error", "can only use omitempty on elements and attributes"},
	{"S", ",comment,omitempty", "error", "can only use omitempty on elements and attributes"},
	{"S", ",any,omitempty", "\"foo\" \"urn:x\" 193 []", ""},
	{"S", "a,chardata", "error", "cannot specify name together with option ,chardata"},
	{"S", "a,innerxml", "error", "cannot specify name together with option ,innerxml"},
	{"S", "a,any", "error", "cannot specify name together with option ,any"},
	{"S", "ns a", "error", "name \"a\" conflicts with name \"foo\" in Spaced.XMLName"},
	{"S", "ns ", "error", "namespace without name: \"ns \""},
	{"S", "ns ,attr", "error", "namespace without name: \"ns ,attr\""},
	{"S", "a>b", "error", "name \"b\" conflicts with name \"foo\" in Spaced.XMLName"},
	{"S", "a>", "error", "trailing '>'"},
	{"S", ">a", "error", "name \"a\" conflicts with name \"foo\" in Spaced.XMLName"},
	{"S", ">", "error", "trailing '>'"},
	{"S", "a>b,attr", "error", "a>b chain not valid with attr flag"},
	{"S", "a>b,omitempty", "error", "name \"b\" conflicts with name \"foo\" in Spaced.XMLName"},
	{"S", "a>b,any", "error", "cannot specify name together with option ,any"},
	{"S", "a,unknown", "error", "name \"a\" conflicts with name \"foo\" in Spaced.XMLName"},
	{"S", "a,,", "error", "name \"a\" conflicts with name \"foo\" in Spaced.XMLName"},
	{"S", ",", "\"foo\" \"urn:x\" 1 []", ""},
	{"S", "foo", "\"foo\" \"\" 1 []", ""},
	{"S", "bar", "error", "name \"bar\" conflicts with name \"foo\" in Spaced.XMLName"},
	{"S", "urn:x foo", "\"foo\" \"urn:x\" 1 []", ""},
	{"S", "urn:y bar", "error", "name \"bar\" conflicts with name \"foo\" in Spaced.XMLName"},
	{"S", "a b c", "error", "name \"b c\" conflicts with name \"foo\" in Spaced.XMLName"},
	{"S", "a,attr,any", "error", "cannot specify name together with option ,any,attr"},
	{"S", "a,cdata,chardata", "error", "invalid combination of options: \"a,cdata,chardata\""},
	{"S", "a>b>c,", "error", "name \"c\" conflicts with name \"foo\" in Spaced.XMLName"},
	{"S", "-", "error", "name \"-\" conflicts with name \"foo\" in Spaced.XMLName"},
	{"S", "-,", "error", "name \"-\" conflicts with name \"foo\" in Spaced.XMLName"},
	{"S", "a,attr,omitempty", "\"a\" \"\" 130 []", ""},
	{"S", "x>foo", "\"foo\" \"\" 1 [\"x\"]", ""},
	{"B", "", "\"B\" \"\" 1 []", ""},
	{"B", "a", "\"a\" \"\" 1 []", ""},
	{"B", "a,attr", "\"a\" \"\" 2 []", ""},
	{"B", "a,omitempty", "\"a\" \"\" 129 []", ""},
	{"B", ",omitempty", "\"B\" \"\" 129 []", ""},
	{"B", ",attr", "\"B\" \"\" 2 []", ""},
	{"B", ",chardata", "\"B\" \"\" 8 []", ""},
	{"B", ",cdata", "\"B\" \"\" 4 []", ""},
	{"B", ",innerxml", "\"B\" \"\" 16 []", ""},
	{"B", ",comment", "\"B\" \"\" 32 []", ""},
	{"B", ",any", "\"B\" \"\" 65 []", ""},
	{"B", ",any,attr", "\"B\" \"\" 66 []", ""},
	{"B", ",attr,innerxml", "error", "invalid combination of options: \",attr,innerxml\""},
	{"B", ",chardata,omitempty", "error", "can only use omitempty on elements and attributes"},
	{"B", ",comment,omitempty", "error", "can only use omitempty on elements and attributes"},
	{"B", ",any,omitempty", "\"B\" \"\" 193 []", ""},
	{"B", "a,chardata", "error", "cannot specify name together with option ,chardata"},
	{"B", "a,innerxml", "error", "cannot specify name together with option ,innerxml"},
	{"B", "a,any", "error", "cannot specify name together with option ,any"},
	{"B", "ns a", "\"a\" \"ns\" 1 []", ""},
	{"B", "ns ", "error", "namespace without name: \"ns \""},
	{"B", "ns ,attr", "error", "namespace without name: \"ns ,attr\""},
	{"B", "a>b", "\"b\" \"\" 1 [\"a\"]", ""},
	{"B", "a>", "error", "trailing '>'"},
	{"B", ">a", "\"a\" \"\" 1 [\"B\"]", ""},
	{"B", ">", "error", "trailing '>'"},
	{"B", "a>b,attr", "error", "a>b chain not valid with attr flag"},
	{"B", "a>b,omitempty", "\"b\" \"\" 129 [\"a\"]", ""},
	{"B", "a>b,any", "error", "cannot specify name together with option ,any"},
	{"B", "a,unknown", "\"a\" \"\" 1 []", ""},
	{"B", "a,,", "\"a\" \"\" 1 []", ""},
	{"B", ",", "\"B\" \"\" 1 []", ""},
	{"B", "foo", "\"foo\" \"\" 1 []", ""},
	{"B", "bar", "\"bar\" \"\" 1 []", ""},
	{"B", "urn:x foo", "\"foo\" \"urn:x\" 1 []", ""},
	{"B", "urn:y bar", "\"bar\" \"urn:y\" 1 []", ""},
	{"B", "a b c", "\"b c\" \"a\" 1 []", ""},
	{"B", "a,attr,any", "error", "cannot specify name together with option ,any,attr"},
	{"B", "a,cdata,chardata", "error", "invalid combination of options: \"a,cdata,chardata\""},
	{"B", "a>b>c,", "\"c\" \"\" 1 [\"a\" \"b\"]", ""},
	{"B", "-", "\"-\" \"\" 1 []", ""},
	{"B", "-,", "\"-\" \"\" 1 []", ""},
	{"B", "a,attr,omitempty", "\"a\" \"\" 130 []", ""},
	{"B", "x>foo", "\"foo\" \"\" 1 [\"x\"]", ""},
	{"XMLName", "", "\"\" \"\" 1 []", ""},
	{"XMLName", "a", "\"a\" \"\" 1 []", ""},
	{"XMLName", "a,attr", "error", "cannot use option attr on XMLName field"},
	{"XMLName", "a,omitempty", "\"a\" \"\" 129 []", ""},
	{"XMLName", ",omitempty", "\"\" \"\" 129 []", ""},
	{"XMLName", ",attr", "error", "cannot use option attr on XMLName field"},
	{"XMLName", ",chardata", "error", "cannot use option chardata on XMLName field"},
	{"XMLName", ",cdata", "error", "cannot use option cdata on XMLName field"},
	{"XMLName", ",innerxml", "error", "cannot use option innerxml on XMLName field"},
	{"XMLName", ",comment", "error", "cannot use option comment on XMLName field"},
	{"XMLName", ",any", "error", "cannot use option any on XMLName field"},
	{"XMLName", ",any,attr", "error", "cannot use option any,attr on XMLName field"},
	{
		"XMLName",
		",attr,innerxml",
		"error",
		"invalid combination of options: \",attr,innerxml\"",
	},
	{"XMLName", ",chardata,omitempty", "error", "cannot use option chardata on XMLName field"},
	{"XMLName", ",comment,omitempty", "error", "cannot use option comment on XMLName field"},
	{"XMLName", ",any,omitempty", "error", "cannot use option any on XMLName field"},
	{"XMLName", "a,chardata", "error", "cannot use option chardata on XMLName field"},
	{"XMLName", "a,innerxml", "error", "cannot use option innerxml on XMLName field"},
	{"XMLName", "a,any", "error", "cannot use option any on XMLName field"},
	{"XMLName", "ns a", "\"a\" \"ns\" 1 []", ""},
	{"XMLName", "ns ", "error", "namespace without name: \"ns \""},
	{"XMLName", "ns ,attr", "error", "cannot use option attr on XMLName field"},
	{"XMLName", "a>b", "\"a>b\" \"\" 1 []", ""},
	{"XMLName", "a>", "\"a>\" \"\" 1 []", ""},
	{"XMLName", ">a", "\">a\" \"\" 1 []", ""},
	{"XMLName", ">", "\">\" \"\" 1 []", ""},
	{"XMLName", "a>b,attr", "error", "cannot use option attr on XMLName field"},
	{"XMLName", "a>b,omitempty", "\"a>b\" \"\" 129 []", ""},
	{"XMLName", "a>b,any", "error", "cannot use option any on XMLName field"},
	{"XMLName", "a,unknown", "\"a\" \"\" 1 []", ""},
	{"XMLName", "a,,", "\"a\" \"\" 1 []", ""},
	{"XMLName", ",", "\"\" \"\" 1 []", ""},
	{"XMLName", "foo", "\"foo\" \"\" 1 []", ""},
	{"XMLName", "bar", "\"bar\" \"\" 1 []", ""},
	{"XMLName", "urn:x foo", "\"foo\" \"urn:x\" 1 []", ""},
	{"XMLName", "urn:y bar", "\"bar\" \"urn:y\" 1 []", ""},
	{"XMLName", "a b c", "\"b c\" \"a\" 1 []", ""},
	{"XMLName", "a,attr,any", "error", "cannot use option any,attr on XMLName field"},
	{
		"XMLName",
		"a,cdata,chardata",
		"error",
		"invalid combination of options: \"a,cdata,chardata\"",
	},
	{"XMLName", "a>b>c,", "\"a>b>c\" \"\" 1 []", ""},
	{"XMLName", "-", "\"-\" \"\" 1 []", ""},
	{"XMLName", "-,", "\"-\" \"\" 1 []", ""},
	{"XMLName", "a,attr,omitempty", "error", "cannot use option attr on XMLName field"},
	{"XMLName", "x>foo", "\"x>foo\" \"\" 1 []", ""},
}

func TestParseXMLTagMatchesBothFormerParsers(t *testing.T) {
	t.Parallel()

	pkg, fields := xmlTagProbeFields(t)
	byName := make(map[string]*types.Var, len(fields))
	for _, field := range fields {
		byName[field.Name()] = field
	}
	if len(xmlTagCharacterization) != len(fields) * len(xmlTagProbeTags) {
		t.Fatalf(
			"characterization has %d rows, want %d",
			len(xmlTagCharacterization),
			len(fields) * len(xmlTagProbeTags),
		)
	}
	for _, row := range xmlTagCharacterization {
		field := byName[row.field]
		parsed, err := parseXMLTag(
			field.Name(),
			field.Type(),
			row.tag,
			unsupportedXMLTagLookup,
			nil,
		)
		unsupported := fmt.Sprintf(
			"%q %q %d %q",
			parsed.name,
			parsed.namespace,
			parsed.flags,
			parsed.parents,
		)
		if err != nil {
			unsupported = "error"
		}
		if unsupported != row.unsupported {
			t.Errorf(
				"%s %q with the unsupported-marshal lookup = %s, want %s",
				row.field,
				row.tag,
				unsupported,
				row.unsupported,
			)
		}
		_, err = parseXMLTag(
			field.Name(),
			field.Type(),
			row.tag,
			encodingXMLTagLookup,
			types.RelativeTo(pkg),
		)
		encoding := ""
		if err != nil {
			encoding = err.Error()
		}
		if encoding != row.encoding {
			t.Errorf(
				"%s %q with the encoding-tag-option lookup = %q, want %q",
				row.field,
				row.tag,
				encoding,
				row.encoding,
			)
		}
	}
}
