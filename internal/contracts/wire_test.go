package contracts

import (
	"fmt"
	"go/types"
	"slices"
	"strings"
	"testing"
)

func TestParseFilesBuildsCanonicalWireTypes(t *testing.T) {
	t.Parallel()

	input := `version = 1

[[wire-types]]
symbol = "example.com/api.Order"
fields = [
  { field = "Total", key = "db", name = "total", type = "int64" },
  { field = "ID", key = "json", name = "id", options = ["string", "omitempty"], type = "int64" },
  { field = "Total", key = "json", name = "total", type = "int64" },
]

[[wire-types]]
symbol = "example.com/api.Empty"
fields = []
`
	set, err := ParseFiles([]File{{Path: "wire.toml", Bytes: []byte(input)}})
	if err != nil {
		t.Fatal(err)
	}
	wireTypes := set.WireTypes()
	if len(wireTypes) != 2 ||
		wireTypes[0].Symbol != "example.com/api.Empty" ||
		wireTypes[1].Symbol != "example.com/api.Order" {
		t.Fatalf("WireTypes() = %#v", wireTypes)
	}
	order := wireTypes[1].Fields
	if len(order) != 3 ||
		order[0].Field != "ID" ||
		!slices.Equal(order[0].Options, []string{"omitempty", "string"}) ||
		order[1].Key != "json" ||
		order[2].Key != "db" {
		t.Fatalf("Order fields = %#v", order)
	}
	order[0].Options[0] = "mutated"
	if set.WireTypes()[1].Fields[0].Options[0] != "omitempty" {
		t.Fatal("WireTypes() returned shared options")
	}
	plain, err := ParseFiles([]File{{Path: "plain.toml", Bytes: []byte("version = 1\n")}})
	if err != nil {
		t.Fatal(err)
	}
	if string(plain.CanonicalBytes()) != string(canonicalFunctions(nil)) {
		t.Fatal("a snapshot without wire types changed its canonical identity")
	}
	if string(set.CanonicalBytes()) == string(plain.CanonicalBytes()) {
		t.Fatal("wire types do not contribute to the canonical identity")
	}
}

func TestParseFilesRejectsInvalidWireTypes(t *testing.T) {
	t.Parallel()

	valid, err := ParseFiles(
		[]File{
			{
				Path: "wire.toml",
				Bytes: []byte(
					"version = 1\n\n[[wire-types]]\nsymbol = \"example.com/api.Order\"\n" +
						"fields = [{ field = \"base.ID\", key = \"json\", name = \"id\", type = \"int\" }]\n",
				),
			},
		},
	)
	if err != nil || valid.WireTypes()[0].Fields[0].Field != "base.ID" {
		t.Fatalf("ParseFiles(promoted path) = %#v, %v", valid.WireTypes(), err)
	}
	field := func(value string) string {
		return "version = 1\n\n[[wire-types]]\nsymbol = \"example.com/api.Order\"\nfields = [" +
			value +
			"]\n"
	}
	tooMany := make([]string, MaxWireFields + 1)
	for index := range tooMany {
		tooMany[index] = fmt.Sprintf(
			"{ field = \"F%d\", key = \"json\", name = \"f\", type = \"int\" }",
			index,
		)
	}
	for _, test := range
		[]struct {
			name, input, message string
		}{
			{
				"symbol",
				"version = 1\n\n[[wire-types]]\nsymbol = \"Order\"\n",
				`invalid wire type symbol "Order"`,
			},
			{"fields", field(strings.Join(tooMany, ", ")), "exceeds 1024-field limit"},
			{
				"field name",
				field(`{ field = "id", key = "json", name = "id", type = "int" }`),
				`wire type 1: wire type "example.com/api.Order" has invalid field name "id"`,
			},
			{
				"field path",
				field(
					`{ field = "Base..ID", key = "json", name = "id", type = "int" }`,
				),
				`invalid field name "Base..ID"`,
			},
			{
				"key",
				field(`{ field = "ID", key = "form", name = "id", type = "int" }`),
				`unsupported key "form"`,
			},
			{
				"name",
				field(`{ field = "ID", key = "json", type = "int" }`),
				"needs a name and a type",
			},
			{
				"type",
				field(`{ field = "ID", key = "json", name = "id" }`),
				"needs a name and a type",
			},
			{
				"duplicate field",
				field(
					`{ field = "ID", key = "json", name = "id", type = "int" }, { field = "ID", key = "json", name = "x", type = "int" }`,
				),
				"declares field ID under json twice",
			},
			{
				"options",
				field(
					`{ field = "ID", key = "json", name = "id", options = ["a", "a"], type = "int" }`,
				),
				"repeats an option",
			},
			{
				"duplicate type",
				"version = 1\n\n[[wire-types]]\nsymbol = \"example.com/api.Order\"\n\n" +
					"[[wire-types]]\nsymbol = \"example.com/api.Order\"\n",
				`duplicate wire type contract "example.com/api.Order"`,
			},
		} {
		_, err := ParseFiles([]File{{Path: "wire.toml", Bytes: []byte(test.input)}})
		if err == nil || !strings.Contains(err.Error(), test.message) {
			t.Fatalf(
				"%s: ParseFiles() error = %v, want %q",
				test.name,
				err,
				test.message,
			)
		}
	}
	var many strings.Builder
	many.WriteString("version = 1\n")
	for index := range MaxWireTypes + 1 {
		fmt.Fprintf(&many, "\n[[wire-types]]\nsymbol = \"example.com/api.T%d\"\n", index)
	}
	_, err = ParseFiles([]File{{Path: "wire.toml", Bytes: []byte(many.String())}})
	if err == nil || !strings.Contains(err.Error(), "wire-type limit") {
		t.Fatalf("ParseFiles(too many wire types) error = %v", err)
	}
}

func TestWireShapeFollowsEncodingJSON(t *testing.T) {
	t.Parallel()

	package_ := types.NewPackage("example.com/api", "api")
	field := func(name string, type_ types.Type, embedded bool) *types.Var {
		return types.NewField(0, package_, name, type_, embedded)
	}
	named := func(name string, structure *types.Struct) *types.Named {
		return types.NewNamed(types.NewTypeName(0, package_, name, nil), structure, nil)
	}
	inner := named(
		"inner",
		types.NewStruct(
			[]*types.Var{field("Deep", types.Typ[types.String], false)},
			[]string{`json:"deep"`},
		),
	)
	base := named(
		"Base",
		types.NewStruct(
			[]*types.Var{
				field("ID", types.Typ[types.String], false),
				field("Clash", types.Typ[types.Int], false),
				field("Tie", types.Typ[types.Int], false),
				field("Won", types.Typ[types.Int], false),
				field("inner", inner, true),
			},
			[]string{`json:"id"`, ``, ``, `json:"Won"`, ``},
		),
	)
	other := named(
		"Other",
		types.NewStruct(
			[]*types.Var{
				field("Tie", types.Typ[types.Int], false),
				field("Won", types.Typ[types.Int], false),
			},
			[]string{``, ``},
		),
	)
	text := types.NewNamed(
		types.NewTypeName(0, package_, "Text", nil),
		types.Typ[types.String],
		nil,
	)
	var cyclic *types.Named
	cyclic = types.NewNamed(types.NewTypeName(0, package_, "Cyclic", nil), nil, nil)
	cyclic.SetUnderlying(
		types.NewStruct(
			[]*types.Var{field("Cyclic", types.NewPointer(cyclic), true)},
			[]string{``},
		),
	)
	alias := types.NewAlias(
		types.NewTypeName(0, package_, "Values", nil),
		types.NewSlice(types.NewInterfaceType(nil, nil)),
	)
	structure := types.NewStruct(
		[]*types.Var{
			field("Base", base, true),
			field("Other", types.NewPointer(other), true),
			field("Meta", base, true),
			field("Text", text, true),
			field("Clash", types.Typ[types.String], false),
			field("Values", alias, false),
			field("Skipped", types.Typ[types.String], false),
			field("hidden", types.Typ[types.String], false),
			field("Cyclic", cyclic, true),
		},
		[]string{
			``,
			``,
			`json:"meta"`,
			``,
			`json:"clash,omitempty,string,omitempty"`,
			``,
			`json:"-"`,
			`json:"hidden"`,
			``,
		},
	)
	var got []string
	for _, entry := range WireEntries(structure) {
		got = append(
			got,
			fmt.Sprintf(
				"%s %s %s %v %s @%s",
				entry.Field,
				entry.Key,
				entry.Name,
				entry.Options,
				entry.Type,
				entry.Anchor.Name(),
			),
		)
	}
	want := []string{
		"Base.Clash json Clash [] int @Base",
		"Base.ID json id [] string @Base",
		"Base.Won json Won [] int @Base",
		"Base.inner.Deep json deep [] string @Base",
		"Clash json clash [omitempty string] string @Clash",
		"Meta json meta [] example.com/api.Base @Meta",
		"Text json Text [] example.com/api.Text @Text",
		"Values json Values [] []any @Values",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("WireEntries() =\n%s", strings.Join(got, "\n"))
	}
}

func TestWireShapeRecordsOtherKeysOnTaggedOwnFields(t *testing.T) {
	t.Parallel()

	package_ := types.NewPackage("example.com/api", "api")
	field := func(name string, type_ types.Type) *types.Var {
		return types.NewField(0, package_, name, type_, false)
	}
	structure := types.NewStruct(
		[]*types.Var{
			field("Name", types.Typ[types.String]),
			field("hidden", types.Typ[types.String]),
			field("Skipped", types.Typ[types.String]),
			field("Count", types.Typ[types.Int]),
		},
		[]string{
			`json:"-" db:"name_column" xml:"name,attr"`,
			`db:"hidden"`,
			`json:"-" db:"-"`,
			`json:"-" yaml:",flow"`,
		},
	)
	shape := WireShape(structure)
	want := []WireField{
		{
			Field: "Count",
			Key: "yaml",
			Name: "Count",
			Options: []string{"flow"},
			Type: "int",
		},
		{
			Field: "Name",
			Key: "xml",
			Name: "name",
			Options: []string{"attr"},
			Type: "string",
		},
		{
			Field: "Name",
			Key: "db",
			Name: "name_column",
			Options: []string{},
			Type: "string",
		},
	}
	if fmt.Sprint(shape) != fmt.Sprint(want) {
		t.Fatalf("WireShape() = %#v", shape)
	}
	if NormalizeWireType("map[string]interface{}") != "map[string]any" {
		t.Fatal("NormalizeWireType does not write interface{} as any")
	}
}

func TestWireEntriesNormalizeOptionsAndFollowInlineAndUnexportedEmbedding(t *testing.T) {
	t.Parallel()

	package_ := types.NewPackage("example.com/api", "api")
	field := func(name string, type_ types.Type, embedded bool) *types.Var {
		return types.NewField(0, package_, name, type_, embedded)
	}
	hidden := types.NewNamed(
		types.NewTypeName(0, package_, "hidden", nil),
		types.NewStruct(
			[]*types.Var{field("Inner", types.Typ[types.String], false)},
			[]string{`json:"inner" yaml:"inner"`},
		),
		nil,
	)
	var loop *types.Named
	loop = types.NewNamed(types.NewTypeName(0, package_, "Loop", nil), nil, nil)
	loop.SetUnderlying(
		types.NewStruct(
			[]*types.Var{field("Next", types.NewPointer(loop), false)},
			[]string{`yaml:",inline"`},
		),
	)
	structure := types.NewStruct(
		[]*types.Var{
			field("hidden", hidden, true),
			field("Spec", hidden, false),
			field("Count", types.Typ[types.Int], false),
			field("Ratio", types.NewPointer(types.Typ[types.Float64]), false),
			field("Items", types.NewSlice(types.Typ[types.Int]), false),
			field("Wave", types.Typ[types.Complex128], false),
			field("Bad", types.Typ[types.String], false),
			field("Loop", loop, false),
			field("private", types.Typ[types.Int], false),
		},
		[]string{
			`json:"secret"`,
			`json:"spec,omitempty,string" yaml:",inline" xml:"spec,omitempty,attr,bogus"`,
			`json:"count,string,unknown,omitzero"`,
			`json:"ratio,string"`,
			`json:"items,string,omitempty"`,
			`json:"wave,string"`,
			`json:"b\x00d"`,
			`yaml:",inline"`,
			`yaml:"private"`,
		},
	)
	var got []string
	for _, entry := range WireEntries(structure) {
		got = append(
			got,
			fmt.Sprintf(
				"%s %s %s %v @%s/%s",
				entry.Field,
				entry.Key,
				entry.Name,
				entry.Options,
				entry.Anchor.Name(),
				entry.Var.Name(),
			),
		)
	}
	want := []string{
		"Bad json Bad [] @Bad/Bad",
		"Count json count [omitzero string] @Count/Count",
		"Items json items [omitempty] @Items/Items",
		"Loop json Loop [] @Loop/Loop",
		"Ratio json ratio [string] @Ratio/Ratio",
		"Spec json spec [] @Spec/Spec",
		"Spec xml spec [attr] @Spec/Spec",
		"Spec.Inner yaml inner [] @Spec/Inner",
		"Wave json wave [] @Wave/Wave",
		"hidden json secret [] @hidden/hidden",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("WireEntries() =\n%s", strings.Join(got, "\n"))
	}
	if options := NormalizeWireOptions("bson", []string{"z", "a", "a"}, types.Typ[types.Int]);
		fmt.Sprint(options) != "[a z]" {
		t.Fatalf("NormalizeWireOptions(bson) = %v", options)
	}
}
