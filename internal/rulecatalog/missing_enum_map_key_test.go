package rulecatalog_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestMissingEnumMapKeyReportsUpstreamScenarios(t *testing.T) {
	t.Parallel()

	got := runEnumRule(
		t,
		"missing-enum-map-key",
		nil,
		map[string]string{
			"eco/eco.go": enumFixturePackage,
			"use/use.go": `package use

import "example.com/enum/eco"

type Table map[eco.Biome]string

type Mood int

const (
	Happy Mood = iota
	sad
)

var covered = map[eco.Biome]int{eco.Tundra: 1, eco.Savanna: 2, eco.Sand: 3}

var partial = map[eco.Biome]int{eco.Tundra: 1}

var named = Table{eco.Tundra: "tundra", 1: "savanna"}

var local = map[Mood]bool{Happy: true}

var empty = map[eco.Biome]int{}

var nested = map[Mood]map[eco.Biome]int{Happy: {eco.Tundra: 1}, sad: {}}

//exhaustive:ignore
var ignoredDeclaration = map[eco.Biome]int{eco.Tundra: 1}

var ignoredOuter = []any{
	//exhaustive:ignore
	map[eco.Biome]int{eco.Tundra: 1},
}

func use(take func(map[eco.Biome]int)) map[eco.Biome]int {
	//exhaustive:ignore
	value := map[eco.Biome]int{eco.Tundra: 1}
	_ = value
	take(map[eco.Biome]int{eco.Tundra: 1}) //exhaustive:ignore
	partialKey := map[eco.Biome]int{eco.Tundra: 1} //glippy:ignore-line missing-enum-map-key -- fixture
	_ = partialKey
	_ = map[eco.Biome]int{eco.Tundra: 1} //exhaustive:bogus
	//exhaustive:ignore
	return map[eco.Biome]int{eco.Tundra: 1}
}
`,
		},
	)
	// Matches the exhaustive v0.13.0 analyzer with -check map, except line
	// 39, which only the Glippy suppression hides. golangci-lint's default
	// uniq-by-line output would also fold the two line 41 findings.
	want := []string{
		"use/use.go:16: missing-keys: missing keys in map of key type eco.Biome: eco.Savanna, eco.Desert|eco.Sand",
		"use/use.go:18: missing-keys: missing keys in map of key type eco.Biome: eco.Savanna, eco.Desert|eco.Sand",
		"use/use.go:20: missing-keys: missing keys in map of key type use.Mood: use.sad",
		"use/use.go:38: missing-keys: missing keys in map of key type eco.Biome: eco.Savanna, eco.Desert|eco.Sand",
		"use/use.go:41: invalid-directive: failed to parse directives: invalid directive \"bogus\"",
		"use/use.go:41: missing-keys: missing keys in map of key type eco.Biome: eco.Savanna, eco.Desert|eco.Sand",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf(
			"diagnostics:\n%s\nwant:\n%s",
			strings.Join(got, "\n"),
			strings.Join(want, "\n"),
		)
	}
}

func TestMissingEnumMapKeyOptionsAndMetadata(t *testing.T) {
	t.Parallel()

	files := map[string]string{
		"eco/eco.go": enumFixturePackage,
		"use/use.go": `package use

import (
	"time"

	"example.com/enum/eco"
)

var days = map[time.Weekday]int{time.Monday: 1}

var biomes = map[eco.Biome]int{eco.Tundra: 1, eco.Savanna: 2}

var mood = map[Mood]int{Happy: 1}

type Mood int

const (
	Happy Mood = iota
	Sad
)
`,
	}
	want := []string{
		"use/use.go:9: missing-keys: missing keys in map of key type time.Weekday: time.Sunday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday, time.Saturday",
		"use/use.go:11: missing-keys: missing keys in map of key type eco.Biome: eco.Desert|eco.Sand",
		"use/use.go:13: missing-keys: missing keys in map of key type use.Mood: use.Sad",
	}
	if got := runEnumRule(t, "missing-enum-map-key", nil, files);
		!reflect.DeepEqual(got, want) {
		t.Fatalf("diagnostics without options = %q", got)
	}
	got := runEnumRule(
		t,
		"missing-enum-map-key",
		map[string]rules.OptionValue{
			"ignore-enum-members": rules.StringOption(`^example\.com/enum/use\.Sad$`),
			"ignore-enum-types": rules.StringOption(
				`^(time\.Weekday|example\.com/enum/eco\.Biome)$`,
			),
		},
		files,
	)
	if len(got) != 0 {
		t.Fatalf("diagnostics = %q", got)
	}
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	metadata, found := registry.Metadata("missing-enum-map-key")
	if !found ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetRestriction}) ||
		metadata.Requirement != rules.RequireTypes ||
		len(metadata.Options) != 2 {
		t.Fatalf("missing-enum-map-key metadata = %#v, found = %v", metadata, found)
	}
}
