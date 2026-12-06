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
				`invalid field name "id"`,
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
	_, err := ParseFiles([]File{{Path: "wire.toml", Bytes: []byte(many.String())}})
	if err == nil || !strings.Contains(err.Error(), "wire-type limit") {
		t.Fatalf("ParseFiles(too many wire types) error = %v", err)
	}
}

func TestWireShapeRecordsTaggedExportedFields(t *testing.T) {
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
			field("Plain", types.Typ[types.String]),
			field("Count", types.Typ[types.Int]),
		},
		[]string{
			`json:"name,omitempty,omitempty" db:"name_column"`,
			`json:"hidden"`,
			`json:"-"`,
			``,
			`yaml:",flow"`,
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
			Key: "json",
			Name: "name",
			Options: []string{"omitempty"},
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
}
