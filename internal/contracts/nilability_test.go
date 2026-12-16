package contracts

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"weak"

	"golang.org/x/tools/go/gcexportdata"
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
		NilErrorOnlyIf: []ParamCondition{},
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
	if !bytes.Contains(base, []byte("nilability-v1")) {
		t.Fatal("a snapshot without nil-error-only-if left nilability version 1")
	}
	outParameter := parse(
		nilabilityContract +
			`nil-error-only-if = [{ param = 1, state = "pointee-non-nil" }]
`,
	)
	if !bytes.Contains(outParameter, []byte("nilability-v2")) ||
		bytes.Equal(base, outParameter) {
		t.Fatal("nil-error-only-if is not bound into a version 2 identity")
	}
	conditional := parse(
		strings.Replace(
			nilabilityContract,
			`true-only-if = [{ param = 0, state = "non-nil" }]`,
			`true-only-if = [{ param = 0, state = "non-nil", when-non-nil = 1 }]`,
			1,
		),
	)
	otherWhen := parse(
		strings.Replace(
			nilabilityContract,
			`true-only-if = [{ param = 0, state = "non-nil" }]`,
			`true-only-if = [{ param = 0, state = "non-nil", when-non-nil = 2 }]`,
			1,
		),
	)
	if !bytes.Contains(conditional, []byte("nilability-v2")) ||
		bytes.Equal(base, conditional) ||
		bytes.Equal(conditional, otherWhen) {
		t.Fatal("when-non-nil is not bound into a version 2 identity")
	}
	compared := parse(
		strings.Replace(
			nilabilityContract,
			`true-only-if = [{ param = 0, state = "non-nil" }]`,
			`true-only-if = [{ param = 0, state = "equal", other = 1 }]`,
			1,
		),
	)
	otherCompared := parse(
		strings.Replace(
			nilabilityContract,
			`true-only-if = [{ param = 0, state = "non-nil" }]`,
			`true-only-if = [{ param = 0, state = "equal", other = 2 }]`,
			1,
		),
	)
	if !bytes.Contains(compared, []byte("nilability-v3")) ||
		bytes.Equal(compared, otherCompared) {
		t.Fatal("other is not bound into a version 3 identity")
	}
	selected := parse(
		strings.Replace(
			nilabilityContract,
			`true-only-if = [{ param = 0, state = "non-nil" }]`,
			`true-only-if = [{ param = 0, state = "non-nil", other = 1, when = "example.com/p.A" }, { param = 0, state = "nil", other = 1, when = "example.com/p.B" }]`,
			1,
		),
	)
	otherSelected := parse(
		strings.Replace(
			nilabilityContract,
			`true-only-if = [{ param = 0, state = "non-nil" }]`,
			`true-only-if = [{ param = 0, state = "non-nil", other = 1, when = "example.com/p.C" }, { param = 0, state = "nil", other = 1, when = "example.com/p.B" }]`,
			1,
		),
	)
	if !bytes.Contains(selected, []byte("nilability-v5")) ||
		bytes.Equal(selected, otherSelected) {
		t.Fatal("when is not bound into a version 5 identity")
	}
	writesNothing := parse(nilabilityContract + "writes-nothing = true\n")
	if !bytes.Contains(writesNothing, []byte("nilability-v4")) ||
		bytes.Equal(base, writesNothing) {
		t.Fatal("writes-nothing is not bound into a version 4 identity")
	}
	onlyWritesNothing, err := ParseFiles(
		[]File{
			{
				Path: "w.toml",
				Bytes: []byte(
					"version = 1\n[[functions]]\nsymbol = \"example.com/p.F\"\nwrites-nothing = true\n",
				),
			},
		},
	)
	if err != nil ||
		len(onlyWritesNothing.Functions()) != 1 ||
		!onlyWritesNothing.Functions()[0].WritesNothing {
		t.Fatalf("a writes-nothing-only contract parsed to %v, %v", onlyWritesNothing, err)
	}
	if _, err := ParseFiles(
		[]File{
			{
				Path: "w.toml",
				Bytes: []byte(
					"version = 1\n[[functions]]\nsymbol = \"example.com/p.F\"\nwrites-nothing = false\n",
				),
			},
		},
	);
		err == nil {
		t.Fatal("a contract stating only writes-nothing = false was accepted")
	}
	returns := parse(nilabilityContract + "returns = true\n")
	if !bytes.Contains(returns, []byte("nilability-v6")) || bytes.Equal(base, returns) {
		t.Fatal("returns is not bound into a version 6 identity")
	}
	leavesNil := parse(nilabilityContract + "may-leave-nil = [2]\n")
	if !bytes.Contains(leavesNil, []byte("nilability-v7")) ||
		bytes.Equal(base, leavesNil) ||
		bytes.Equal(leavesNil, parse(nilabilityContract + "may-leave-nil = [1]\n")) {
		t.Fatal("may-leave-nil is not bound into a version 7 identity")
	}
	onlyLeavesNil, err := ParseFiles(
		[]File{
			{
				Path: "l.toml",
				Bytes: []byte(
					"version = 1\n[[functions]]\nsymbol = \"example.com/p.F\"\nmay-leave-nil = [1, 1]\n",
				),
			},
		},
	)
	if err == nil || !strings.Contains(err.Error(), "may-leave-nil") {
		t.Fatalf("a duplicate may-leave-nil index parsed to %v, %v", onlyLeavesNil, err)
	}
	onlyLeavesNil, err = ParseFiles(
		[]File{
			{
				Path: "l.toml",
				Bytes: []byte(
					"version = 1\n[[functions]]\nsymbol = \"example.com/p.F\"\nmay-leave-nil = [1]\n",
				),
			},
		},
	)
	if err != nil ||
		len(onlyLeavesNil.Functions()) != 1 ||
		!slices.Equal(onlyLeavesNil.Functions()[0].MayLeaveNil, []int{1}) ||
		!onlyLeavesNil.Functions()[0].HasNilability() {
		t.Fatalf("a may-leave-nil-only contract parsed to %v, %v", onlyLeavesNil, err)
	}
	onlyReturns, err := ParseFiles(
		[]File{
			{
				Path: "r.toml",
				Bytes: []byte(
					"version = 1\n[[functions]]\nsymbol = \"example.com/p.F\"\nreturns = true\n",
				),
			},
		},
	)
	if err != nil || len(onlyReturns.Functions()) != 1 || !onlyReturns.Functions()[0].Returns {
		t.Fatalf("a returns-only contract parsed to %v, %v", onlyReturns, err)
	}
	if _, err := ParseFiles(
		[]File{
			{
				Path: "r.toml",
				Bytes: []byte(
					"version = 1\n[[functions]]\nsymbol = \"example.com/p.F\"\nnoreturn = true\nreturns = true\n",
				),
			},
		},
	);
		err == nil {
		t.Fatal("a contract stating both noreturn and returns was accepted")
	}
	if _, err := ParseFiles(
		[]File{
			{
				Path: "r.toml",
				Bytes: []byte(
					"version = 1\n[[functions]]\nsymbol = \"example.com/p.F\"\nreturns = false\n",
				),
			},
		},
	);
		err == nil {
		t.Fatal("a contract stating only returns = false was accepted")
	}
	two := "version = 1\n[[functions]]\nsymbol = \"example.com/p.F\"\nreturns = true\n" +
		"[[functions]]\nsymbol = \"example.com/p.G\"\nwrites-nothing = true\n"
	moved := "version = 1\n[[functions]]\nsymbol = \"example.com/p.F\"\nwrites-nothing = true\n" +
		"[[functions]]\nsymbol = \"example.com/p.G\"\nreturns = true\n"
	twoSet, err := ParseFiles([]File{{Path: "a.toml", Bytes: []byte(two)}})
	if err != nil {
		t.Fatal(err)
	}
	movedSet, err := ParseFiles([]File{{Path: "a.toml", Bytes: []byte(moved)}})
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(twoSet.CanonicalBytes(), movedSet.CanonicalBytes()) {
		t.Fatal("which function declares returns is not bound into the identity")
	}
	plain := `version = 1
[[functions]]
symbol = "example.com/project/config.Lookup"
noreturn = true
`
	plainSet, err := ParseFiles([]File{{Path: "c.toml", Bytes: []byte(plain)}})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(plainSet.CanonicalBytes(), canonicalFunctions(plainSet.Functions())) {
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
				"from-all-params without params",
				`nil-results = [{ result = 0, state = "from-all-params" }]`,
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
				"non-empty or passes",
			},
			{
				"when without other",
				`returns-only-if = [{ param = 0, state = "nil", when = "example.com/p.V" }]`,
				"when must name a valid symbol",
			},
			{
				"when on a compared state",
				`returns-only-if = [{ param = 0, state = "equal", other = 1, when = "example.com/p.V" }]`,
				"when must name a valid symbol",
			},
			{
				"when with when-non-nil",
				`true-only-if = [{ param = 0, state = "nil", other = 1, when-non-nil = 1, when = "example.com/p.V" }]`,
				"when must name a valid symbol",
			},
			{
				"invalid when symbol",
				`returns-only-if = [{ param = 0, state = "nil", other = 1, when = "not a symbol" }]`,
				"when must name a valid symbol",
			},
			{
				"unselected entry beside a selected one",
				`returns-only-if = [{ param = 0, state = "nil" }, { param = 0, state = "non-nil", other = 1, when = "example.com/p.V" }]`,
				"repeats parameter 0",
			},
			{
				"when repeated for one parameter",
				`returns-only-if = [{ param = 0, state = "nil", other = 1, when = "example.com/p.V" }, { param = 0, state = "non-nil", other = 1, when = "example.com/p.V" }]`,
				"repeats parameter 0",
			},
			{
				"compared state without other",
				`returns-only-if = [{ param = 0, state = "equal" }]`,
				"other must name another parameter",
			},
			{
				"other on a plain state",
				`returns-only-if = [{ param = 0, state = "nil", other = 1 }]`,
				"other must name another parameter",
			},
			{
				"other on itself",
				`returns-only-if = [{ param = 0, state = "equal", other = 0 }]`,
				"other must name another parameter",
			},
			{
				"when-non-nil outside true-only-if",
				`returns-only-if = [{ param = 0, state = "nil", when-non-nil = 1 }]`,
				"when-non-nil must name another parameter",
			},
			{
				"when-non-nil on itself",
				`true-only-if = [{ param = 0, state = "nil", when-non-nil = 0 }]`,
				"when-non-nil must name another parameter",
			},
			{
				"when-non-nil on a bool state",
				`true-only-if = [{ param = 0, state = "true", when-non-nil = 1 }]`,
				"when-non-nil must name another parameter",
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
	// func Any(v any, n int)
	package_.Scope().Insert(
		types.NewFunc(
			token.NoPos,
			package_,
			"Any",
			types.NewSignatureType(
				nil,
				nil,
				nil,
				types.NewTuple(
					variable(types.NewInterfaceType(nil, nil)),
					variable(types.Typ[types.Int]),
				),
				nil,
				false,
			),
		),
	)
	// func Match(err error, n int, v any, target error) bool
	errorType := types.Universe.Lookup("error").Type()
	match := types.NewFunc(
		token.NoPos,
		package_,
		"Match",
		types.NewSignatureType(
			nil,
			nil,
			nil,
			types.NewTuple(
				variable(errorType),
				variable(types.Typ[types.Int]),
				variable(types.NewInterfaceType(nil, nil)),
				variable(errorType),
			),
			types.NewTuple(variable(boolean)),
			false,
		),
	)
	package_.Scope().Insert(match)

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
				"when-non-nil out of range",
				"Check",
				`true-only-if = [{ param = 0, state = "non-nil", when-non-nil = 1 }]`,
				"parameter index 1 exceeds",
			},
			{
				"when-non-nil not nil-capable",
				"Match",
				`true-only-if = [{ param = 0, state = "non-nil", when-non-nil = 1 }]`,
				"when-non-nil parameter 1 is not a nil-capable",
			},
			{
				"when-non-nil empty interface",
				"Match",
				`true-only-if = [{ param = 0, state = "non-nil", when-non-nil = 2 }]`,
				"when-non-nil parameter 2 is not a nil-capable",
			},
			{
				"valid when-non-nil",
				"Match",
				`true-only-if = [{ param = 0, state = "non-nil", when-non-nil = 3 }]`,
				"",
			},
			{
				"valid from-all-params",
				"F",
				`nil-results = [{ result = 0, state = "from-all-params", params = [0] }]`,
				"",
			},
			{
				"valid out-parameters",
				"F",
				"nil-error-only-if = [{ param = 0, state = \"pointee-non-nil\" }]",
				"",
			},
			{
				"valid true-only-if out-parameter",
				"Check",
				`true-only-if = [{ param = 0, state = "pointee-non-nil" }]`,
				"",
			},
			{
				"nil-error-only-if without error result",
				"Check",
				`nil-error-only-if = [{ param = 0, state = "pointee-non-nil" }]`,
				"final result is not an error",
			},
			{
				"nil-error-only-if with a nil state",
				"F",
				`nil-error-only-if = [{ param = 0, state = "nil" }]`,
				"cannot use state nil",
			},
			{
				"pointee-non-nil in returns-only-if",
				"F",
				`returns-only-if = [{ param = 0, state = "pointee-non-nil" }]`,
				"cannot use state pointee-non-nil",
			},
			{
				"pointee-non-nil on a non-pointer",
				"F",
				`nil-error-only-if = [{ param = 1, state = "pointee-non-nil" }]`,
				"parameter 1 cannot hold its state",
			},
			{
				"nil condition on non-nil-capable",
				"F",
				`returns-only-if = [{ param = 1, state = "nil" }]`,
				"parameter 1 cannot hold its state",
			},
			{
				"bool condition on any without when",
				"Any",
				`returns-only-if = [{ param = 0, state = "true" }]`,
				"parameter 0 cannot hold its state",
			},
			{
				"bool condition on pointer",
				"F",
				`assumes-only-if = [{ param = 0, state = "true" }]`,
				"parameter 0 cannot hold its state",
			},
			{
				"comparison of a pointer",
				"F",
				`returns-only-if = [{ param = 0, state = "equal", other = 1 }]`,
				"compares parameters that are not any",
			},
			{
				"compared other out of range",
				"Check",
				`returns-only-if = [{ param = 0, state = "length", other = 3 }]`,
				"exceeds",
			},
			{
				"integer other of a comparison",
				"Any",
				`returns-only-if = [{ param = 0, state = "greater", other = 1 }]`,
				"compares parameters that are not any",
			},
			{
				"passes on a pointer",
				"F",
				`returns-only-if = [{ param = 0, state = "passes" }]`,
				"parameter 0 cannot hold its state",
			},
			{
				"non-empty on a pointer",
				"F",
				`returns-only-if = [{ param = 0, state = "non-empty" }]`,
				"parameter 0 cannot hold its state",
			},
			{
				"compared state in nil-error-only-if",
				"F",
				`nil-error-only-if = [{ param = 0, state = "non-empty" }]`,
				"cannot use state non-empty",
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

func TestValidateNilabilityChecksMethodsVariadicsAndGuards(t *testing.T) {
	t.Parallel()

	package_ := types.NewPackage("example.com/p", "p")
	variable := func(type_ types.Type) *types.Var {
		return types.NewVar(token.NoPos, package_, "", type_)
	}
	errorType := types.Universe.Lookup("error").Type()
	anyType := types.Universe.Lookup("any").Type()
	name := types.NewTypeName(token.NoPos, package_, "Assertions", nil)
	named := types.NewNamed(name, types.NewStruct(nil, nil), nil)
	// func (*Assertions) NoError(err error, rest ...any)
	noError := types.NewFunc(
		token.NoPos,
		package_,
		"NoError",
		types.NewSignatureType(
			variable(types.NewPointer(named)),
			nil,
			nil,
			types.NewTuple(variable(errorType), variable(types.NewSlice(anyType))),
			nil,
			true,
		),
	)
	// func Load(key any) (any, bool)
	load := types.NewFunc(
		token.NoPos,
		package_,
		"Load",
		types.NewSignatureType(
			nil,
			nil,
			nil,
			types.NewTuple(variable(anyType)),
			types.NewTuple(variable(anyType), variable(types.Typ[types.Bool])),
			false,
		),
	)
	// func Raw(p unsafe.Pointer, n int)
	raw := types.NewFunc(
		token.NoPos,
		package_,
		"Raw",
		types.NewSignatureType(
			nil,
			nil,
			nil,
			types.NewTuple(
				variable(types.Typ[types.UnsafePointer]),
				variable(types.Typ[types.Int]),
			),
			nil,
			false,
		),
	)
	// func Fill(target **int, count *int)
	fill := types.NewFunc(
		token.NoPos,
		package_,
		"Fill",
		types.NewSignatureType(
			nil,
			nil,
			nil,
			types.NewTuple(
				variable(types.NewPointer(types.NewPointer(types.Typ[types.Int]))),
				variable(types.NewPointer(types.Typ[types.Int])),
			),
			nil,
			false,
		),
	)
	// func Probe(target **int) bool
	probe := types.NewFunc(
		token.NoPos,
		package_,
		"Probe",
		types.NewSignatureType(
			nil,
			nil,
			nil,
			types.NewTuple(
				variable(types.NewPointer(types.NewPointer(types.Typ[types.Int]))),
			),
			types.NewTuple(variable(types.Typ[types.Bool])),
			false,
		),
	)
	pointerName := types.NewTypeName(token.NoPos, package_, "P", nil)
	pointerParam := types.NewTypeParam(
		pointerName,
		types.NewInterfaceType(
			nil,
			[]types.Type{
				types.NewUnion(
					[]*types.Term{
						types.NewTerm(
							true,
							types.NewPointer(types.Typ[types.Int]),
						),
					},
				),
			},
		),
	)
	integerName := types.NewTypeName(token.NoPos, package_, "I", nil)
	integerParam := types.NewTypeParam(
		integerName,
		types.NewInterfaceType(
			nil,
			[]types.Type{
				types.NewUnion(
					[]*types.Term{types.NewTerm(true, types.Typ[types.Int])},
				),
			},
		),
	)
	// func Generic[P ~*int, I ~int](p P, i I)
	generic := types.NewFunc(
		token.NoPos,
		package_,
		"Generic",
		types.NewSignatureType(
			nil,
			nil,
			[]*types.TypeParam{pointerParam, integerParam},
			types.NewTuple(variable(pointerParam), variable(integerParam)),
			nil,
			false,
		),
	)
	for _, test := range
		[]struct {
			name string
			function *types.Func
			raw NilabilityDeclaration
			want string
		}{
			{
				"receiver demand on method",
				noError,
				NilabilityDeclaration{ReceiverRequiresNonNil: true},
				"",
			},
			{
				"param 0 excludes the receiver",
				noError,
				NilabilityDeclaration{
					ReturnsOnlyIf: []ConditionDeclaration{
						{Param: 0, State: "nil"},
					},
				},
				"",
			},
			{
				"variadic slice is nil-capable",
				noError,
				NilabilityDeclaration{RequiresNonNil: []int{1}},
				"",
			},
			{
				"no third parameter",
				noError,
				NilabilityDeclaration{RequiresNonNil: []int{2}},
				"parameter index 2 exceeds 2 parameters",
			},
			{
				"comma-ok guard",
				load,
				NilabilityDeclaration{
					NilError: []NilErrorDeclaration{
						{
							Value: 0,
							Error: 1,
							WhenErrorNil: "non-nil",
							WhenErrorNonNil: "nil",
						},
					},
				},
				"",
			},
			{
				"bool guard must be last",
				load,
				NilabilityDeclaration{
					NilError: []NilErrorDeclaration{
						{Value: 1, Error: 0, WhenErrorNil: "non-nil"},
					},
				},
				"result index 0 is not assignable to error",
			},
			{
				"unsafe pointer is nil-capable",
				raw,
				NilabilityDeclaration{RequiresNonNil: []int{0}},
				"",
			},
			{
				"int is not nil-capable",
				raw,
				NilabilityDeclaration{RequiresNonNil: []int{1}},
				"parameter 1 is not nil-capable",
			},
			{
				"may-leave-nil through any",
				load,
				NilabilityDeclaration{MayLeaveNil: []int{0}},
				"",
			},
			{
				"may-leave-nil through a pointer to a pointer",
				fill,
				NilabilityDeclaration{MayLeaveNil: []int{0}},
				"",
			},
			{
				"may-leave-nil through a pointer to an int",
				fill,
				NilabilityDeclaration{MayLeaveNil: []int{1}},
				"may-leave-nil parameter 1 does not point to a nil-capable value",
			},
			{
				"may-leave-nil on a slice",
				noError,
				NilabilityDeclaration{MayLeaveNil: []int{1}},
				"may-leave-nil parameter 1 does not point to a nil-capable value",
			},
			{
				"may-leave-nil beside pointee-non-nil",
				fill,
				NilabilityDeclaration{
					MayLeaveNil: []int{0},
					NilErrorOnlyIf: []ConditionDeclaration{
						{Param: 0, State: "pointee-non-nil"},
					},
				},
				"may-leave-nil parameter 0 also has a pointee-non-nil condition",
			},
			{
				"may-leave-nil beside a true-only-if pointee-non-nil",
				probe,
				NilabilityDeclaration{
					MayLeaveNil: []int{0},
					TrueOnlyIf: []ConditionDeclaration{
						{Param: 0, State: "pointee-non-nil"},
					},
				},
				"may-leave-nil parameter 0 also has a pointee-non-nil condition",
			},
			{
				"may-leave-nil past the parameters",
				fill,
				NilabilityDeclaration{MayLeaveNil: []int{2}},
				"may-leave-nil parameter index 2 exceeds 2 parameters",
			},
			{
				"pointer type parameter",
				generic,
				NilabilityDeclaration{RequiresNonNil: []int{0}},
				"",
			},
			{
				"integer type parameter",
				generic,
				NilabilityDeclaration{RequiresNonNil: []int{1}},
				"parameter 1 is not nil-capable",
			},
		} {
		test.raw.Symbol = "example.com/p.F"
		declaration, err := NormalizeNilability(
			test.raw,
			Source{Path: "m.toml", Function: 1},
		)
		if err != nil {
			t.Fatalf("%s: NormalizeNilability() error = %v", test.name, err)
		}
		err = ValidateNilability(declaration, test.function)
		if test.want == "" && err != nil ||
			test.want != "" &&
				(err == nil || !strings.Contains(err.Error(), test.want)) {
			t.Errorf(
				"%s: ValidateNilability() error = %v, want %q",
				test.name,
				err,
				test.want,
			)
		}
	}
}

func TestNilabilityCapableReadsConstraintTypeSets(t *testing.T) {
	t.Parallel()

	package_ := types.NewPackage("example.com/p", "p")
	union := func(types_ ...types.Type) *types.Interface {
		terms := make([]*types.Term, len(types_))
		for index, type_ := range types_ {
			terms[index] = types.NewTerm(true, type_)
		}
		return types.NewInterfaceType(nil, []types.Type{types.NewUnion(terms)})
	}
	named := func(name string, underlying *types.Interface) *types.Named {
		return types.NewNamed(
			types.NewTypeName(token.NoPos, package_, name, nil),
			underlying,
			nil,
		)
	}
	// Integer mirrors golang.org/x/exp/constraints.Integer: a named
	// interface whose union names other named interfaces.
	signed := named("Signed", union(types.Typ[types.Int], types.Typ[types.Int64]))
	unsigned := named("Unsigned", union(types.Typ[types.Uint], types.Typ[types.Uintptr]))
	integer := named(
		"Integer",
		types.NewInterfaceType(
			nil,
			[]types.Type{
				types.NewUnion(
					[]*types.Term{
						types.NewTerm(false, signed),
						types.NewTerm(false, unsigned),
					},
				),
			},
		),
	)
	pointers := named(
		"Pointers",
		union(
			types.NewPointer(types.Typ[types.Int]),
			types.NewMap(types.Typ[types.String], types.Typ[types.Int]),
		),
	)
	stringer := named(
		"Stringer",
		types.NewInterfaceType(
			[]*types.Func{
				types.NewFunc(
					token.NoPos,
					package_,
					"String",
					types.NewSignatureType(
						nil,
						nil,
						nil,
						nil,
						types.NewTuple(
							types.NewVar(
								token.NoPos,
								package_,
								"",
								types.Typ[types.String],
							),
						),
						false,
					),
				),
			},
			nil,
		),
	)
	parameter := func(constraint types.Type) *types.TypeParam {
		return types.NewTypeParam(
			types.NewTypeName(token.NoPos, package_, "T", nil),
			constraint,
		)
	}
	for _, test := range
		[]struct {
			name string
			constraint types.Type
			want bool
		}{
			{"Integer", integer, false},
			{
				"embedded Integer",
				types.NewInterfaceType(nil, []types.Type{integer}),
				false,
			},
			{"pointer union", pointers, true},
			{
				"embedded pointer union",
				types.NewInterfaceType(nil, []types.Type{pointers}),
				true,
			},
			{
				"pointer union with methods",
				types.NewInterfaceType(nil, []types.Type{pointers, stringer}),
				true,
			},
			{"methods only", stringer, false},
			{"any", types.Universe.Lookup("any").Type(), false},
		} {
		if got := nilabilityCapable(parameter(test.constraint)); got != test.want {
			t.Errorf("%s: nilabilityCapable() = %t, want %t", test.name, got, test.want)
		}
	}
}

// TestFieldDeclarations checks that contracts declare struct fields
// nilable or non-nil (DEVELOP-7093): they parse, join the canonical
// identity, reject bad entries, and resolve to the loaded field.
func TestFieldDeclarations(t *testing.T) {
	t.Parallel()

	const contract = `version = 1

[[fields]]
symbol = "example.com/project/config.Config.Next"
state = "nilable"

[[fields]]
symbol = "example.com/project/config.Config.Name"
state = "non-nil"
`
	set, err := ParseFiles([]File{{Path: "c.toml", Bytes: []byte(contract)}})
	if err != nil {
		t.Fatal(err)
	}
	empty, err := ParseFiles([]File{{Path: "c.toml", Bytes: []byte("version = 1\n")}})
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(set.CanonicalBytes(), empty.CanonicalBytes()) {
		t.Error("field declarations do not change the canonical identity")
	}
	for name, input := range
		map[string]string{
			"bad state": "version = 1\n[[fields]]\nsymbol = \"example.com/p.T.f\"\nstate = \"maybe\"\n",
			"bad symbol": "version = 1\n[[fields]]\nsymbol = \"\"\nstate = \"nilable\"\n",
			"duplicate": "version = 1\n[[fields]]\nsymbol = \"example.com/p.T.f\"\nstate = \"nilable\"\n[[fields]]\nsymbol = \"example.com/p.T.f\"\nstate = \"non-nil\"\n",
		} {
		if _, err := ParseFiles([]File{{Path: "c.toml", Bytes: []byte(input)}});
			err == nil {
			t.Errorf("%s: parsed without an error", name)
		}
	}

	pkg := types.NewPackage("example.com/project/config", "config")
	pointer := types.NewPointer(types.Typ[types.Int])
	next := types.NewField(token.NoPos, pkg, "Next", pointer, false)
	name := types.NewField(token.NoPos, pkg, "Name", pointer, false)
	other := types.NewField(token.NoPos, pkg, "Other", pointer, false)
	structure := types.NewStruct([]*types.Var{next, name, other}, nil)
	typeName := types.NewTypeName(token.NoPos, pkg, "Config", nil)
	types.NewNamed(typeName, structure, nil)
	pkg.Scope().Insert(typeName)
	resolved, err := Resolve(set, []*types.Package{pkg})
	if err != nil {
		t.Fatal(err)
	}
	for field, want := range map[*types.Var]FieldState{next: FieldNilable, name: FieldNonNil} {
		if got, found := resolved.Field(NewFieldOwners(), field); !found || got != want {
			t.Errorf("Field(%s) = %v, %t, want %v", field.Name(), got, found, want)
		}
	}
	if _, found := resolved.Field(NewFieldOwners(), other); found {
		t.Error("an undeclared field resolved")
	}
	missing, err := ParseFiles(
		[]File{
			{
				Path: "c.toml",
				Bytes: []byte(
					"version = 1\n[[fields]]\nsymbol = \"example.com/project/config.Config.Gone\"\nstate = \"nilable\"\n",
				),
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Resolve(missing, []*types.Package{pkg}); err == nil {
		t.Error("a field missing from its loaded package resolved")
	}
	// A field that cannot be nil, and one field declared both ways through
	// a defined type sharing its struct, are rejected.
	counter := types.NewField(token.NoPos, pkg, "Count", types.Typ[types.Int], false)
	other2 := types.NewTypeName(token.NoPos, pkg, "Counted", nil)
	types.NewNamed(other2, types.NewStruct([]*types.Var{counter}, nil), nil)
	pkg.Scope().Insert(other2)
	alias := types.NewTypeName(token.NoPos, pkg, "Alias", nil)
	types.NewNamed(alias, structure, nil)
	pkg.Scope().Insert(alias)
	for name, input := range
		map[string]string{
			"not nil-capable": "version = 1\n[[fields]]\nsymbol = \"example.com/project/config.Counted.Count\"\nstate = \"nilable\"\n",
			"conflicting": "version = 1\n[[fields]]\nsymbol = \"example.com/project/config.Config.Next\"\nstate = \"nilable\"\n[[fields]]\nsymbol = \"example.com/project/config.Alias.Next\"\nstate = \"non-nil\"\n",
		} {
		set, err := ParseFiles([]File{{Path: "c.toml", Bytes: []byte(input)}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Resolve(set, []*types.Package{pkg}); err == nil {
			t.Errorf("%s: resolved without an error", name)
		}
	}
	// A field from another type-check of the package finds its declaration.
	copyPkg := types.NewPackage("example.com/project/config", "config")
	copyNext := types.NewField(token.NoPos, copyPkg, "Next", pointer, false)
	copyName := types.NewTypeName(token.NoPos, copyPkg, "Config", nil)
	copyStruct := types.NewStruct([]*types.Var{copyNext}, nil)
	types.NewNamed(copyName, copyStruct, nil)
	copyPkg.Scope().Insert(copyName)
	// A test copy may add a defined type sharing the struct, named so it
	// comes first; the field still finds Config's declaration.
	added := types.NewTypeName(token.NoPos, copyPkg, "AAdded", nil)
	types.NewNamed(added, copyStruct, nil)
	copyPkg.Scope().Insert(added)
	if got, found := resolved.Field(NewFieldOwners(), copyNext); !found || got != FieldNilable {
		t.Errorf("Field(copy of Next) = %v, %t, want nilable", got, found)
	}
}

// TestFieldLookupKeepsNoPackage checks that Resolved remembers nothing
// about the packages it is asked about, so a lookup through facts cloned
// across editor reloads keeps no earlier package copy alive, and that a
// struct type only one copy of a package declares, as a test copy's,
// resolves (DEVELOP-7093).
func TestFieldLookupKeepsNoPackage(t *testing.T) {
	const contract = "version = 1\n[[fields]]\nsymbol = \"example.com/p.Config.Next\"\nstate = \"nilable\"\n" +
		"[[fields]]\nsymbol = \"example.com/p.TestOnly.Next\"\nstate = \"nilable\"\n"
	set, err := ParseFiles([]File{{Path: "c.toml", Bytes: []byte(contract)}})
	if err != nil {
		t.Fatal(err)
	}
	build := func(names ...string) (*types.Package, []*types.Var) {
		pkg := types.NewPackage("example.com/p", "p")
		var fields []*types.Var
		for _, name := range names {
			field := types.NewField(
				token.NoPos,
				pkg,
				"Next",
				types.NewPointer(types.Typ[types.Int]),
				false,
			)
			typeName := types.NewTypeName(token.NoPos, pkg, name, nil)
			types.NewNamed(typeName, types.NewStruct([]*types.Var{field}, nil), nil)
			pkg.Scope().Insert(typeName)
			fields = append(fields, field)
		}
		return pkg, fields
	}
	ordinary, _ := build("Config")
	testCopy, _ := build("Config", "TestOnly")
	resolved, err := Resolve(set, []*types.Package{ordinary, testCopy})
	if err != nil {
		t.Fatalf("a test-only struct type did not resolve: %v", err)
	}
	var edited weak.Pointer[types.Package]
	func() {
		pkg, fields := build("Config")
		edited = weak.Make(pkg)
		if _, found := resolved.Field(NewFieldOwners(), fields[0]); !found {
			t.Error("the edited copy's field found no declaration")
		}
	}()
	released := false
	for range 20 {
		runtime.GC()
		if edited.Value() == nil {
			released = true
			break
		}
	}
	// resolved stays alive past the collections, as cloned facts are.
	runtime.KeepAlive(resolved)
	if !released {
		t.Error("a looked-up package copy stayed reachable from Resolved")
	}
}

// TestFieldConflictAcrossCopies checks that two field declarations naming
// one field fail even when only a test copy of the package declares one
// of the owning types, as a defined type sharing another's struct
// (DEVELOP-7390).
func TestFieldConflictAcrossCopies(t *testing.T) {
	t.Parallel()

	const contract = "version = 1\n[[fields]]\nsymbol = \"example.com/p.Config.Next\"\nstate = \"nilable\"\n" +
		"[[fields]]\nsymbol = \"example.com/p.Alias.Next\"\nstate = \"non-nil\"\n"
	set, err := ParseFiles([]File{{Path: "c.toml", Bytes: []byte(contract)}})
	if err != nil {
		t.Fatal(err)
	}
	build := func(names ...string) *types.Package {
		pkg := types.NewPackage("example.com/p", "p")
		field := types.NewField(
			token.NoPos,
			pkg,
			"Next",
			types.NewPointer(types.Typ[types.Int]),
			false,
		)
		structure := types.NewStruct([]*types.Var{field}, nil)
		for _, name := range names {
			typeName := types.NewTypeName(token.NoPos, pkg, name, nil)
			types.NewNamed(typeName, structure, nil)
			pkg.Scope().Insert(typeName)
		}
		return pkg
	}
	ordinary := build("Config")
	testCopy := build("Config", "Alias")
	for name, packages := range
		map[string][]*types.Package{
			"ordinary first": {ordinary, testCopy},
			"test copy first": {testCopy, ordinary},
		} {
		_, err := Resolve(set, packages)
		const want = `c.toml: field 1: field "example.com/p.Config.Next" is declared both nilable and non-nil`
		if err == nil || err.Error() != want {
			t.Errorf("%s: Resolve error = %v, want %s", name, err, want)
		}
	}
}

// TestNonNilBeside checks the non-nil-beside contract form (DEVELOP-7123):
// a result is non-nil whenever the function returns a named sentinel error
// in an error result. It parses, joins the canonical identity, rejects bad
// entries, validates against the signature and resolves the sentinel.
func TestNonNilBeside(t *testing.T) {
	t.Parallel()

	declaration := func(entries string) string {
		return "version = 1\n[[functions]]\nsymbol = \"example.com/p.Mutate\"\nnon-nil-beside = [" +
			entries +
			"]\n"
	}
	const rejected = `{ result = 0, error = 1, sentinel = "example.com/p.ErrRejected" }`
	const other = `{ result = 0, error = 1, sentinel = "example.com/p.ErrOther" }`
	parse := func(input string) Set {
		t.Helper()
		set, err := ParseFiles([]File{{Path: "c.toml", Bytes: []byte(input)}})
		if err != nil {
			t.Fatal(err)
		}
		return set
	}
	set := parse(declaration(rejected))
	functions := set.Functions()
	if len(functions) != 1 ||
		!reflect.DeepEqual(
			functions[0].NonNilBeside,
			[]SentinelRelation{
				{Result: 0, Error: 1, Sentinel: "example.com/p.ErrRejected"},
			},
		) {
		t.Fatalf("functions = %+v", functions)
	}
	plain := parse(
		"version = 1\n[[functions]]\nsymbol = \"example.com/p.Mutate\"\nnoreturn = true\n",
	)
	if bytes.Equal(set.CanonicalBytes(), plain.CanonicalBytes()) {
		t.Error("non-nil-beside does not change the canonical identity")
	}
	if bytes.Equal(set.CanonicalBytes(), parse(declaration(other)).CanonicalBytes()) {
		t.Error("another sentinel keeps the canonical identity")
	}
	if !bytes.Equal(
		parse(declaration(rejected + ", " + other)).CanonicalBytes(),
		parse(declaration(other + ", " + rejected)).CanonicalBytes(),
	) {
		t.Error("the order of relations changes the canonical identity")
	}
	for name, input := range
		map[string]string{
			"same index": declaration(
				`{ result = 1, error = 1, sentinel = "example.com/p.ErrRejected" }`,
			),
			"bad sentinel": declaration(`{ result = 0, error = 1, sentinel = "" }`),
			"duplicate": declaration(rejected + ", " + rejected),
			"nil beside every error": declaration(rejected) +
				"nil-error = [{ value = 0, error = 1, when-error-non-nil = \"nil\" }]\n",
		} {
		if _, err := ParseFiles([]File{{Path: "c.toml", Bytes: []byte(input)}});
			err == nil {
			t.Errorf("%s: parsed without an error", name)
		}
	}

	errorType := types.Universe.Lookup("error").Type()
	build := func(
		result types.Type,
		second types.Type,
		sentinel types.Type,
		complete bool,
	) *types.Package {
		pkg := types.NewPackage("example.com/p", "p")
		signature := types.NewSignatureType(
			nil,
			nil,
			nil,
			nil,
			types.NewTuple(
				types.NewVar(token.NoPos, pkg, "", result),
				types.NewVar(token.NoPos, pkg, "", second),
			),
			false,
		)
		pkg.Scope().Insert(types.NewFunc(token.NoPos, pkg, "Mutate", signature))
		if sentinel != nil {
			pkg.Scope().Insert(types.NewVar(token.NoPos, pkg, "ErrRejected", sentinel))
		}
		if complete {
			pkg.MarkComplete()
		}
		return pkg
	}
	pointer := types.NewPointer(types.Typ[types.Int])
	if _, err := Resolve(set, []*types.Package{build(pointer, errorType, errorType, true)});
		err != nil {
		t.Fatalf("a valid declaration did not resolve: %v", err)
	}
	// An incomplete copy without the sentinel, as export data fills one
	// only as far as another package's API needs, defers it.
	if _, err := Resolve(set, []*types.Package{build(pointer, errorType, nil, false)});
		err != nil {
		t.Errorf("an incomplete package without the sentinel did not defer it: %v", err)
	}
	for name, test := range
		map[string]struct {
			pkg *types.Package
			message string
		}{
			"result not nil-capable": {
				build(types.Typ[types.Int], errorType, errorType, true),
				"not nil-capable",
			},
			"error not an error": {
				build(pointer, types.Typ[types.Int], errorType, true),
				"is not an error",
			},
			"sentinel missing": {
				build(pointer, errorType, nil, true),
				"does not resolve to a package variable",
			},
			"sentinel not an error": {
				build(pointer, errorType, types.Typ[types.Int], true),
				`sentinel "example.com/p.ErrRejected" is not an error`,
			},
		} {
		_, err := Resolve(set, []*types.Package{test.pkg})
		if err == nil || !strings.Contains(err.Error(), test.message) {
			t.Errorf(
				"%s: Resolve error %v, want one containing %q",
				name,
				err,
				test.message,
			)
		}
	}
}

// TestResolvedMergeKeepsFieldDeclarations checks that merging the
// declarations resolved against two loads keeps the field declarations
// either resolved, as an effect layer's load adds to the roots'
// (DEVELOP-7388).
func TestResolvedMergeKeepsFieldDeclarations(t *testing.T) {
	const contract = "version = 1\n[[fields]]\nsymbol = \"example.com/layer.T.Next\"\nstate = \"nilable\"\n"
	set, err := ParseFiles([]File{{Path: "c.toml", Bytes: []byte(contract)}})
	if err != nil {
		t.Fatal(err)
	}
	pkg := types.NewPackage("example.com/layer", "layer")
	next := types.NewField(
		token.NoPos,
		pkg,
		"Next",
		types.NewPointer(types.Typ[types.Int]),
		false,
	)
	typeName := types.NewTypeName(token.NoPos, pkg, "T", nil)
	types.NewNamed(typeName, types.NewStruct([]*types.Var{next}, nil), nil)
	pkg.Scope().Insert(typeName)
	roots, err := Resolve(set, nil)
	if err != nil {
		t.Fatal(err)
	}
	layer, err := Resolve(set, []*types.Package{pkg})
	if err != nil {
		t.Fatal(err)
	}
	if _, found := roots.Field(NewFieldOwners(), next); found {
		t.Fatal("the roots' resolution found a field of a package it did not load")
	}
	if state, found := roots.Merge(layer).Field(NewFieldOwners(), next);
		!found || state != FieldNilable {
		t.Errorf("merged Field(Next) = %v, %t, want nilable", state, found)
	}
}

// TestFieldOwnersWalkEachPackageOnce checks that one run's field owner
// index walks a declaring package's scope once, however many of its fields
// are looked up, and that a package without declarations is never walked
// (DEVELOP-7389).
func TestFieldOwnersWalkEachPackageOnce(t *testing.T) {
	t.Parallel()

	const contract = "version = 1\n[[fields]]\nsymbol = \"example.com/p.Config.Next\"\nstate = \"nilable\"\n" +
		"[[fields]]\nsymbol = \"example.com/p.Config.Name\"\nstate = \"non-nil\"\n"
	set, err := ParseFiles([]File{{Path: "c.toml", Bytes: []byte(contract)}})
	if err != nil {
		t.Fatal(err)
	}
	pointer := types.NewPointer(types.Typ[types.Int])
	pkg := types.NewPackage("example.com/p", "p")
	next := types.NewField(token.NoPos, pkg, "Next", pointer, false)
	name := types.NewField(token.NoPos, pkg, "Name", pointer, false)
	typeName := types.NewTypeName(token.NoPos, pkg, "Config", nil)
	types.NewNamed(typeName, types.NewStruct([]*types.Var{next, name}, nil), nil)
	pkg.Scope().Insert(typeName)
	elsewhere := types.NewPackage("example.com/q", "q")
	plain := types.NewField(token.NoPos, elsewhere, "Next", pointer, false)
	resolved, err := Resolve(set, []*types.Package{pkg})
	if err != nil {
		t.Fatal(err)
	}
	owners := NewFieldOwners()
	for field, want := range map[*types.Var]FieldState{next: FieldNilable, name: FieldNonNil} {
		if got, found := resolved.Field(owners, field); !found || got != want {
			t.Errorf("Field(%s) = %v, %t, want %v", field.Name(), got, found, want)
		}
	}
	if _, found := resolved.Field(owners, plain); found {
		t.Error("a field of a package without declarations resolved")
	}
	if owners.Walks() != 1 {
		t.Errorf(
			"two fields of one package walked its scope %d times, want 1",
			owners.Walks(),
		)
	}
}

// checkFieldPackages type-checks one source per package path, in order,
// each importing the earlier ones.
func checkFieldPackages(t *testing.T, sources [][2]string) []*types.Package {
	t.Helper()
	fileSet := token.NewFileSet()
	checked := make(map[string]*types.Package)
	result := make([]*types.Package, 0, len(sources))
	for _, source := range sources {
		file, err := parser.ParseFile(fileSet, source[0] + "/x.go", source[1], 0)
		if err != nil {
			t.Fatal(err)
		}
		config := &types.Config{
			Importer: importerFunc(
				func(path string) (*types.Package, error) {
					return checked[path], nil
				},
			),
		}
		package_, err := config.Check(source[0], fileSet, []*ast.File{file}, nil)
		if err != nil {
			t.Fatal(err)
		}
		checked[source[0]] = package_
		result = append(result, package_)
	}
	return result
}

type importerFunc func(string) (*types.Package, error)

func (f importerFunc) Import(path string) (*types.Package, error) {
	return f(path)
}

func fieldContract(t *testing.T, symbol string) Set {
	t.Helper()
	set, err := ParseFiles(
		[]File{
			{
				Path: "c.toml",
				Bytes: []byte(
					"version = 1\n[[fields]]\nsymbol = \"" +
						symbol +
						"\"\nstate = \"non-nil\"\n",
				),
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return set
}

// structField returns field name of the named type name's struct.
func structField(package_ *types.Package, name, field string) *types.Var {
	structure := package_.Scope().Lookup(name).Type().Underlying().(*types.Struct)
	for index := range structure.NumFields() {
		if structure.Field(index).Name() == field {
			return structure.Field(index)
		}
	}
	return nil
}

func TestFieldDeclarationsApplyToInstantiatedGenericTypes(t *testing.T) {
	t.Parallel()

	const path = "example.com/project/config"
	for _, definition := range []string{"type A G[int]", "type A = G[int]"} {
		packages := checkFieldPackages(
			t,
			[][2]string{
				{
					path,
					"package config\ntype G[T any] struct{ Next *T }\n" +
						definition +
						"\ntype B G[string]\nvar Direct G[int]\n",
				},
			},
		)
		resolved, err := Resolve(fieldContract(t, path + ".A.Next"), packages)
		if err != nil {
			t.Fatalf("%s: %v", definition, err)
		}
		config := packages[0]
		direct := config.Scope().Lookup("Direct").Type().Underlying().(*types.Struct).Field(
			0,
		)
		for name, test := range
			map[string]struct {
				field *types.Var
				declared bool
			}{
				"A.Next": {structField(config, "A", "Next"), true},
				// G[int] is A's struct, so a read through it is declared too.
				"G[int].Next": {direct, true},
				"B.Next": {structField(config, "B", "Next"), false},
				"G.Next": {structField(config, "G", "Next"), false},
			} {
			if _, declared := resolved.Field(NewFieldOwners(), test.field);
				declared != test.declared {
				t.Errorf(
					"%s: %s declared = %t, want %t",
					definition,
					name,
					declared,
					test.declared,
				)
			}
		}
	}
}

func TestFieldDeclarationsOnAGenericTypeApplyToItsInstances(t *testing.T) {
	t.Parallel()

	const path = "example.com/project/config"
	packages := checkFieldPackages(
		t,
		[][2]string{
			{path, "package config\ntype G[T any] struct{ Next *T }\ntype A G[int]\n"},
		},
	)
	resolved, err := Resolve(fieldContract(t, path + ".G.Next"), packages)
	if err != nil {
		t.Fatal(err)
	}
	if _, declared := resolved.Field(NewFieldOwners(), structField(packages[0], "A", "Next"));
		!declared {
		t.Error("a declaration on G does not cover the field of an instance")
	}
}

func TestFieldDeclarationsRejectFieldsOfAnotherPackage(t *testing.T) {
	t.Parallel()

	for _, definition := range
		[]string{"type A lib.G[int]", "type A lib.Config", "type A = lib.Config"} {
		packages := checkFieldPackages(
			t,
			[][2]string{
				{
					"example.com/project/lib",
					"package lib\ntype G[T any] struct{ Next *T }\ntype Config struct{ Next *Config }\n",
				},
				{
					"example.com/project/app",
					"package app\nimport \"example.com/project/lib\"\n" +
						definition +
						"\n",
				},
			},
		)
		_, err := Resolve(fieldContract(t, "example.com/project/app.A.Next"), packages)
		if err == nil || !strings.Contains(err.Error(), "example.com/project/lib") {
			t.Errorf(
				"%s: Resolve() error = %v, want one naming the field's package",
				definition,
				err,
			)
		}
	}
}

func TestFieldDeclarationsRejectInstancesOverTheirOwnTypeParameters(t *testing.T) {
	t.Parallel()

	const path = "example.com/project/config"
	for definition, rejected := range
		map[string]bool{
			"type A[T any] G[T]": true,
			"type A[T any] = G[T]": true,
			// The instance is fixed, so A's field is the same in every A.
			"type A[T any] G[int]": false,
		} {
		packages := checkFieldPackages(
			t,
			[][2]string{
				{
					path,
					"package config\ntype G[T any] struct{ Next *T }\n" +
						definition +
						"\n",
				},
			},
		)
		resolved, err := Resolve(fieldContract(t, path + ".A.Next"), packages)
		if (err != nil) != rejected {
			t.Errorf(
				"%s: Resolve() error = %v, want rejected %t",
				definition,
				err,
				rejected,
			)
			continue
		}
		if err != nil && !strings.Contains(err.Error(), path + ".G.Next") {
			t.Errorf(
				"%s: Resolve() error = %v, want it to name G.Next",
				definition,
				err,
			)
		}
		if err == nil {
			if _, declared := resolved.Field(
				NewFieldOwners(),
				structField(packages[0], "A", "Next"),
			);
				!declared {
				t.Errorf("%s: the declaration does not apply", definition)
			}
		}
	}
}

func TestFieldDeclarationsOnAGenericAndItsInstanceMustAgree(t *testing.T) {
	t.Parallel()

	const path = "example.com/project/config"
	packages := checkFieldPackages(
		t,
		[][2]string{
			{
				path,
				"package config\ntype G[T any] struct{ Next *T }\ntype A G[int]\ntype B G[string]\n",
			},
		},
	)
	for _, order := range [][2]string{{"G", "A"}, {"A", "G"}} {
		set, err := ParseFiles(
			[]File{
				{
					Path: "c.toml",
					Bytes: []byte(
						"version = 1\n[[fields]]\nsymbol = \"" +
							path +
							"." +
							order[0] +
							".Next\"\nstate = \"nilable\"\n" +
							"[[fields]]\nsymbol = \"" +
							path +
							"." +
							order[1] +
							".Next\"\nstate = \"non-nil\"\n",
					),
				},
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Resolve(set, packages);
			err == nil || !strings.Contains(err.Error(), "both nilable and non-nil") {
			t.Errorf(
				"%s then %s: Resolve() error = %v, want a conflict",
				order[0],
				order[1],
				err,
			)
		}
	}
	// Two instances may differ.
	set, err := ParseFiles(
		[]File{
			{
				Path: "c.toml",
				Bytes: []byte(
					"version = 1\n[[fields]]\nsymbol = \"" +
						path +
						".A.Next\"\nstate = \"nilable\"\n" +
						"[[fields]]\nsymbol = \"" +
						path +
						".B.Next\"\nstate = \"non-nil\"\n",
				),
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Resolve(set, packages); err != nil {
		t.Errorf("declarations on two instances: %v", err)
	}
}

func TestMentionsTypeParameterFollowsEveryTypeForm(t *testing.T) {
	t.Parallel()

	packages := checkFieldPackages(
		t,
		[][2]string{
			{
				"example.com/project/config",
				"package config\ntype G[T any] struct{ Next *T }\ntype N int\n" +
					"type L[T any] = *T\ntype M = int\n" +
					"type H[T comparable] struct{ a *T; aa L[T]; ab []L[T]; b []T; c [2]T; d chan T; e map[T]int; f map[int]T; g G[T]; " +
					"h func(T); i func() T; j struct{ x T }; k interface{ M(T) }; l int; m G[int]; n N; " +
					"o func(); p struct{ x int }; q interface{ M() }; r L[int]; s M }\n",
			},
		},
	)
	structure := packages[0].Scope().Lookup("H").Type().Underlying().(*types.Struct)
	for index := range structure.NumFields() {
		field := structure.Field(index)
		want := field.Name() < "l"
		if got := mentionsTypeParameter(field.Type()); got != want {
			t.Errorf(
				"%s %s mentions a type parameter = %t, want %t",
				field.Name(),
				field.Type(),
				got,
				want,
			)
		}
	}
}

func TestInstanceFieldErrorWithoutAnOwner(t *testing.T) {
	t.Parallel()

	package_ := types.NewPackage("example.com/project/config", "config")
	field := types.NewField(token.NoPos, package_, "Next", types.Typ[types.Int], false)
	err := instanceFieldError(Field{Symbol: "example.com/project/config.A.Next"}, field)
	if err == nil || !strings.Contains(err.Error(), "no type of package") {
		t.Errorf("instanceFieldError() = %v", err)
	}
}

// TestResolveBindsInterfaceMethods checks that a contract naming a method
// an interface declares resolves to that method, as library models do, and
// that one naming it through an embedding interface or a type defined from
// the interface is rejected with the declaring interface named, alike from
// source and from export data, which copies a defined type's methods
// (DEVELOP-7019).
func TestResolveBindsInterfaceMethods(t *testing.T) {
	t.Parallel()

	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(
		fileSet,
		"p.go",
		"package p\n\ntype Again TB\n\ntype TB interface {\n\tFailNow()\n\tValue() *int\n}\n\ntype Later TB\n\ntype Wide interface {\n\tTB\n\tOther()\n}\n",
		0,
	)
	if err != nil {
		t.Fatal(err)
	}
	source, err := new(types.Config).Check("example.com/p", fileSet, []*ast.File{file}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var exported bytes.Buffer
	if err := gcexportdata.Write(&exported, fileSet, source); err != nil {
		t.Fatal(err)
	}
	imported, err := gcexportdata.Read(
		&exported,
		token.NewFileSet(),
		make(map[string]*types.Package),
		source.Path(),
	)
	if err != nil {
		t.Fatal(err)
	}
	for _, loaded := range
		[]struct {
			name string
			package_ *types.Package
		}{{name: "source", package_: source}, {name: "export data", package_: imported}} {
		t.Run(
			loaded.name,
			func(t *testing.T) {
				t.Parallel()

				resolved, err := Resolve(
					interfaceContract(
						t,
						"example.com/p.TB.FailNow",
						"returns = true",
					),
					[]*types.Package{loaded.package_},
				)
				if err != nil {
					t.Fatalf("Resolve(interface method) error = %v", err)
				}
				declared := loaded.package_.Scope().Lookup("TB").Type().Underlying().(*types.Interface)
				var failNow *types.Func
				for index := range declared.NumExplicitMethods() {
					if method := declared.ExplicitMethod(index);
						method.Name() == "FailNow" {
						failNow = method
					}
				}
				if contract, found := resolved.Lookup(failNow);
					!found || !contract.Returns {
					t.Fatalf(
						"Lookup(TB.FailNow) = %+v, %t, want the returns contract",
						contract,
						found,
					)
				}
				for _, symbol := range
					[]string{
						"example.com/p.Again.FailNow",
						"example.com/p.Later.FailNow",
						"example.com/p.Wide.FailNow",
					} {
					_, err := Resolve(
						interfaceContract(t, symbol, "returns = true"),
						[]*types.Package{loaded.package_},
					)
					if err == nil ||
						!strings.Contains(
							err.Error(),
							`interface "example.com/p.TB" declares; name it through "example.com/p.TB.FailNow"`,
						) {
						t.Errorf(
							"Resolve(%s) error = %v, want the declaring interface",
							symbol,
							err,
						)
					}
				}
				if _, err := Resolve(
					interfaceContract(
						t,
						"example.com/p.Wide.Other",
						"returns = true",
					),
					[]*types.Package{loaded.package_},
				);
					err != nil {
					t.Errorf("Resolve(Wide.Other) error = %v", err)
				}
			},
		)
	}
}

// TestResolveRejectsStaticEffectsOnInterfaceMethods checks that an
// interface method contract may not state an effect that rules read only
// from a statically resolved callee, which a call through the interface
// never has, while noreturn, returns and nilability still bind
// (DEVELOP-7019).
func TestResolveRejectsStaticEffectsOnInterfaceMethods(t *testing.T) {
	t.Parallel()

	package_ := checkFieldPackages(
		t,
		[][2]string{
			{
				"example.com/p",
				"package p\n\ntype C interface{ Close() error }\n\ntype Store interface {\n\tOpen(c C) (C, error)\n}\n",
			},
		},
	)[0]
	symbol := "example.com/p.Store.Open"
	for field, effect := range
		map[string]string{
			"blocking": "blocking = true",
			"must-use": "must-use = [0]",
			"closes": "closes = [0]",
			"takes-ownership": "takes-ownership = [0]",
			"completes-transaction": "completes-transaction = [0]",
			"invokes-cancellation": "invokes-cancellation = [0]",
			"returns-alias": "returns-alias = [{ result = 0, argument = 0 }]",
			"nil-error": `nil-error = [{ value = 0, error = 1, when-error-nil = "non-nil" }]`,
			"writes-nothing": "writes-nothing = true",
		} {
		_, err := Resolve(interfaceContract(t, symbol, effect), []*types.Package{package_})
		if err == nil ||
			!strings.Contains(
				err.Error(),
				"is an interface method, which " + field + " does not apply to",
			) {
			t.Errorf("Resolve(%s) error = %v, want %s rejected", effect, err, field)
		}
	}
	for _, effect := range
		[]string{
			"noreturn = true",
			"returns = true",
			`nil-results = [{ result = 0, state = "may-nil" }]`,
			"requires-non-nil = [0]",
		} {
		if _, err := Resolve(
			interfaceContract(t, symbol, effect),
			[]*types.Package{package_},
		);
			err != nil {
			t.Errorf("Resolve(%s) error = %v", effect, err)
		}
	}
}

func interfaceContract(t *testing.T, symbol string, effect string) Set {
	t.Helper()
	set, err := ParseFiles(
		[]File{
			{
				Path: "c.toml",
				Bytes: []byte(
					"version = 1\n[[functions]]\nsymbol = \"" +
						symbol +
						"\"\n" +
						effect +
						"\n",
				),
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return set
}
