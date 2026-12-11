package rulecatalog_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

const structFieldPaddingSource = `package sample

import "structs"

type element struct {
	active bool
	id     int64
	seen   bool
	count  int64
}

type mapValue struct {
	ok   bool
	when int64
	done bool
}

type mapKey struct {
	a byte
	b int64
	c byte
}

type looped struct {
	a bool
	b *int
	c bool
}

type newed struct {
	a bool
	b float64
	c bool
}

type arrayed struct {
	_ byte
	b int64
	c byte
}

type tail struct {
	a int64
	b int64
	_ [0]func()
}

type embeds struct {
	ok bool
	element
	done bool
}

type pointers[T any] struct {
	a bool
	p *T
	c bool
}

type counted struct {
	a bool
	b int64
	c bool
}

type packed struct {
	id    int64
	count int64
	a, b  bool
}

type small struct {
	a bool
	b int32
	c bool
}

type unused struct {
	a bool
	b int64
	c bool
}

type referenced struct {
	a bool
	b int64
	c bool
}

type stacked struct {
	a bool
	b int64
	c bool
}

type host struct {
	_ structs.HostLayout
	a bool
	b int64
	c bool
}

type generic[T any] struct {
	a bool
	b T
	c bool
}

type alias = struct {
	a bool
	b int64
	c bool
}

type wrapped element

type instance generic[int64]

var (
	elements   []element
	values     map[string]mapValue
	keys       map[mapKey]int
	arrays     [4]arrayed
	tails      []tail
	instances  []pointers[int]
	packs      []packed
	smalls     []small
	references []*referenced
	hosts      []host
	generics   []generic[int]
	aliases    []alias
	wrappeds   []wrapped
	instanced  []instance
)

func grid[E any]() [][]E { return nil }

var nested = grid[embeds]()

type funcLooped struct {
	a bool
	b int64
	c bool
}

func build(count int) {
	for item := range func(yield func(int) bool) {
		for range 2 {
			_ = &funcLooped{}
		}
	} {
		_ = item
	}
	for range count {
		_ = &looped{}
		_ = new(newed)
		_ = stacked{}
	}
	for index := 0; index < count; index++ {
		_ = &counted{}
	}
	_ = unused{}
}

func local() {
	type inner struct {
		a bool
		b int64
		c bool
	}
	_ = []inner{}
}
`

func TestStructFieldPaddingReportsStructsStoredManyAtATime(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "struct-field-padding", structFieldPaddingSource)
	want := []struct {
		name string
		message string
		help string
	}{
		{
			"element",
			"struct element is 32 bytes, but ordering its fields by alignment makes it 24",
			"id, count, active, seen",
		},
		{
			"mapValue",
			"struct mapValue is 24 bytes, but ordering its fields by alignment makes it 16",
			"when, ok, done",
		},
		{
			"mapKey",
			"struct mapKey is 24 bytes, but ordering its fields by alignment makes it 16",
			"b, a, c",
		},
		{
			"looped",
			"struct looped is 24 bytes, but ordering its fields by alignment makes it 16",
			"b, a, c",
		},
		{
			"newed",
			"struct newed is 24 bytes, but ordering its fields by alignment makes it 16",
			"b, a, c",
		},
		{
			"arrayed",
			"struct arrayed is 24 bytes, but ordering its fields by alignment makes it 16",
			"b, _ byte, c",
		},
		{
			"tail",
			"struct tail is 24 bytes, but ordering its fields by alignment makes it 16",
			"_ [0]func(), a, b",
		},
		{
			"embeds",
			"struct embeds is 48 bytes, but ordering its fields by alignment makes it 40",
			"element, ok, done",
		},
		{
			"pointers",
			"struct pointers is 24 bytes, but ordering its fields by alignment makes it 16",
			"p, a, c",
		},
		{
			"counted",
			"struct counted is 24 bytes, but ordering its fields by alignment makes it 16",
			"b, a, c",
		},
		{
			"funcLooped",
			"struct funcLooped is 24 bytes, but ordering its fields by alignment makes it 16",
			"b, a, c",
		},
		{
			"inner",
			"struct inner is 24 bytes, but ordering its fields by alignment makes it 16",
			"b, a, c",
		},
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("struct-field-padding result = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
		declaration := "type " + want[index].name + " struct"
		if want[index].name == "pointers" {
			declaration = "type pointers[T any] struct"
		}
		start := strings.Index(structFieldPaddingSource, declaration) + len("type ")
		if diagnostic.RuleID != "struct-field-padding" ||
			diagnostic.MessageKey != "struct-field-padding" ||
			diagnostic.Message != want[index].message ||
			diagnostic.Help != "order the fields as " + want[index].help ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(want[index].name) {
			t.Fatalf("struct-field-padding diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestStructFieldPaddingOptions(t *testing.T) {
	t.Parallel()

	files := map[string]string{"sample.go": structFieldPaddingSource}
	everything := runRuleWithOptions(
		t,
		"struct-field-padding",
		files,
		map[string]rules.OptionValue{
			"all-structs": rules.BooleanOption(true),
			"minimum-saving": rules.IntegerOption(4),
		},
	)
	var names []string
	for _, diagnostic := range everything.Files[0].Diagnostics {
		names = append(names, strings.Fields(diagnostic.Message)[1])
	}
	if strings.Join(names, " ") !=
		"element mapValue mapKey looped newed arrayed tail embeds pointers counted small unused referenced stacked funcLooped inner" {
		t.Fatalf("struct-field-padding all-structs = %v", names)
	}
	strict := runRuleWithOptions(
		t,
		"struct-field-padding",
		files,
		map[string]rules.OptionValue{"minimum-saving": rules.IntegerOption(9)},
	)
	if len(strict.Files[0].Diagnostics) != 0 {
		t.Fatalf("struct-field-padding minimum-saving = %#v", strict.Files[0].Diagnostics)
	}
}

func TestStructFieldPaddingSkipsTestFiles(t *testing.T) {
	t.Parallel()

	result := runRuleWithOptions(
		t,
		"struct-field-padding",
		map[string]string{
			"sample.go": "package sample\n",
			"sample_test.go": "package sample\n\ntype padded struct {\n\ta bool\n\tb int64\n\tc bool\n}\n\nvar many []padded\n",
		},
		nil,
	)
	if len(result.Files) == 0 {
		t.Fatal("struct-field-padding test files were not loaded")
	}
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("struct-field-padding test file result = %#v", file.Diagnostics)
		}
	}
}

func TestStructFieldPaddingHonorsSuppressionsGeneratedFilesAndTypeErrors(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/padding\n\ngo 1.25.0\n")
	padded := "struct {\n\ta bool\n\tb int64\n\tc bool\n}\n"
	writeFixture(
		t,
		filepath.Join(root, "suppressed.go"),
		"package sample\n\n//glippy:ignore struct-field-padding -- matches the wire order\n" +
			"type suppressed " +
			padded +
			"\nvar all []suppressed\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "generated.go"),
		"// Code generated by fixture. DO NOT EDIT.\npackage sample\n\ntype generated " +
			padded +
			"\nvar many []generated\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "invalid", "invalid.go"),
		"package invalid\n\ntype invalid " +
			padded +
			"\nvar many []invalid\n\nvar broken string = 1\n",
	)
	result := runOneRulePackages(t, root, "struct-field-padding")
	requirePolicyFiles(t, "struct-field-padding", result)
}

func TestStructFieldPaddingRequiresPackageTypes(t *testing.T) {
	t.Parallel()

	rule := rules.NewStructFieldPaddingRule().(rules.PackageRule)
	if findings, err := rule.RunPackage(nil); err == nil || findings != nil {
		t.Fatalf("RunPackage(nil) = %#v, %v", findings, err)
	}
}
