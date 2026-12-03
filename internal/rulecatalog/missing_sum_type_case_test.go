package rulecatalog_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

// The fixtures re-author scenarios from alecthomas/go-check-sumtype tests;
// the expected lines match its analyzer at ae6904d with
// -default-signifies-exhaustive=false.
var sumTypeFixture = map[string]string{
	"shape/shape.go": `package shape

//sumtype:decl
type Shape interface{ isShape() }

type Circle struct{}

type Square struct{}

type Triangle struct{}

type Sub interface {
	Shape
	sub()
}

func (Circle) isShape() {}
func (*Square) isShape() {}
func (Triangle) isShape() {}

//sumtype:decl
type Open interface{ Area() }

//sumtype:decl
type Number int

func local() {
	//sumtype:decl
	type Inner interface{ inner() }
}

func Use(s Shape) {
	switch s.(type) {
	case Circle, *Square:
	}
}
`,
	"use/use.go": `package use

import "example.com/sum/shape"

func check(s shape.Shape) {
	switch s.(type) {
	case shape.Circle:
	default:
	}
	switch v := s.(type) {
	case shape.Circle, *shape.Square, shape.Triangle:
		_ = v
	}
	switch s.(type) {
	case shape.Circle:
	default:
		panic("unreachable")
	}
	switch s.(type) {
	case shape.Circle, shape.Triangle, shape.Shape:
	}
	//glippy:ignore missing-sum-type-case -- fixture
	switch s.(type) {
	}
}
`,
	"marker/marker.go": `package marker

//sumtype:decl
var notAType = 1
`,
}

func TestMissingSumTypeCaseReportsUpstreamScenarios(t *testing.T) {
	t.Parallel()

	got := runSumTypeRule(t, "./...", nil)
	want := []string{
		"marker/marker.go:4:1: //sumtype:decl must precede a type declaration",
		"shape/shape.go:22:6: interface 'Open' is not sealed (sealing requires at least one unexported method)",
		"shape/shape.go:25:6: type 'Number' is not an interface",
		"shape/shape.go:29:7: type 'Inner' is not defined at package scope",
		"shape/shape.go:33:2: missing cases in type switch of sum type shape.Shape: Triangle",
		"use/use.go:6:2: missing cases in type switch of sum type shape.Shape: Square, Triangle",
		"use/use.go:14:2: missing cases in type switch of sum type shape.Shape: Square, Triangle",
		"use/use.go:19:2: missing cases in type switch of sum type shape.Shape: Square",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf(
			"diagnostics:\n%s\nwant:\n%s",
			strings.Join(got, "\n"),
			strings.Join(want, "\n"),
		)
	}
}

func TestMissingSumTypeCaseUsesDependencyFacts(t *testing.T) {
	t.Parallel()

	// Only use/ is selected, so shape/ is a dependency whose facts come
	// through the //sumtype:decl dependency filter.
	got := runSumTypeRule(t, "./use", nil)
	want := []string{
		"use/use.go:6:2: missing cases in type switch of sum type shape.Shape: Square, Triangle",
		"use/use.go:14:2: missing cases in type switch of sum type shape.Shape: Square, Triangle",
		"use/use.go:19:2: missing cases in type switch of sum type shape.Shape: Square",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("dependency diagnostics = %q", got)
	}
}

func TestMissingSumTypeCaseOptions(t *testing.T) {
	t.Parallel()

	lines := func(got []string) string {
		var result []string
		for _, diagnostic := range got {
			if strings.HasPrefix(diagnostic, "use/") {
				result = append(result, strings.SplitN(diagnostic, ":", 3)[1])
			}
		}
		return strings.Join(result, ",")
	}
	for option, want := range
		map[string]string{
			"default-signifies-exhaustive": "14,19",
			"include-shared-interfaces": "6,14",
		} {
		got := runSumTypeRule(
			t,
			"./...",
			map[string]rules.OptionValue{option: rules.BooleanOption(true)},
		)
		if lines(got) != want {
			t.Fatalf("%s reported use lines %s, want %s", option, lines(got), want)
		}
	}
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	metadata, found := registry.Metadata("missing-sum-type-case")
	if !found ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetRestriction}) ||
		metadata.Requirement != rules.RequireTypes ||
		len(metadata.Options) != 2 {
		t.Fatalf("missing-sum-type-case metadata = %#v, found = %v", metadata, found)
	}
}

func runSumTypeRule(t *testing.T, pattern string, options map[string]rules.OptionValue) []string {
	t.Helper()
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/sum\n\ngo 1.25.0\n")
	for path, content := range sumTypeFixture {
		writeFixture(t, filepath.Join(root, filepath.FromSlash(path)), content)
	}
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"missing-sum-type-case": rules.SeverityWarn,
			},
			RuleOptions: map[string]rules.OptionSet{
				"missing-sum-type-case": rules.NewOptionSet(options),
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{pattern},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, file := range result.Files {
		relative, err := filepath.Rel(root, file.Path)
		if err != nil {
			t.Fatal(err)
		}
		content, err := os.ReadFile(file.Path)
		if err != nil {
			t.Fatal(err)
		}
		for _, diagnostic := range file.Diagnostics {
			before := string(content[:diagnostic.Range.Start])
			line := strings.Count(before, "\n") + 1
			column := len(before) - strings.LastIndex(before, "\n")
			got = append(
				got,
				fmt.Sprintf(
					"%s:%d:%d: %s",
					filepath.ToSlash(relative),
					line,
					column,
					diagnostic.Message,
				),
			)
		}
	}
	return got
}
