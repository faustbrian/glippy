package rulecatalog_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestIotaMixedConstGroupReportsExplicitValuesInIotaGroups(t *testing.T) {
	t.Parallel()

	input := `package sample

type Kind int

const (
	KindA Kind = iota
	KindB = 5
	KindC
)

const (
	Unknown = -1
	First = iota
	Second
	Limit, Ceiling = 8, 9
)

const (
	_ = iota
	KiB = 1 << (10 * iota)
	MiB
	Name = "units"
	Mixed = MiB + Outside
	Sized = len("abc") + MiB
)

const Outside = 3

const (
	BitA = 1 << iota
	BitB
	BitAll = BitA | BitB
	BitC
	Typed Kind = 7
)

const (
	P, Q = iota, 5
	R, S
)

const Literal, Plain = 1, iota

const (
	Default = KindLater
	KindEarlier Kind = iota
	KindLater
)

const A, B = iota, 5
`
	result := runIotaMixedConstGroup(t, input)
	repeat := ", so the constants after it repeat that value instead of counting"
	plain := " has an explicit value in a const group that counts with iota"
	shifted := ", and iota counts it, so the counted constants are shifted by one per constant before them"
	want := []struct {
		name, message string
	}{
		{"KindB", "KindB" + plain + repeat},
		{
			"Unknown",
			"Unknown" +
				plain +
				", and iota counts it, so the counted constants are shifted by one per constant before them",
		},
		{"Limit", "Limit" + plain},
		{"Ceiling", "Ceiling" + plain},
		{"Name", "Name" + plain},
		{"Mixed", "Mixed" + plain},
		{"Sized", "Sized" + plain},
		{"BitAll", "BitAll" + plain + repeat},
		{"Typed", "Typed" + plain},
		{"Q", "Q" + plain + repeat},
		{"Literal", "Literal" + plain},
		{"Default", "Default" + plain + shifted},
		{"B", "B" + plain},
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("diagnostics = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
		start := strings.Index(input, "\n\t" + want[index].name) + 2
		switch want[index].name {
		case "Ceiling", "Q", "B":
			start = strings.Index(input, ", " + want[index].name + " =") + 2
		case "Literal":
			start = strings.Index(input, "const Literal") + len("const ")
		}
		if diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(want[index].name) ||
			diagnostic.Message != want[index].message ||
			diagnostic.Help !=
				"move the constants with explicit values to their own const block, or derive the value from iota" ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf(
				"diagnostic[%d] = %#v, want %q at %d",
				index,
				diagnostic,
				want[index].name,
				start,
			)
		}
	}
}

func TestIotaMixedConstGroupIgnoresGroupsThatDoNotMix(t *testing.T) {
	t.Parallel()

	input := `package sample

const Single = iota

const (
	A = 1
	B = 2
)

const (
	Low = iota
	High
)

const (
	Shifted = iota + 1
	Next
	Doubled = iota * 2
)

func local() {
	const iota = 7
	const (
		X = iota
		Y = 3
	)
	_, _ = X, Y
}

var (
	V = iota2
	W = 1
)

const iota2 = 0

type (
	First int
	Second string
)

const (
	Base, BaseAlias = iota, Base
	AfterBase = iota
)

type Flag uint8

const (
	FlagA Flag = 1 << iota
	FlagB
	FlagAll = FlagA | FlagB
	FlagAlias = Flag(FlagB)
	NumFlags = FlagB + 1
)
`
	result := runIotaMixedConstGroup(t, input)
	if len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("diagnostics = %#v", result.Files[0].Diagnostics)
	}
}

func TestIotaMixedConstGroupRequiresTypes(t *testing.T) {
	t.Parallel()

	rule := rules.NewIotaMixedConstGroupRule().(rules.TypesRule)
	if _, err := rule.RunTypes(nil, nil); err == nil {
		t.Fatal("RunTypes(nil, nil) error = nil")
	}
}

func runIotaMixedConstGroup(t *testing.T, input string) analysis.PackageResult {
	t.Helper()
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/sample\n\ngo 1.25.0\n")
	writeFixture(t, filepath.Join(root, "sample.go"), input)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := runFixturePackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"iota-mixed-const-group": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil || len(result.LoadDiagnostics) != 0 || len(result.Files) != 1 {
		t.Fatalf("fixture = %#v, %v", result, err)
	}
	return result
}
