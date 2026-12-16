package models

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"slices"
	"strings"
	"testing"

	"golang.org/x/tools/go/packages"

	"github.com/faustbrian/glippy/internal/contracts"
)

// check type-checks one import-free package from source.
func check(t *testing.T, path, source string) *types.Package {
	t.Helper()
	files := token.NewFileSet()
	file, err := parser.ParseFile(files, path + ".go", source, 0)
	if err != nil {
		t.Fatal(err)
	}
	package_, err := new(types.Config).Check(path, files, []*ast.File{file}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return package_
}

const subSource = `package sub

type URL struct{}

func Parse(s string) (*URL, error) { return nil, nil }

func Join(errs ...error) error { return nil }

type Conn struct{}

func (*Conn) Close() error { return nil }

type Reader interface{ Read(p []byte) (int, error) }

func Count() int { return 0 }

var Out *URL

var Limit int
`

func TestResolveSelectsAndBindsEntries(t *testing.T) {
	t.Parallel()

	library := parse(t, stdFile)
	sub := check(t, "lib/sub", subSource)
	resolved := library.Resolve(
		Environment{
			GoVersion: "go1.27.4",
			Packages: []Package{{Types: sub, Standard: true}},
		},
	)
	lookup := func(name string) *types.Func {
		names := strings.Split(name, ".")
		if len(names) == 1 {
			return sub.Scope().Lookup(name).(*types.Func)
		}
		named := sub.Scope().Lookup(names[0]).Type().(*types.Named)
		if declared, isInterface := named.Underlying().(*types.Interface); isInterface {
			return declared.ExplicitMethod(0)
		}
		return named.Method(0)
	}
	for _, name := range []string{"Parse", "Join", "Conn.Close", "Reader.Read"} {
		if _, found := resolved.Function(lookup(name)); !found {
			t.Errorf("Function(%s) not resolved", name)
		}
	}
	if _, found := resolved.Function(lookup("Count")); found {
		t.Error("Count resolved although its int result is not nil-capable")
	}
	if _, found := resolved.Global(sub.Scope().Lookup("Out").(*types.Var)); !found {
		t.Error("Global(Out) not resolved")
	}
	if _, found := resolved.Global(sub.Scope().Lookup("Limit").(*types.Var)); found {
		t.Error("Global(Limit) resolved although int is not nil-capable")
	}
	// Missing, Count and Limit are skipped; lib/other is not loaded.
	want := Statistics{SkippedEntries: 3, Deferred: 1}
	if got := resolved.Statistics(); got != want {
		t.Fatalf("Statistics() = %+v, want %+v", got, want)
	}
	if resolved.Len() != 5 {
		t.Fatalf("Len() = %d, want 5", resolved.Len())
	}
	// Another load of the same package finds the same entries.
	reloaded := check(t, "lib/sub", subSource)
	if _, found := resolved.Function(reloaded.Scope().Lookup("Parse").(*types.Func)); !found {
		t.Fatal("Function() did not find the entry from another load")
	}

	outside := library.Resolve(
		Environment{
			GoVersion: "go1.21.0",
			Packages: []Package{{Types: sub, Standard: true}},
		},
	)
	if outside.Len() != 0 || outside.Statistics() != (Statistics{SkippedFiles: 1}) {
		t.Fatalf(
			"Resolve() outside the go range = %d entries, %+v",
			outside.Len(),
			outside.Statistics(),
		)
	}
	notStandard := library.Resolve(
		Environment{GoVersion: "go1.27.4", Packages: []Package{{Types: sub}}},
	)
	if notStandard.Len() != 0 || notStandard.Statistics() != (Statistics{}) {
		t.Fatalf(
			"Resolve() applied the std file to a module package: %+v",
			notStandard.Statistics(),
		)
	}
}

func TestResolveSelectsThirdPartyFilesByModuleVersion(t *testing.T) {
	t.Parallel()

	library := parse(
		t,
		`schema = 1
module = "example.com/lib"
versions = ">=1.8.0, <2.0.0"

[[functions]]
symbol = "example.com/lib/assert.NotNil"
true-only-if = [{ param = 1, state = "non-nil" }]
assumes-only-if = [{ param = 1, state = "non-nil" }]

[[functions]]
symbol = "example.com/lib/assert.Equal"
true-only-if = [{ param = 1, state = "non-nil" }]
`,
	)
	assert := check(
		t,
		"example.com/lib/assert",
		`package assert

type T interface{ Errorf(string, ...any) }

func NotNil(t T, object any, rest ...any) bool { return true }

func Equal(t T, expected, actual any) {}
`,
	)
	notNil := assert.Scope().Lookup("NotNil").(*types.Func)
	for _, test := range
		[]struct {
			version string
			found bool
			statistics Statistics
		}{
			// Equal is skipped: true-only-if needs a bool result.
			{"v1.9.0", true, Statistics{SkippedEntries: 1}},
			{"v2.0.0", false, Statistics{SkippedFiles: 1}},
			{"", false, Statistics{SkippedFiles: 1}},
		} {
		resolved := library.Resolve(
			Environment{
				GoVersion: "go1.27.4",
				Packages: []Package{
					{
						Types: assert,
						Module: "example.com/lib",
						Version: test.version,
					},
				},
			},
		)
		if _, found := resolved.Function(notNil);
			found != test.found || resolved.Statistics() != test.statistics {
			t.Errorf(
				"version %q: found %t with %+v, want %t with %+v",
				test.version,
				found,
				resolved.Statistics(),
				test.found,
				test.statistics,
			)
		}
	}
	otherModule := library.Resolve(
		Environment{
			Packages: []Package{
				{Types: assert, Module: "example.com/fork", Version: "v1.9.0"},
			},
		},
	)
	if otherModule.Len() != 0 || otherModule.Statistics() != (Statistics{}) {
		t.Fatalf(
			"Resolve() applied a file to another module: %+v",
			otherModule.Statistics(),
		)
	}
}

func TestLookupAppliesContractBeforeModel(t *testing.T) {
	t.Parallel()

	source := `package sub

type Store struct{}

func (*Store) Lookup(key *string, fallback *string) (*string, *string, error) { return nil, nil, nil }
`
	sub := check(t, "lib/sub", source)
	method := sub.Scope().Lookup("Store").Type().(*types.Named).Method(0)
	library := parse(
		t,
		`schema = 1
module = "std"
go = ">=1.22"
writes-nothing = true

[[functions]]
symbol = "lib/sub.Store.Lookup"
nil-error = [{ value = 0, error = 2, when-error-nil = "non-nil" }]
nil-results = [{ result = 1, state = "non-nil" }]
requires-non-nil = [0, 1]
returns-only-if = [{ param = 0, state = "non-nil" }]
receiver-requires-non-nil = true
`,
	)
	modelSet := library.Resolve(
		Environment{
			GoVersion: "go1.27.4",
			Packages: []Package{{Types: sub, Standard: true}},
		},
	)
	contractFiles, err := contracts.ParseFiles(
		[]contracts.File{
			{
				Path: "c.toml",
				Bytes: []byte(
					`version = 1
[[functions]]
symbol = "lib/sub.Store.Lookup"
nil-results = [{ result = 0, state = "may-nil" }]
assumes-only-if = [{ param = 0, state = "nil" }]
noreturn = true
`,
				),
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	contractSet, err := contracts.Resolve(contractFiles, []*types.Package{sub})
	if err != nil {
		t.Fatal(err)
	}
	declared := Lookup(contractSet, modelSet, method)
	if result, _ := declared.Result(0);
		result.Origin != FromContract ||
			result.State == nil ||
			result.State.State != contracts.ResultMayNil ||
			len(result.NilError) != 0 {
		t.Errorf("Result(0) = %+v, want the contract's may-nil", result)
	}
	if result, _ := declared.Result(1);
		result.Origin != FromModel || result.State.State != contracts.ResultNonNil {
		t.Errorf("Result(1) = %+v, want the model's non-nil", result)
	}
	if _, found := declared.Result(2); found {
		t.Error("Result(2) declared although nothing names it")
	}
	// The contract names parameter 0, so the model's demand and
	// returns-only-if on it are replaced, not merged.
	param0, _ := declared.Param(0)
	if param0.Origin != FromContract ||
		param0.RequiresNonNil ||
		param0.ReturnsOnlyIf != nil ||
		len(param0.AssumesOnlyIf) != 1 ||
		param0.AssumesOnlyIf[0].State != contracts.ConditionNil {
		t.Errorf("Param(0) = %+v, want only the contract's assumes-only-if", param0)
	}
	if param1, _ := declared.Param(1); param1.Origin != FromModel || !param1.RequiresNonNil {
		t.Errorf("Param(1) = %+v, want the model's demand", param1)
	}
	if receiver, _ := declared.Param(-1);
		receiver.Origin != FromModel || !receiver.RequiresNonNil {
		t.Errorf("Param(-1) = %+v, want the model's receiver demand", receiver)
	}
	if !declared.NoReturn || declared.NoReturnOrigin != FromContract {
		t.Error("NoReturn not taken from the contract")
	}
	// The model file's writes-nothing holds although the contract, which
	// cannot retract it, does not state it.
	if !declared.WritesNothing {
		t.Error("WritesNothing not taken from the model file")
	}
	withoutContract := Lookup(contracts.Resolved{}, modelSet, method)
	if result, _ := withoutContract.Result(0);
		result.Origin != FromModel || len(result.NilError) != 1 {
		t.Errorf("Result(0) without a contract = %+v, want the model's nil-error", result)
	}
	if empty := Lookup(contracts.Resolved{}, Resolved{}, method); !empty.Empty() {
		t.Fatalf("Lookup() with no sources = %+v, want empty", empty)
	}
}

func TestLookupMatchesGenericInstancesAndEveryGuard(t *testing.T) {
	t.Parallel()

	sub := check(
		t,
		"lib/sub",
		`package sub

type Box[T any] struct{ Out *T }

func (*Box[T]) Get() (*T, error, error) { return nil, nil, nil }

var Out *int
`,
	)
	box := sub.Scope().Lookup("Box").Type().(*types.Named)
	instance, err := types.Instantiate(nil, box, []types.Type{types.Typ[types.Int]}, true)
	if err != nil {
		t.Fatal(err)
	}
	method := instance.(*types.Named).Method(0)
	if method == method.Origin() {
		t.Fatal("instantiated method is its own origin; the test would not cover instances")
	}
	modelSet := parse(
		t,
		`schema = 1
module = "std"
go = ">=1.22"

[[functions]]
symbol = "lib/sub.Box.Get"
nil-error = [{ value = 0, error = 1, when-error-nil = "non-nil" }, { value = 0, error = 2, when-error-nil = "non-nil" }]
receiver-requires-non-nil = true

[[globals]]
symbol = "lib/sub.Out"
state = "non-nil"
`,
	).Resolve(
		Environment{
			GoVersion: "go1.27.4",
			Packages: []Package{{Types: sub, Standard: true}},
		},
	)
	contractFiles, err := contracts.ParseFiles(
		[]contracts.File{
			{
				Path: "c.toml",
				Bytes: []byte(
					"version = 1\n[[functions]]\nsymbol = \"lib/sub.Box.Get\"\nnil-results = [{ result = 0, state = \"may-nil\" }]\n",
				),
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	contractSet, err := contracts.Resolve(contractFiles, []*types.Package{sub})
	if err != nil {
		t.Fatal(err)
	}
	if result, _ := Lookup(contractSet, modelSet, method).Result(0);
		result.Origin != FromContract {
		t.Errorf("Result(0) on an instance = %+v, want the contract's entry", result)
	}
	if result, _ := Lookup(contracts.Resolved{}, modelSet, method).Result(0);
		len(result.NilError) != 2 {
		t.Errorf("Result(0) nil-error = %+v, want both guards", result.NilError)
	}
	if _, found := modelSet.Global(sub.Scope().Lookup("Out").(*types.Var)); !found {
		t.Error("Global(Out) not found")
	}
	field := box.Underlying().(*types.Struct).Field(0)
	if _, found := modelSet.Global(field); found {
		t.Error("Global() matched a struct field named like the modeled variable")
	}
}

func TestModuleVersionSkipsDirectoryReplacements(t *testing.T) {
	t.Parallel()

	for _, test := range
		[]struct {
			name string
			module *packages.Module
			version string
		}{
			{
				"required",
				&packages.Module{Path: "example.com/lib", Version: "v1.9.0"},
				"v1.9.0",
			},
			{
				"replaced by a version",
				&packages.Module{
					Path: "example.com/lib",
					Version: "v1.9.0",
					Replace: &packages.Module{
						Path: "example.com/fork",
						Version: "v2.1.0",
					},
				},
				"v2.1.0",
			},
			{
				"replaced by a directory",
				&packages.Module{
					Path: "example.com/lib",
					Version: "v1.9.0",
					Replace: &packages.Module{Path: "../lib"},
				},
				"",
			},
		} {
		path, version := ModuleVersion(test.module)
		if path != "example.com/lib" || version != test.version {
			t.Errorf(
				"%s: ModuleVersion() = %q, %q, want example.com/lib, %q",
				test.name,
				path,
				version,
				test.version,
			)
		}
	}
	if path, version := ModuleVersion(nil); path != "" || version != "" {
		t.Errorf("ModuleVersion(nil) = %q, %q, want empty", path, version)
	}

	library := parse(
		t,
		"schema = 1\nmodule = \"example.com/lib\"\nversions = \">=1.0.0, <2.0.0\"\n\n[[functions]]\nsymbol = \"example.com/lib.F\"\nnoreturn = true\n",
	)
	lib := check(t, "example.com/lib", "package lib\n\nfunc F() {}\n")
	path, version := ModuleVersion(
		&packages.Module{
			Path: "example.com/lib",
			Version: "v1.9.0",
			Replace: &packages.Module{Path: "../lib"},
		},
	)
	resolved := library.Resolve(
		Environment{Packages: []Package{{Types: lib, Module: path, Version: version}}},
	)
	if resolved.Len() != 0 || resolved.Statistics() != (Statistics{SkippedFiles: 1}) {
		t.Fatalf(
			"Resolve() with a directory replacement bound %d entries with %+v",
			resolved.Len(),
			resolved.Statistics(),
		)
	}
}

// TestLookupContractReturnsOverridesModelNoReturn checks that a project
// contract declaring that a call returns retracts the library model's
// noreturn, as for a logger whose fatal hook returns (DEVELOP-7020).
func TestLookupContractReturnsOverridesModelNoReturn(t *testing.T) {
	t.Parallel()

	sub := check(
		t,
		"lib/sub",
		`package sub

type Logger struct{}

func (*Logger) Fatal(message string) {}
`,
	)
	method := sub.Scope().Lookup("Logger").Type().(*types.Named).Method(0)
	library := parse(
		t,
		`schema = 1
module = "std"
go = ">=1.22"

[[functions]]
symbol = "lib/sub.Logger.Fatal"
noreturn = true
`,
	)
	modelSet := library.Resolve(
		Environment{
			GoVersion: "go1.27.4",
			Packages: []Package{{Types: sub, Standard: true}},
		},
	)
	if declared := Lookup(contracts.Resolved{}, modelSet, method); !declared.NoReturn {
		t.Fatal("the model's noreturn does not apply without a contract")
	}
	contractFiles, err := contracts.ParseFiles(
		[]contracts.File{
			{
				Path: "c.toml",
				Bytes: []byte(
					`version = 1
[[functions]]
symbol = "lib/sub.Logger.Fatal"
returns = true
`,
				),
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	contractSet, err := contracts.Resolve(contractFiles, []*types.Package{sub})
	if err != nil {
		t.Fatal(err)
	}
	declared := Lookup(contractSet, modelSet, method)
	if declared.NoReturn || !declared.Returns {
		t.Errorf(
			"Lookup() = %+v, want the contract's returns to retract noreturn",
			declared,
		)
	}
}

// TestLookupContractOverridesInterfaceMethodModel checks that a project
// contract naming an interface method takes precedence over the library
// model entry for it: its returns retracts the model's noreturn and its
// result entry replaces the model's (DEVELOP-7019).
func TestLookupContractOverridesInterfaceMethodModel(t *testing.T) {
	t.Parallel()

	sub := check(
		t,
		"lib/sub",
		`package sub

type TB interface {
	FailNow()
	Value() *int
}
`,
	)
	declared := sub.Scope().Lookup("TB").Type().Underlying().(*types.Interface)
	method := func(name string) *types.Func {
		for index := range declared.NumExplicitMethods() {
			if found := declared.ExplicitMethod(index); found.Name() == name {
				return found
			}
		}
		t.Fatalf("TB has no method %s", name)
		return nil
	}
	library := parse(
		t,
		`schema = 1
module = "std"
go = ">=1.22"

[[functions]]
symbol = "lib/sub.TB.FailNow"
noreturn = true

[[functions]]
symbol = "lib/sub.TB.Value"
nil-results = [{ result = 0, state = "may-nil" }]
`,
	)
	modelSet := library.Resolve(
		Environment{
			GoVersion: "go1.27.4",
			Packages: []Package{{Types: sub, Standard: true}},
		},
	)
	if got := Lookup(contracts.Resolved{}, modelSet, method("FailNow")); !got.NoReturn {
		t.Fatal("the model's noreturn does not apply without a contract")
	}
	contractFiles, err := contracts.ParseFiles(
		[]contracts.File{
			{
				Path: "c.toml",
				Bytes: []byte(
					`version = 1
[[functions]]
symbol = "lib/sub.TB.FailNow"
returns = true

[[functions]]
symbol = "lib/sub.TB.Value"
nil-results = [{ result = 0, state = "non-nil" }]
`,
				),
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	contractSet, err := contracts.Resolve(contractFiles, []*types.Package{sub})
	if err != nil {
		t.Fatal(err)
	}
	if got := Lookup(contractSet, modelSet, method("FailNow")); got.NoReturn || !got.Returns {
		t.Errorf(
			"Lookup(FailNow) = %+v, want the contract's returns to retract noreturn",
			got,
		)
	}
	result, found := Lookup(contractSet, modelSet, method("Value")).Result(0)
	if !found ||
		result.Origin != FromContract ||
		result.State == nil ||
		result.State.State != contracts.ResultNonNil {
		t.Errorf("Lookup(Value) result 0 = %+v, want the contract's non-nil", result)
	}
}

func TestResolveListsStandardNilErrorFunctions(t *testing.T) {
	t.Parallel()

	standard := parse(t, stdFile)
	thirdParty := parse(
		t,
		`schema = 1
module = "example.com/lib"
versions = ">=1.0.0"

[[functions]]
symbol = "example.com/lib/sub.Parse"
nil-error = [{ value = 0, error = 1, when-error-nil = "non-nil" }]
`,
	)
	sub := check(t, "lib/sub", subSource)
	moduleSub := check(t, "example.com/lib/sub", subSource)
	resolved := standard.Resolve(
		Environment{
			GoVersion: "go1.27.4",
			Packages: []Package{{Types: sub, Standard: true}},
		},
	)
	symbols := func(functions []*types.Func) []string {
		names := make([]string, len(functions))
		for index, function := range functions {
			names[index] = FunctionSymbol(function)
		}
		return names
	}
	if got := symbols(resolved.StandardNilErrorFunctions());
		!slices.Equal(got, []string{"lib/sub.Parse"}) {
		t.Fatalf("StandardNilErrorFunctions() = %v, want only lib/sub.Parse", got)
	}
	module := thirdParty.Resolve(
		Environment{
			Packages: []Package{
				{Types: moduleSub, Module: "example.com/lib", Version: "v1.0.0"},
			},
		},
	)
	if _, found := module.Function(moduleSub.Scope().Lookup("Parse").(*types.Func));
		!found || len(module.StandardNilErrorFunctions()) != 0 {
		t.Fatalf(
			"third-party nil-error entry: found %t, standard %v",
			found,
			symbols(module.StandardNilErrorFunctions()),
		)
	}
	reloaded := standard.Resolve(
		Environment{
			GoVersion: "go1.27.4",
			Packages: []Package{
				{Types: check(t, "lib/sub", subSource), Standard: true},
			},
		},
	)
	merged := resolved.Merge(reloaded).Merge(module)
	if got := symbols(merged.StandardNilErrorFunctions());
		!slices.Equal(got, []string{"lib/sub.Parse"}) {
		t.Fatalf("merged StandardNilErrorFunctions() = %v, want lib/sub.Parse once", got)
	}
}

// TestLookupContractReplacesModelMayLeaveNil checks that a contract naming
// a parameter replaces the model's may-leave-nil on it, the way a project
// opts out, and leaves the model's other parameters alone (DEVELOP-7742).
func TestLookupContractReplacesModelMayLeaveNil(t *testing.T) {
	t.Parallel()

	sub := check(
		t,
		"lib/codec",
		"package codec\n\nfunc Decode(data []byte, v any, w any) error { return nil }\n",
	)
	function := sub.Scope().Lookup("Decode").(*types.Func)
	modelSet := parse(
		t,
		`schema = 1
module = "std"
go = ">=1.22"

[[functions]]
symbol = "lib/codec.Decode"
may-leave-nil = [1, 2]
`,
	).Resolve(
		Environment{
			GoVersion: "go1.27.4",
			Packages: []Package{{Types: sub, Standard: true}},
		},
	)
	contractFiles, err := contracts.ParseFiles(
		[]contracts.File{
			{
				Path: "c.toml",
				Bytes: []byte(
					`version = 1
[[functions]]
symbol = "lib/codec.Decode"
nil-error-only-if = [{ param = 1, state = "pointee-non-nil" }]
`,
				),
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	contractSet, err := contracts.Resolve(contractFiles, []*types.Package{sub})
	if err != nil {
		t.Fatal(err)
	}
	declared := Lookup(contractSet, modelSet, function)
	if param, _ := declared.Param(1);
		param.Origin != FromContract ||
			param.MayLeaveNil ||
			len(param.NilErrorOnlyIf) != 1 {
		t.Errorf("Param(1) = %+v, want only the contract's pointee-non-nil", param)
	}
	if param, _ := declared.Param(2); param.Origin != FromModel || !param.MayLeaveNil {
		t.Errorf("Param(2) = %+v, want the model's may-leave-nil", param)
	}
}
