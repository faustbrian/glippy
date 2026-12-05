package rulecatalog_test

import (
	"context"
	"go/ast"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestDuplicateCutsetCharacterReportsStaticcheckPositives(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"bytes"
	bs "bytes"
	str "strings"
	"strings"
)

func fn(s string, dynamic string, data []byte) {
	_ = strings.TrimLeft(s, "")
	_ = strings.TrimLeft(s, "a")
	_ = strings.TrimLeft(s, "µ")
	_ = strings.TrimLeft(s, "abc")
	_ = strings.TrimLeft(s, "http://")
	_ = strings.Trim(s, "aa")
	_ = str.TrimRight(s, "µxµ")
	_ = strings.TrimRight(s, scheme)
	_ = strings.TrimRight(s, ("yy"))
	_ = strings.Trim(s, "\xffbb")
	_ = bytes.Trim(data, "cc")
	_ = bs.TrimLeft(data, "dd")
	_ = bytes.TrimRight(data, "ee")
	_ = bytes.Trim(data, "\xfe\xfe")
	_ = bytes.Trim(data, "\xfd\uFFFD")

	_ = strings.TrimPrefix(s, "http://")
	_ = strings.TrimSuffix(s, "ff")
	_ = strings.IndexAny(s, "gg")
	_ = strings.ContainsAny(s, "hh")
	_ = bytes.TrimPrefix(data, []byte("ii"))
	_ = strings.TrimFunc(s, nil)
	_ = strings.Trim(s, dynamic)
	_ = strings.Trim(s, "\xff\xfe")
	_ = strings.Trim(s, "\xff\xff")
	_ = bytes.Trim(data, "\xfc")
	_ = strings.Trim(s, "éé")
	local := "jj"
	_ = strings.Trim(s, local)
	trim := strings.Trim
	_ = trim(s, "kk")
	println(s)
}

type fake struct{}

func (fake) Trim(s, cutset string) string { return s }

func Trim(s, cutset string) string { return s }

const scheme = "http://"

func calls(f fake, s string) {
	_ = f.Trim(s, "ll")
	_ = Trim(s, "mm")
}
`
	result := runOnePedanticRule(t, "duplicate-cutset-character", input)
	assertRuleRanges(
		t,
		input,
		result,
		"duplicate-cutset-character",
		"duplicate-cutset-character",
		[]string{
			`"http://")`[:9],
			`"aa"`,
			`"µxµ"`,
			`scheme)`[:6],
			`("yy")`,
			`"\xffbb"`,
			`"cc"`,
			`"dd"`,
			`"ee"`,
			`"\xfe\xfe"`,
			`"\xfd\uFFFD"`,
		},
	)
	helps := []string{
		"strings.TrimLeft",
		"strings.Trim",
		"strings.TrimRight",
		"strings.TrimRight",
		"strings.TrimRight",
		"strings.Trim",
		"bytes.Trim",
		"bytes.TrimLeft",
		"bytes.TrimRight",
		"bytes.Trim",
		"bytes.Trim",
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message != "cutset contains duplicate characters" ||
			diagnostic.Help !=
				"the cutset of " +
					helps[index] +
					" is a set of characters; use TrimPrefix or TrimSuffix to remove an exact string, or list each character once" ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf(
				"duplicate-cutset-character diagnostic[%d] = %#v",
				index,
				diagnostic,
			)
		}
	}
}

func TestMapKeyConversionNotInlinedReportsStaticcheckPositives(t *testing.T) {
	t.Parallel()

	input := `package sample

import "fmt"

type byteish interface{ ~[]byte }

type Bytes []byte

type Name string

func tpfn[T ~string | []byte | int](t1 T) {
	var m map[string]int
	k := string(t1)
	_ = m[k]
}

func tpNested[T byteish | ~string](t2 T) {
	var m map[string]int
	k := string(t2)
	_ = m[k]
}

func tpMethods[T interface {
	fmt.Stringer
	[]byte
}](t3 T) {
	var m map[string]int
	k := string(t3)
	_ = m[k]
}

func tpTildeTilde[T interface {
	~[]byte | ~string
	~[]byte
}](t4 T) {
	var m map[string]int
	k := string(t4)
	_ = m[k]
}

func tpTildeNamed[T interface {
	~[]byte | ~string
	Bytes
}](t5 T) {
	var m map[string]int
	k := string(t5)
	_ = m[k]
}

func tpNamedTilde[T interface {
	Bytes | ~string
	~[]byte
}](t6 T) {
	var m map[string]int
	k := string(t6)
	_ = m[k]
}

func tpSameNamed[T interface {
	[]byte | ~string
	[]byte | int
}](t7 T) {
	var m map[string]int
	k := string(t7)
	_ = m[k]
}

func fn() {
	var m map[string]int
	var b, c []byte
	_ = m[string(c)]
	_ = m[string(c)]
	s1 := string(b)
	_ = m[s1]
	_ = m[s1]

	s2 := string(b)
	_ = m[s2]
	_ = m[s2]
	println(s2)
}

func more(b1, b2 []byte, b3 Bytes, b4 []uint8, b5 []byte, b6 []byte) {
	var m map[string]int
	k1 := string(b1)
	v, ok := m[k1]
	_, _ = v, ok
	k2 := string(b2)
	for range 3 {
		_ = m[k2]
	}
	k3 := string(b3)
	_ = m[k3]
	k4 := string(b4)
	_ = m[k4]
	k5 := (string(b5))
	_ = m[k5]
	func() {
		k6 := string(b6)
		_ = m[k6]
	}()
}

func tpComparable[T interface {
	comparable
	~string | []byte
}](n1 T) {
	var m map[string]int
	k := string(n1)
	_ = m[k]
}

func tpStringOnly[T ~string](n2 T) {
	var m map[string]int
	k := string(n2)
	_ = m[k]
}

func tpIntersection[T interface {
	~string | []byte
	~string
}](n3 T) {
	var m map[string]int
	k := string(n3)
	_ = m[k]
}

func near(n []byte, r []rune, s string) {
	var m map[string]int
	k1 := string(n)
	m[k1] = 1
	k2 := string(n)
	delete(m, k2)
	k3 := string(n)
	_ = m[(k3)]
	k4 := string(n)
	_ = k4
	k5 := string(n)
	m[k5]++
	k6 := string(n)
	func() { _ = m[k6] }()
	var k7 string
	if len(n) > 0 {
		k7 = string(n)
	}
	_ = m[k7]
	var mi map[any]int
	k8 := string(n)
	_ = mi[k8]
	k9 := string(n)
	_ = k9[0]
	k10 := string(r)
	_ = m[k10]
	var mn map[Name]int
	k11 := Name(n)
	_ = mn[k11]
	k12 := string(n)
	_ = m[k12]
	_ = k12 == s
	_ = m[string(n)]
	k13 := []byte(s)
	_ = k13
	k14 := string(rune(len(s)))
	_ = m[k14]
}

func tpRunes[T interface {
	~[]rune | ~string
	~[]rune
}](n5 T) {
	var m map[string]int
	k := string(n5)
	_ = m[k]
}

func tpDistinctNames[T interface {
	[]byte | string
	Bytes | string
}](n6 T) {
	var m map[string]int
	k := string(n6)
	_ = m[k]
}

func tpPlainRunes[T interface{ []rune }](n7 T) {
	var m map[string]int
	k := string(n7)
	_ = m[k]
}

func tpPlain[T interface{ string }](n4 T) {
	var m map[string]int
	k := string(n4)
	_ = m[k]
}
`
	result := runOnePedanticRule(t, "map-key-conversion-not-inlined", input)
	assertRuleRanges(
		t,
		input,
		result,
		"map-key-conversion-not-inlined",
		"map-key-conversion-not-inlined",
		[]string{
			"string(t1)",
			"string(t2)",
			"string(t3)",
			"string(t4)",
			"string(t5)",
			"string(t6)",
			"string(t7)",
			"string(b)",
			"string(b1)",
			"string(b2)",
			"string(b3)",
			"string(b4)",
			"string(b5)",
			"string(b6)",
		},
	)
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message !=
			"m[string(key)] would be more efficient than k := string(key); m[k]" ||
			diagnostic.Help !=
				"write the conversion in each map index so the compiler can skip the copy" ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf(
				"map-key-conversion-not-inlined diagnostic[%d] = %#v",
				index,
				diagnostic,
			)
		}
	}
}

func TestStaticcheckCutsetAndMapIndexRulesMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range
		[]struct {
			id string
			preset rules.Preset
			requirement rules.Requirement
			interests []rules.NodeKind
			categories []rules.Category
		}{
			{
				id: "duplicate-cutset-character",
				preset: rules.PresetSuspicious,
				requirement: rules.RequireTypes,
				interests: []rules.NodeKind{rules.NodeCallExpr},
				categories: []rules.Category{
					rules.CategoryCorrectness,
					rules.CategorySuspicious,
				},
			},
			{
				id: "map-key-conversion-not-inlined",
				preset: rules.PresetPerformance,
				requirement: rules.RequireSSA,
				categories: []rules.Category{rules.CategoryPerformance},
			},
		} {
		older, err := registry.ResolveOptions(
			rules.ResolveOptions{
				Presets: []rules.Preset{},
				Overrides: map[string]rules.Severity{want.id: rules.SeverityWarn},
				SourceGoVersion: "go1.24",
			},
		)
		if err != nil || len(older) != 0 {
			t.Fatalf("go1.24 %s selection = %#v, %v", want.id, older, err)
		}
		metadata, found := registry.Metadata(want.id)
		if !found ||
			metadata.DefaultSeverity != rules.SeverityWarn ||
			!reflect.DeepEqual(metadata.Presets, []rules.Preset{want.preset}) ||
			metadata.MinimumGoVersion != "1.25" ||
			metadata.Requirement != want.requirement ||
			!reflect.DeepEqual(metadata.NodeInterests, want.interests) ||
			!reflect.DeepEqual(metadata.Categories, want.categories) ||
			metadata.RunOnGenerated ||
			metadata.RunDespiteTypeErrors ||
			len(metadata.Fixes) != 0 ||
			!strings.Contains(metadata.Documentation, "Staticcheck's SA") {
			t.Fatalf("%s metadata = %#v, found = %v", want.id, metadata, found)
		}
	}
	rule := rules.NewMapKeyConversionNotInlinedRule()
	debugRule, ok := rule.(rules.SSADebugRule)
	if !ok {
		t.Fatalf("map-key-conversion-not-inlined does not request SSA debug mappings")
	}
	debugRule.RequiresSSADebug()
}

func TestStaticcheckCutsetAndMapIndexRulesHonorSuppressionsGeneratedFilesAndTypeErrors(
	t *testing.T,
) {
	t.Parallel()

	ruleIDs := []string{"duplicate-cutset-character", "map-key-conversion-not-inlined"}
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/sacutset\n\ngo 1.25.0\n")
	body := `
import "strings"

func calls(s string, b []byte, m map[string]int) {
	_ = strings.Trim(s, "aa")
	k := string(b)
	_ = m[k]
}
`
	suppressed := strings.
		NewReplacer(
			"\n\t_ = strings.Trim",
			"\n\t//glippy:ignore duplicate-cutset-character -- fixture\n\t_ = strings.Trim",
			"\n\tk := string(b)",
			"\n\t//glippy:ignore map-key-conversion-not-inlined -- fixture\n\tk := string(b)",
		).
		Replace("package sample\n" + body)
	writeFixture(t, filepath.Join(root, "suppressed.go"), suppressed)
	writeFixture(
		t,
		filepath.Join(root, "generated", "generated.go"),
		"// Code generated by fixture. DO NOT EDIT.\npackage generated\n" + body,
	)
	writeFixture(
		t,
		filepath.Join(root, "invalid", "invalid.go"),
		"package invalid\n" +
			strings.Replace(
				body,
				"m map[string]int) {",
				"m map[string]int) {\n\tvar broken string = 1\n\t_ = broken",
				1,
			),
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	overrides := make(map[string]rules.Severity, len(ruleIDs))
	for _, ruleID := range ruleIDs {
		overrides[ruleID] = rules.SeverityError
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: overrides,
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
	if len(result.Files) != 3 || len(result.LoadDiagnostics) == 0 {
		t.Fatalf("policy result = %#v", result)
	}
	for _, file := range result.Files {
		switch filepath.Base(file.Path) {
		case "suppressed.go":
			if len(file.Diagnostics) != 0 || len(file.Suppressed) != len(ruleIDs) {
				t.Fatalf("suppressed result = %#v", file)
			}
			for _, suppression := range file.Suppressed {
				if suppression.Diagnostic.Severity != rules.SeverityError {
					t.Fatalf("suppressed severity = %#v", suppression)
				}
			}
		case "generated.go", "invalid.go":
			if len(file.Diagnostics) != 0 || len(file.Suppressed) != 0 {
				t.Fatalf("excluded result = %#v", file)
			}
		default:
			t.Fatalf("unexpected policy file %q", file.Path)
		}
	}
}

func TestStaticcheckCutsetAndMapIndexRulesRejectIncompleteInput(t *testing.T) {
	t.Parallel()

	typesRule := rules.NewDuplicateCutsetCharacterRule().(rules.TypesRule)
	if findings, err := typesRule.RunTypes(nil, &ast.CallExpr{});
		err == nil || findings != nil {
		t.Fatalf("duplicate-cutset-character RunTypes(nil, call) = %#v, %v", findings, err)
	}
	ssaRule := rules.NewMapKeyConversionNotInlinedRule().(rules.SSARule)
	if findings, err := ssaRule.RunSSA(nil); err == nil || findings != nil {
		t.Fatalf("map-key-conversion-not-inlined RunSSA(nil) = %#v, %v", findings, err)
	}
}

func TestDuplicateCutsetCharacterBesideOtherCutsetRules(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/overlap\n\ngo 1.25.0\n")
	writeFixture(
		t,
		filepath.Join(root, "sample.go"),
		"package sample\n\nimport \"strings\"\n\nfunc trim(v string) string {\n\tif strings.HasSuffix(v, \"ss\") {\n\t\tv = strings.TrimRight(v, \"ss\")\n\t}\n\treturn strings.Trim(v, \"\\xffaa\")\n}\n",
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
				"duplicate-cutset-character": rules.SeverityWarn,
				"invalid-utf8-cutset": rules.SeverityWarn,
				"exact-suffix-as-cutset": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil || len(result.Files) != 1 {
		t.Fatalf("overlap result = %#v, %v", result, err)
	}
	got := make([]string, 0)
	for _, diagnostic := range result.Files[0].Diagnostics {
		got = append(got, diagnostic.RuleID)
	}
	want := []string{
		"exact-suffix-as-cutset",
		"duplicate-cutset-character",
		"duplicate-cutset-character",
		"invalid-utf8-cutset",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("overlap diagnostics = %#v", result.Files[0].Diagnostics)
	}
}
