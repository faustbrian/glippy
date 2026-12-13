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
