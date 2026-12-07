package rulecatalog_test

import (
	"go/ast"
	"reflect"
	"slices"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

const goFlagsModule = "module example.com/annotated\n\ngo 1.25.0\n\nrequire github.com/jessevdk/go-flags v0.0.0\n\nreplace github.com/jessevdk/go-flags => ./flags\n"

// staticcheckStructTagsFixture is Staticcheck's SA5008 CheckStructTags
// fixture. Its unexported-field and syntax cases belong to
// invalid-struct-tag, which is why none appear here.
const staticcheckStructTagsFixture = "package pkg\n\nimport (\n\t\"encoding/xml\"\n\n\t_ \"github.com/jessevdk/go-flags\"\n)\n\ntype T1 struct {\n" +
	"\tB  int                    `foo:\"\" foo:\"\"` //@ diag(`duplicate struct tag`)\n" +
	"\tC  int                    `foo:\"\" bar:\"\"`\n" +
	"\tD  int                    `json:\"-\"`\n" +
	"\tE  int                    `json:\"\\\\\"`                   //@ diag(\"malformed `json` tag\")\n" +
	"\tF  int                    `json:\",omitempty,omitempty\"` //@ diag(\"duplicate appearance of `omitempty` tag option\")\n" +
	"\tG  int                    `json:\",omitempty,string\"`\n" +
	"\tH  int                    `json:\",string,omitempty,string\"` //@ diag(\"duplicate appearance of `string` tag option\")\n" +
	"\tI  int                    `json:\",foreign\"`                 //@ diag(\"invalid appearance of unknown `foreign` tag option\")\n" +
	"\tJ  int                    `json:\",string\"`\n" +
	"\tK  *int                   `json:\",string\"`\n" +
	"\tL  **int                  `json:\",string\"` //@ diag(\"invalid appearance of `string` tag option\")\n" +
	"\tM  complex128             `json:\",string\"` //@ diag(\"invalid appearance of `string` tag option\")\n" +
	"\tN  int                    `json:\"some-name\"`\n" +
	"\tO  int                    `json:\"some-name,omitzero,omitempty,format:'something,with,commas'\"`\n" +
	"\tP  string                 `json:\"-,omitempty\"` //@ diag(`should encoding/json ignore this field or name it`)\n" +
	"\tQ  string                 `json:\"'-',omitempty\"`\n" +
	"\tR  map[string]interface{} `json:\"unknown\"`\n" +
	"\tS  map[string]interface{} `json:\"inline\"`\n" +
	"\tT2 `json:\",omitzero\"`\n" +
	"\tT3 `json:\"bar,omitzero\"`\n" +
	"}\n\ntype T2 struct {\n" +
	"\tA int `xml:\",attr\"`\n" +
	"\tB int `xml:\",chardata\"`\n" +
	"\tC int `xml:\",cdata\"`\n" +
	"\tD int `xml:\",innerxml\"`\n" +
	"\tE int `xml:\",comment\"`\n" +
	"\tF int `xml:\",omitempty\"`\n" +
	"\tG int `xml:\",any\"`\n" +
	"\tH int `xml:\",unknown\"` //@ diag(`unknown option`)\n" +
	"\tI int `xml:\",any,any\"` //@ diag(`duplicate option`)\n" +
	"\tJ int `xml:\"a>b>c,\"`\n" +
	"}\n\ntype T3 struct {\n" +
	"\tA int `json:\",omitempty\" xml:\",attr\"`\n" +
	"\tB int `json:\",foreign\" xml:\",attr\"` //@ diag(\"invalid appearance of unknown `foreign` tag option\")\n" +
	"}\n\ntype T4 struct {\n" +
	"\tA int   `choice:\"foo\" choice:\"bar\"`\n" +
	"\tB []int `optional-value:\"foo\" optional-value:\"bar\"`\n" +
	"\tC []int `default:\"foo\" default:\"bar\"`\n" +
	"\tD int   `json:\"foo\" json:\"bar\"` //@ diag(`duplicate struct tag`)\n" +
	"}\n\nfunc xmlTags() {\n\ttype T1 struct {\n" +
	"\t\tA       int      `xml:\",attr,innerxml\"` //@ diag(`invalid combination of options: \",attr,innerxml\"`)\n" +
	"\t\tXMLName xml.Name `xml:\"ns \"`            //@ diag(`namespace without name: \"ns \"`)\n" +
	"\t\tB       int      `xml:\"a>\"`             //@ diag(`trailing '>'`)\n" +
	"\t\tC       int      `xml:\"a>b,attr\"`       //@ diag(`a>b chain not valid with attr flag`)\n" +
	"\t}\n\ttype T6 struct {\n" +
	"\t\tXMLName xml.Name `xml:\"foo\"`\n" +
	"\t}\n\ttype T5 struct {\n" +
	"\t\tF T6 `xml:\"f\"` //@ diag(`name \"f\" conflicts with name \"foo\" in example.com/CheckStructTags.T6.XMLName`)\n" +
	"\t}\n\t_, _ = T1{}, T5{}\n}\n"

// staticcheckStructTags2Fixture is Staticcheck's CheckStructTags2 fixture:
// without the go-flags import, repeated go-flags keys are reported too.
const staticcheckStructTags2Fixture = "package pkg\n\ntype T5 struct {\n" +
	"\tA int   `choice:\"foo\" choice:\"bar\"`                 //@ diag(`duplicate struct tag`)\n" +
	"\tB []int `optional-value:\"foo\" optional-value:\"bar\"` //@ diag(`duplicate struct tag`)\n" +
	"\tC []int `default:\"foo\" default:\"bar\"`               //@ diag(`duplicate struct tag`)\n" +
	"}\n"

// staticcheckStructTagsGenericFixture is Staticcheck's generics fixture for
// the string option, followed by further shapes checked against
// Staticcheck v0.8.2.
const staticcheckStructTagsGenericFixture = "package pkg\n\n" +
	"type S1[T any] struct {\n\tF T `json:\",string\"` //@ diag(\"invalid appearance of `string` tag option\")\n}\n\n" +
	"type S2[T int | string] struct {\n\tF T `json:\",string\"`\n}\n\n" +
	"type S3[T int | complex128] struct {\n\tF T `json:\",string\"` //@ diag(\"invalid appearance of `string` tag option\")\n}\n\n" +
	"type S4[T int | string] struct {\n\tF *T `json:\",string\"`\n}\n\n" +
	"type S5[T ~int | ~string, PT ~int | ~string | ~*T] struct {\n\tF PT `json:\",string\"`\n}\n\n" +
	"type S6[T int | complex128] struct {\n\tF *T `json:\",string\"` //@ diag(\"invalid appearance of `string` tag option\")\n}\n\n" +
	"type S7[T int | complex128, PT *T] struct {\n\tF PT `json:\",string\"` //@ diag(\"invalid appearance of `string` tag option\")\n}\n\n" +
	"type S8[T int, PT *T | complex128] struct {\n\tF PT `json:\",string\"` //@ diag(\"invalid appearance of `string` tag option\")\n}\n\n" +
	"type S9[T int | *bool, PT *T | float64, PPT *PT | string] struct {\n\tF PPT `json:\",string\"` //@ diag(\"invalid appearance of `string` tag option\")\n}\n\n" +
	"type S10[T1 *T2, T2 *T1] struct {\n\tF T1 `json:\",string\"` //@ diag(\"invalid appearance of `string` tag option\")\n}\n\n" +
	"type S11[E ~int | ~complex128, T ~*E] struct {\n\tF T `json:\",string\"` //@ diag(\"invalid appearance of `string` tag option\")\n}\n\n" +
	"type Bool interface{ ~bool }\n\n" +
	"type S12[T Bool] struct {\n\tF T `json:\",string\"`\n}\n\n" +
	"type Stringer interface{ String() string }\n\n" +
	"type S13[T Stringer] struct {\n\tF T `json:\",string\"` //@ diag(\"invalid appearance of `string` tag option\")\n}\n\n" +
	"type S14[T any, PT *T] struct {\n\tF PT `json:\",string\"`\n}\n\n" +
	"type Number interface{ ~int | ~int64 | ~float64 | ~complex128 }\n\n" +
	"type Real interface {\n\tNumber\n\t~int | ~float64\n}\n\n" +
	"type S15[T Real] struct {\n\tF T `json:\",string\"`\n}\n\n" +
	"type MyInt int\n\n" +
	"type A1 interface {\n\t~int\n\tMyInt\n}\n\n" +
	"type A2 interface {\n\tMyInt\n\t~int\n}\n\n" +
	"type A3 interface {\n\tint | complex128\n\tint\n}\n\n" +
	"type A4 interface {\n\tint\n\t~string\n}\n\n" +
	"type S16[T A1, U A2, V A3] struct {\n\tF T `json:\",string\"`\n\tG U `json:\",string\"`\n\tH V `json:\",string\"`\n}\n\n" +
	"type Signed interface{ ~int | ~int8 | ~int16 | ~int32 | ~int64 }\n\n" +
	"type Unsigned interface{ ~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64 | ~uintptr }\n\n" +
	"type Integer interface{ Signed | Unsigned }\n\n" +
	"type Ordered interface{ Integer | ~float64 | ~string }\n\n" +
	"type ID interface {\n\tInteger\n\t~int64\n}\n\n" +
	"type S19[T Ordered, U ID] struct {\n\tF T `json:\",string\"`\n\tG U `json:\",string\"`\n\tH *T `json:\",string\"`\n}\n\n" +
	"type S20 struct {\n\tF *any `json:\",string\"` //@ diag(\"invalid appearance of `string` tag option\")\n\tG *error `json:\",string\"` //@ diag(\"invalid appearance of `string` tag option\")\n\tH any `json:\",string\"` //@ diag(\"invalid appearance of `string` tag option\")\n}\n\n" +
	"type A5 interface {\n\tStringer\n\t~int\n}\n\n" +
	"type S18[T A5] struct {\n\tF T `json:\",string\"`\n}\n\n" +
	"type S17[T A4] struct {\n\tF T `json:\",string\"` //@ diag(\"invalid appearance of `string` tag option\")\n}\n"

// encodingTagShapesFixture holds json and xml shapes beyond Staticcheck's
// fixture, each checked against Staticcheck v0.8.2.
const encodingTagShapesFixture = "package pkg\n\nimport \"encoding/xml\"\n\ntype Shapes struct {\n" +
	"\tA int    `json:\"a,omitEmpty\"`                //@ diag\n" +
	"\tB int    `json:\"b,'omitempty'\"`              //@ diag\n" +
	"\tC int    `json:\"c,format:x,omitempty\"`       //@ diag\n" +
	"\tD int    `json:\"d,case\"`                     //@ diag\n" +
	"\tE int    `json:\"e,case:ignore\"`\n" +
	"\tF int    `json:\"f,case:'strict'\"`            //@ diag\n" +
	"\tG int    `json:\"g,case:loose\"`               //@ diag\n" +
	"\tH int    `json:\"h,case:9\"`                   //@ diag\n" +
	"\tI int    `json:\"i,format\"`                   //@ diag\n" +
	"\tJ int    `json:\"j,format:9\"`                 //@ diag\n" +
	"\tK int    `json:\"k,inline,unknown\"`           //@ diag\n" +
	"\tL int    `json:\"l,\"`                         //@ diag\n" +
	"\tM int    `json:\"'m\"`                         //@ diag\n" +
	"\tN int    `json:\"n,'a\\\\'b'\"`                  //@ diag\n" +
	"\tO int    `json:\"o,'\\\\x'\"`                    //@ diag\n" +
	"\tP int    `json:\"'p'x\"`                       //@ diag\n" +
	"\tQ int    `json:\"\\xff\"`                       //@ diag\n" +
	"\tR int    `json:\"r,embed\"`\n" +
	"\tS bool   `json:\"s,string\"`\n" +
	"\tT string `json:\"t,'\\\"q\\\"'\"`                //@ diag\n" +
	"\tU int    `json:\"u,9\"`                       //@ diag\n" +
	"\tV int    `json:\"v,'case':ignore\"`            //@ diag\n" +
	"\tW int    `json:\"\"`\n" +
	"\tx int    `json:\"x,foreign\"`\n" +
	"\tY int    `json:\"y,'a-b'\"`                   //@ diag\n" +
	"\tZ int    `bad syntax`\n" +
	"\tZA int   `json:\"\\q\"`\n" +
	"\tZB int   `json:\"abc`\n" +
	"\tZC int   `json:\"c,case:\"`                  //@ diag\n" +
	"}\n\ntype XMLShapes struct {\n" +
	"\tXMLName xml.Name `xml:\"root,attr\"`           //@ diag\n" +
	"\tA       int      `xml:\"a,chardata\"`          //@ diag\n" +
	"\tB       int      `xml:\",chardata,omitempty\"` //@ diag\n" +
	"\tC       int      `xml:\"ns c,attr\"`\n" +
	"\tD       *Inner   `xml:\"other\"`               //@ diag\n" +
	"\tE       *Inner   `xml:\"inner\"`\n" +
	"\tF       Loop     `xml:\"loop\"`\n" +
	"\tG       Bad      `xml:\"bad\"`\n" +
	"\tH       int      `xml:\",any,attr\"`\n" +
	"\tI       []string `xml:\"i\"`\n" +
	"\tJ       Plain    `xml:\"j\"`\n" +
	"\tK       BadTag   `xml:\"k\"`\n" +
	"\tL       Inner    `xml:\"-\"`\n" +
	"\tname    string   `xml:\"n,chardata\"`\n" +
	"\tInner            `xml:\"doc\"`\n" +
	"\t*Plain           `xml:\"d2\"`\n" +
	"\tName2            `xml:\"x,attr,innerxml\"` //@ diag\n" +
	"\tM       int      `xml:\"http://x,y m,attr\"`\n" +
	"\tN       int      \"json:\\\"n,omitEmpty\\\"\"          //@ diag\n" +
	"\tO       int      `json:\"-,\"`\n" +
	"}\n\ntype Inner struct {\n\tOther   int\n\tXMLName xml.Name `xml:\"inner\"`\n}\n\n" +
	"type Plain struct{ A int }\n\n" +
	"type Name2 int\n\n" +
	"type BadTag struct {\n\tXMLName xml.Name `xml:\"\\q\"`\n}\n\n" +
	"type Loop *Loop\n\n" +
	"type Bad struct {\n\tXMLName xml.Name `xml:\",chardata\"` //@ diag\n}\n"

func TestEncodingTagOptionMatchesStaticcheckFixture(t *testing.T) {
	t.Parallel()

	got, want, messages := runAnnotatedRule(
		t,
		"encoding-tag-option",
		map[string]string{
			"go.mod": goFlagsModule,
			"flags/go.mod": "module github.com/jessevdk/go-flags\n\ngo 1.25.0\n",
			"flags/flags.go": "package flags\n",
			"tags.go": staticcheckStructTagsFixture,
			"generics.go": staticcheckStructTagsGenericFixture,
		},
	)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("encoding-tag-option lines = %v, want %v", got, want)
	}
	for key, message := range
		map[string]string{
			"tags.go:14": "duplicate appearance of `omitempty` tag option | `json:\",omitempty,omitempty\"`",
			"tags.go:17": "invalid appearance of unknown `foreign` tag option | `json:\",foreign\"`",
			"tags.go:24": "should encoding/json ignore this field or name it \"-\"? Either use `json:\"-\"` to ignore the field or use `json:\"'-',omitempty\"` to specify \"-\" as the name | `json:\"-,omitempty\"`",
			"tags.go:40": "invalid XML tag: unknown option \"unknown\" | `xml:\",unknown\"`",
			"tags.go:41": "invalid XML tag: duplicate option \"any\" | `xml:\",any,any\"`",
			"tags.go:59": "invalid XML tag: invalid combination of options: \",attr,innerxml\" | `xml:\",attr,innerxml\"`",
			"tags.go:68": "invalid XML tag: name \"f\" conflicts with name \"foo\" in T6.XMLName | `xml:\"f\"`",
		} {
		if messages[key] != message {
			t.Fatalf(
				"encoding-tag-option %s = %q, want %q",
				key,
				messages[key],
				message,
			)
		}
	}
}

func TestEncodingTagOptionReportsGoFlagsKeysWithoutTheImport(t *testing.T) {
	t.Parallel()

	got, want, _ := runAnnotatedRule(
		t,
		"encoding-tag-option",
		map[string]string{"tags.go": staticcheckStructTags2Fixture},
	)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("encoding-tag-option lines = %v, want %v", got, want)
	}
}

func TestEncodingTagOptionReportsFurtherShapes(t *testing.T) {
	t.Parallel()

	got, want, messages := runAnnotatedRule(
		t,
		"encoding-tag-option",
		map[string]string{"shapes.go": encodingTagShapesFixture},
	)
	// A tag with several problems gets one finding per problem, as in
	// Staticcheck, so compare the lines that report at all.
	if got = slices.Compact(got); !reflect.DeepEqual(got, want) {
		t.Fatalf("encoding-tag-option lines = %v, want %v\n%v", got, want, messages)
	}
	for key, message := range
		map[string]string{
			"shapes.go:6": "invalid appearance of `omitEmpty` tag option; specify `omitempty` instead | `json:\"a,omitEmpty\"`",
			"shapes.go:7": "unnecessarily quoted appearance of `'omitempty'` tag option; specify `omitempty` instead | `json:\"b,'omitempty'\"`",
			"shapes.go:8": "`format` tag option was not specified last | `json:\"c,format:x,omitempty\"`",
			"shapes.go:16": "field cannot have both `inline` and `unknown` specified | `json:\"k,inline,unknown\"`",
			"shapes.go:17": "malformed `json` tag: invalid trailing ',' character | `json:\"l,\"`",
			"shapes.go:38": "invalid XML tag: cannot use option attr on XMLName field | `xml:\"root,attr\"`",
			"shapes.go:39": "invalid XML tag: cannot specify name together with option ,chardata | `xml:\"a,chardata\"`",
			"shapes.go:40": "invalid XML tag: can only use omitempty on elements and attributes | `xml:\",chardata,omitempty\"`",
			"shapes.go:42": "invalid XML tag: name \"other\" conflicts with name \"inner\" in *Inner.XMLName | `xml:\"other\"`",
		} {
		if messages[key] != message {
			t.Fatalf(
				"encoding-tag-option %s = %q, want %q",
				key,
				messages[key],
				message,
			)
		}
	}
}

func TestEncodingTagOptionRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewEncodingTagOptionRule().(rules.TypesRule)
	if _, err := rule.RunTypes(nil, &ast.StructType{}); err == nil {
		t.Fatal("encoding-tag-option accepted a missing context")
	}
}
