package contracts

import (
	"bytes"
	"go/token"
	"go/types"
	"reflect"
	"strings"
	"testing"
)

const nilabilityContract = `version = 1

[[functions]]
symbol = "example.com/project/config.Lookup"
nil-results = [{ result = 1, state = "from-params", params = [1, 0] }, { result = 0, state = "may-nil" }]
requires-non-nil = [1, 0]
receiver-requires-non-nil = true
returns-only-if = [{ param = 1, state = "nil" }]
true-only-if = [{ param = 0, state = "non-nil" }]
assumes-only-if = [{ param = 2, state = "true" }]
`

func TestParseFilesNormalizesNilabilityFields(t *testing.T) {
	t.Parallel()

	set, err := ParseFiles([]File{{Path: "c.toml", Bytes: []byte(nilabilityContract)}})
	if err != nil {
		t.Fatal(err)
	}
	got := set.Functions()[0]
	want := Function{
		Symbol: "example.com/project/config.Lookup",
		NilError: []NilErrorRelation{},
		ReturnsAlias: []ReturnAlias{},
		NilResults: []NilResult{
			{Result: 0, State: ResultMayNil},
			{Result: 1, State: ResultFromParams, Params: []int{0, 1}},
		},
		RequiresNonNil: []int{0, 1},
		ReceiverRequiresNonNil: true,
		ReturnsOnlyIf: []ParamCondition{{Param: 1, State: ConditionNil}},
		TrueOnlyIf: []ParamCondition{{Param: 0, State: ConditionNonNil}},
		AssumesOnlyIf: []ParamCondition{{Param: 2, State: ConditionTrue}},
		Source: got.Source,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Lookup contract =\n%#v\nwant\n%#v", got, want)
	}
	if !got.HasNilability() {
		t.Fatal("HasNilability() = false for a nil-results declaration")
	}
	got.NilResults[1].Params[0] = 9
	if set.Functions()[0].NilResults[1].Params[0] != 0 {
		t.Fatal("Functions() exposed mutable nil-results storage")
	}
}

func TestNilabilityFieldsBindCanonicalIdentity(t *testing.T) {
	t.Parallel()

	parse := func(content string) []byte {
		t.Helper()
		set, err := ParseFiles([]File{{Path: "c.toml", Bytes: []byte(content)}})
		if err != nil {
			t.Fatal(err)
		}
		return set.CanonicalBytes()
	}
	base := parse(nilabilityContract)
	reordered := parse(
		`version = 1
[[functions]]
assumes-only-if = [{ state = "true", param = 2 }]
true-only-if = [{ state = "non-nil", param = 0 }]
returns-only-if = [{ state = "nil", param = 1 }]
receiver-requires-non-nil = true
requires-non-nil = [0, 1]
nil-results = [{ state = "may-nil", result = 0 }, { params = [0, 1], state = "from-params", result = 1 }]
symbol = "example.com/project/config.Lookup"
`,
	)
	if !bytes.Equal(base, reordered) {
		t.Fatal("canonical identity depends on field, entry or index order")
	}
	for _, change := range
		[]struct {
			from, to string
		}{
			{`state = "may-nil"`, `state = "unknown"`},
			{`params = [1, 0]`, `params = [1]`},
			{`requires-non-nil = [1, 0]`, `requires-non-nil = [1]`},
			{`receiver-requires-non-nil = true`, `receiver-requires-non-nil = false`},
			{`param = 1, state = "nil"`, `param = 1, state = "non-nil"`},
			{`param = 0, state = "non-nil"`, `param = 0, state = "nil"`},
			{`param = 2, state = "true"`, `param = 2, state = "false"`},
		} {
		if bytes.Equal(
			base,
			parse(strings.Replace(nilabilityContract, change.from, change.to, 1)),
		) {
			t.Errorf(
				"changing %s to %s kept the canonical identity",
				change.from,
				change.to,
			)
		}
	}
	plain := `version = 1
[[functions]]
symbol = "example.com/project/config.Lookup"
noreturn = true
`
	if bytes.Contains(parse(plain), []byte("nilability-v1")) {
		t.Fatal("a snapshot without nilability fields changed its identity")
	}
}

func TestParseFilesRejectsInvalidNilabilityFields(t *testing.T) {
	t.Parallel()

	for _, test := range
		[]struct {
			name, body, want string
		}{
			{
				"unknown result state",
				`nil-results = [{ result = 0, state = "nil" }]`,
				"state must be non-nil",
			},
			{
				"from-params without params",
				`nil-results = [{ result = 0, state = "from-params" }]`,
				"must list params",
			},
			{
				"params without from-params",
				`nil-results = [{ result = 0, state = "non-nil", params = [0] }]`,
				"must list params",
			},
			{
				"negative result",
				`nil-results = [{ result = -1, state = "non-nil" }]`,
				"negative result index",
			},
			{
				"repeated result",
				`nil-results = [{ result = 0, state = "non-nil" }, { result = 0, state = "may-nil" }]`,
				"repeats result 0",
			},
			{
				"duplicate param",
				`nil-results = [{ result = 0, state = "from-params", params = [1, 1] }]`,
				"duplicate index 1",
			},
			{
				"result in nil-error and nil-results",
				"nil-results = [{ result = 0, state = \"non-nil\" }]\nnil-error = [{ value = 0, error = 1, when-error-nil = \"non-nil\" }]",
				"both nil-error and nil-results",
			},
			{"negative demand", `requires-non-nil = [-1]`, "negative index -1"},
			{
				"unknown condition",
				`returns-only-if = [{ param = 0, state = "maybe" }]`,
				"nil, non-nil, true or false",
			},
			{
				"negative condition",
				`true-only-if = [{ param = -1, state = "nil" }]`,
				"negative parameter index",
			},
			{
				"repeated condition",
				`assumes-only-if = [{ param = 0, state = "nil" }, { param = 0, state = "true" }]`,
				"repeats parameter 0",
			},
			{
				"false receiver demand is no effect",
				`receiver-requires-non-nil = false`,
				"does not declare an effect",
			},
		} {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()

				_, err := ParseFiles(
					[]File{
						{
							Path: "c.toml",
							Bytes: []byte(
								"version = 1\n[[functions]]\nsymbol = \"example.com/p.F\"\n" +
									test.body +
									"\n",
							),
						},
					},
				)
				if err == nil || !strings.Contains(err.Error(), test.want) {
					t.Fatalf("ParseFiles() error = %v, want %q", err, test.want)
				}
			},
		)
	}
}

func TestResolveValidatesNilabilityAgainstSignatures(t *testing.T) {
	t.Parallel()

	package_ := types.NewPackage("example.com/p", "p")
	pointer := types.NewPointer(types.Typ[types.Int])
	boolean := types.Typ[types.Bool]
	variable := func(type_ types.Type) *types.Var {
		return types.NewVar(token.NoPos, package_, "", type_)
	}
	// func F(p *int, n int, b bool) (*int, int, error)
	function := types.NewFunc(
		token.NoPos,
		package_,
		"F",
		types.NewSignatureType(
			nil,
			nil,
			nil,
			types.NewTuple(
				variable(pointer),
				variable(types.Typ[types.Int]),
				variable(boolean),
			),
			types.NewTuple(
				variable(pointer),
				variable(types.Typ[types.Int]),
				variable(types.Universe.Lookup("error").Type()),
			),
			false,
		),
	)
	package_.Scope().Insert(function)
	// func Check(p *int) bool
	check := types.NewFunc(
		token.NoPos,
		package_,
		"Check",
		types.NewSignatureType(
			nil,
			nil,
			nil,
			types.NewTuple(variable(pointer)),
			types.NewTuple(variable(boolean)),
			false,
		),
	)
	package_.Scope().Insert(check)

	for _, test := range
		[]struct {
			name, symbol, body, want string
		}{
			{
				"valid",
				"F",
				"nil-results = [{ result = 0, state = \"from-params\", params = [0] }]\nrequires-non-nil = [0]\nreturns-only-if = [{ param = 0, state = \"non-nil\" }, { param = 2, state = \"true\" }]\nassumes-only-if = [{ param = 0, state = \"nil\" }]",
				"",
			},
			{
				"valid true-only-if",
				"Check",
				`true-only-if = [{ param = 0, state = "non-nil" }]`,
				"",
			},
			{
				"result out of range",
				"F",
				`nil-results = [{ result = 3, state = "non-nil" }]`,
				"result index 3 exceeds 3 results",
			},
			{
				"result not nil-capable",
				"F",
				`nil-results = [{ result = 1, state = "non-nil" }]`,
				"result index 1 is not nil-capable",
			},
			{
				"from-params out of range",
				"F",
				`nil-results = [{ result = 0, state = "from-params", params = [3] }]`,
				"parameter index 3 exceeds 3 parameters",
			},
			{
				"from-params not nil-capable",
				"F",
				`nil-results = [{ result = 0, state = "from-params", params = [1] }]`,
				"nil-results parameter 1 is not nil-capable",
			},
			{
				"demand out of range",
				"F",
				`requires-non-nil = [3]`,
				"parameter index 3 exceeds",
			},
			{
				"demand not nil-capable",
				"F",
				`requires-non-nil = [1]`,
				"requires-non-nil parameter 1 is not nil-capable",
			},
			{
				"receiver demand on function",
				"F",
				`receiver-requires-non-nil = true`,
				"is not a method",
			},
			{
				"true-only-if without bool result",
				"F",
				`true-only-if = [{ param = 0, state = "nil" }]`,
				"does not return one bool",
			},
			{
				"nil condition on non-nil-capable",
				"F",
				`returns-only-if = [{ param = 1, state = "nil" }]`,
				"parameter 1 cannot hold its state",
			},
			{
				"bool condition on pointer",
				"F",
				`assumes-only-if = [{ param = 0, state = "true" }]`,
				"parameter 0 cannot hold its state",
			},
			{
				"condition out of range",
				"Check",
				`true-only-if = [{ param = 1, state = "nil" }]`,
				"parameter index 1 exceeds 1 parameters",
			},
		} {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()

				set, err := ParseFiles(
					[]File{
						{
							Path: "c.toml",
							Bytes: []byte(
								"version = 1\n[[functions]]\nsymbol = \"example.com/p." +
									test.symbol +
									"\"\n" +
									test.body +
									"\n",
							),
						},
					},
				)
				if err != nil {
					t.Fatal(err)
				}
				_, err = Resolve(set, []*types.Package{package_})
				if test.want == "" {
					if err != nil {
						t.Fatalf("Resolve() error = %v", err)
					}
					return
				}
				if err == nil || !strings.Contains(err.Error(), test.want) {
					t.Fatalf("Resolve() error = %v, want %q", err, test.want)
				}
			},
		)
	}
}

func TestNormalizeNilabilityValidatesModelEntries(t *testing.T) {
	t.Parallel()

	function, err := NormalizeNilability(
		NilabilityDeclaration{
			Symbol: "errors.Join",
			NilResults: []NilResultDeclaration{
				{Result: 0, State: "from-params", Params: []int{0}},
			},
		},
		Source{Path: "std.toml", Function: 1},
	)
	if err != nil {
		t.Fatal(err)
	}
	if function.NilResults[0].State != ResultFromParams {
		t.Fatalf("NormalizeNilability() = %#v", function)
	}
	for _, test := range
		[]struct {
			name string
			raw NilabilityDeclaration
			want string
		}{
			{
				"no effect",
				NilabilityDeclaration{Symbol: "errors.New"},
				"does not declare a nilability effect",
			},
			{
				"bad symbol",
				NilabilityDeclaration{Symbol: "New", NoReturn: true},
				"invalid function symbol",
			},
			{
				"bad nil-error",
				NilabilityDeclaration{
					Symbol: "os.Open",
					NilError: []NilErrorDeclaration{
						{Value: 0, Error: 0, WhenErrorNil: "non-nil"},
					},
				},
				"distinct value and error",
			},
			{
				"bad nil-results",
				NilabilityDeclaration{
					Symbol: "os.Open",
					NilResults: []NilResultDeclaration{{State: "nil"}},
				},
				"state must be",
			},
		} {
		if _, err := NormalizeNilability(test.raw, Source{Path: "std.toml", Function: 1});
			err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf(
				"%s: NormalizeNilability() error = %v, want %q",
				test.name,
				err,
				test.want,
			)
		}
	}
}
