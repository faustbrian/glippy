package rulecatalog_test

import (
	"reflect"
	"testing"
)

// selectionFixture declares deep's enum Kept, which use reaches only
// through mid, whose export data carries deep's types but none of its
// constants. Kept's members cover iota with a blank, an implicit repeat,
// a conversion, an alias, a duplicate value, an imported constant whose
// package name differs from its path, a second file, an unexported
// member, an ignored member and a member in a file the build excludes.
var selectionFixture = map[string]string{
	"go.mod": "module example.com/enum\n\ngo 1.25.0\n",
	"far/far.go": "package farther\n\nconst Base = 20\n\ntype Wide int\n",
	"deep/deep.go": `package deep

import (
	"example.com/enum/far"
	_ "strings"
)

type Kept int

type Same = Kept

const (
	KeptA Kept = iota
	KeptB
	_
	KeptD
	keptHidden
)

const KeptE = Kept(7)

const KeptF Same = 8

const KeptAlso = KeptB

const KeptFar Kept = farther.Base

//exhaustive:ignore
const KeptIgnored Kept = 9

type Holder struct{ wide farther.Wide }

const Loose = 30

func local() {
	const KeptLocal Kept = 40
}
`,
	"deep/later.go": "package deep\n\nconst KeptG Kept = 10\n",
	"deep/never.go": "//go:build never\n\npackage deep\n\nconst KeptH Kept = 11\n",
	"mid/mid.go": `package mid

import "example.com/enum/deep"

type Kept = deep.Kept

const MidB = deep.KeptB

func Get() deep.Kept { return deep.KeptA }
`,
	"use/use.go": `package use

import "example.com/enum/mid"

func check() {
	switch mid.Get() {
	case mid.MidB:
	}
}

var table = map[mid.Kept]int{mid.MidB: 1}
`,
}

// TestMissingEnumRulesFindTheSameMembersForEverySelection runs both rules
// with deep as a root and without it: the members, and so the findings,
// must not depend on which packages the run selects (DEVELOP-7412).
func TestMissingEnumRulesFindTheSameMembersForEverySelection(t *testing.T) {
	t.Parallel()

	members := "deep.KeptA, deep.KeptD, deep.KeptE, deep.KeptF, deep.KeptFar, deep.KeptG"
	root := writeEnumModule(t, selectionFixture)
	for rule, want := range
		map[string]string{
			"missing-enum-switch-case": "use/use.go:6: missing-cases: missing cases in switch of type deep.Kept: " +
				members,
			"missing-enum-map-key": "use/use.go:11: missing-keys: missing keys in map of key type deep.Kept: " +
				members,
		} {
		for _, pattern := range []string{"./use", "./..."} {
			got := runEnumRuleIn(t, root, rule, pattern, enumRun{})
			if !reflect.DeepEqual(got, []string{want}) {
				t.Errorf(
					"%s %s diagnostics = %q, want %q",
					rule,
					pattern,
					got,
					want,
				)
			}
		}
	}
}

// TestMissingEnumRulesResolveVendoredStandardLibraryImports checks
// net/http's ConnState through mid's export data: net/http's sources
// import golang.org/x/net packages that the load lists under vendor/.
func TestMissingEnumRulesResolveVendoredStandardLibraryImports(t *testing.T) {
	t.Parallel()

	root := writeEnumModule(
		t,
		map[string]string{
			"go.mod": "module example.com/enum\n\ngo 1.25.0\n",
			"mid/mid.go": "package mid\n\nimport \"net/http\"\n\ntype State = http.ConnState\n\nconst New = http.StateNew\n\nfunc Get() http.ConnState { return http.StateIdle }\n",
			"use/use.go": "package use\n\nimport \"example.com/enum/mid\"\n\nfunc check() {\n\tswitch mid.Get() {\n\tcase mid.New:\n\t}\n}\n\nvar table = map[mid.State]int{mid.New: 1}\n",
		},
	)
	members := "http.StateActive, http.StateIdle, http.StateHijacked, http.StateClosed"
	assertEnumSelections(
		t,
		root,
		enumRun{},
		map[string][]string{
			"missing-enum-switch-case": {
				"use/use.go:6: missing-cases: missing cases in switch of type http.ConnState: " +
					members,
			},
			"missing-enum-map-key": {
				"use/use.go:11: missing-keys: missing keys in map of key type http.ConnState: " +
					members,
			},
		},
	)
}

// TestMissingEnumRulesUseTheTargetSizes loads for 386, where ^Flags(0) of
// an unsigned type is 32 bits wide: mid.MidAll, read from export data,
// must cover deep.All derived from source, so only deep.Some is missing.
func TestMissingEnumRulesUseTheTargetSizes(t *testing.T) {
	t.Parallel()

	root := writeEnumModule(
		t,
		map[string]string{
			"go.mod": "module example.com/enum\n\ngo 1.25.0\n",
			"deep/deep.go": "package deep\n\ntype Flags uint\n\nconst (\n\tNone Flags = 0\n\tSome Flags = 1\n\tAll Flags = ^Flags(0)\n)\n",
			"mid/mid.go": "package mid\n\nimport \"example.com/enum/deep\"\n\ntype Flags = deep.Flags\n\nconst (\n\tMidNone = deep.None\n\tMidAll = deep.All\n)\n\nfunc Get() deep.Flags { return 0 }\n",
			"use/use.go": "package use\n\nimport \"example.com/enum/mid\"\n\nfunc check() {\n\tswitch mid.Get() {\n\tcase mid.MidNone, mid.MidAll:\n\t}\n}\n\nvar table = map[mid.Flags]int{mid.MidNone: 1, mid.MidAll: 2}\n",
		},
	)
	assertEnumSelections(
		t,
		root,
		enumRun{goarch: "386"},
		map[string][]string{
			"missing-enum-switch-case": {
				"use/use.go:6: missing-cases: missing cases in switch of type deep.Flags: deep.Some",
			},
			"missing-enum-map-key": {
				"use/use.go:11: missing-keys: missing keys in map of key type deep.Flags: deep.Some",
			},
		},
	)
}

// assertEnumSelections runs each rule on ./use and on ./... and expects
// the same findings from both.
func assertEnumSelections(t *testing.T, root string, settings enumRun, wants map[string][]string) {
	t.Helper()
	for rule, want := range wants {
		for _, pattern := range []string{"./use", "./..."} {
			got := runEnumRuleIn(t, root, rule, pattern, settings)
			if !reflect.DeepEqual(got, want) {
				t.Errorf(
					"%s %s diagnostics = %q, want %q",
					rule,
					pattern,
					got,
					want,
				)
			}
		}
	}
}
