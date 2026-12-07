package rulecatalog_test

import (
	"go/ast"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestPreallocatableSliceReportsSlicesGrownOncePerIteration(t *testing.T) {
	t.Parallel()

	input := `package sample

type item struct{ name string }

type holder struct{ items []item }

func names(items []item) []string {
	var out []string
	for _, item := range items {
		out = append(out, item.name)
	}
	return out
}

func keys(values map[string]int) []string {
	keys := []string{}
	for key := range values {
		keys = append(keys, key)
	}
	return keys
}

func squares(count int) []int {
	squares := make([]int, 0)
	for index := 0; index < count; index++ {
		squares = append(squares, index*index)
	}
	return squares
}

func counted(count int) []int {
	var values []int
	for index := range count {
		values = append(values, index)
	}
	return values
}

func array(digits [4]byte, h holder) ([]int, []string) {
	var out []int
	for _, digit := range digits {
		out = append(out, int(digit))
	}
	var names []string
	for _, item := range h.items {
		names = append(names, item.name)
	}
	return out, names
}

func inclusive(limit int) []int {
	var values []int
	for index := 1; index <= limit; index++ {
		values = append(values, index)
	}
	return values
}

func fromZero(limit int, mode int, events chan int, digits *[4]int) []int {
	switch mode {
	case 1:
		var values []int = nil
		for index := 0; index <= limit; index++ {
			values = append(values, index)
		}
		return values
	}
	select {
	case <-events:
		var values []int
		for _, digit := range digits {
			values = append(values, digit)
		}
		return values
	}
}
`
	result := runOnePedanticRule(t, "preallocatable-slice", input)
	want := []struct {
		declaration string
		name string
		loop string
		capacity string
	}{
		{"var out []string", "out", "for _, item := range items {", "len(items)"},
		{"keys := []string{}", "keys", "for key := range values {", "len(values)"},
		{
			"squares := make([]int, 0)",
			"squares",
			"for index := 0; index < count; index++ {",
			"count",
		},
		{"var values []int", "values", "for index := range count {", "count"},
		{"var out []int", "out", "for _, digit := range digits {", "len(digits)"},
		{"var names []string", "names", "for _, item := range h.items {", "len(h.items)"},
		{
			"var values []int\n\tfor index := 1",
			"values",
			"for index := 1; index <= limit; index++ {",
			"limit",
		},
		{
			"var values []int = nil",
			"values",
			"for index := 0; index <= limit; index++ {",
			"limit + 1",
		},
		{
			"var values []int\n\t\tfor _, digit",
			"values",
			"for _, digit := range digits {",
			"len(digits)",
		},
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("preallocatable-slice result = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
		declaration := strings.SplitN(want[index].declaration, "\n", 2)[0]
		start := strings.Index(input, want[index].declaration)
		loopStart := strings.Index(input[start:], want[index].loop) + start
		if diagnostic.RuleID != "preallocatable-slice" ||
			diagnostic.MessageKey != "preallocatable-slice" ||
			diagnostic.Message !=
				"slice " +
					want[index].name +
					" grows by one element per loop iteration and could be preallocated with capacity " +
					want[index].capacity ||
			diagnostic.Label != "declared without capacity here" ||
			diagnostic.Help != "make the slice with capacity " + want[index].capacity ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(declaration) ||
			len(diagnostic.Related) != 1 ||
			diagnostic.Related[0].Label != "appended once per iteration" ||
			diagnostic.Related[0].Message !=
				"the loop appends one element per iteration" ||
			diagnostic.Related[0].Range.Start != loopStart ||
			diagnostic.Related[0].Range.End != loopStart + len("for") {
			t.Fatalf("preallocatable-slice diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestPreallocatableSliceIgnoresNearMisses(t *testing.T) {
	t.Parallel()

	input := `package sample

func conditional(values []int) []int {
	var out []int
	for _, value := range values {
		if value > 0 {
			out = append(out, value)
		}
	}
	return out
}

func twice(values []int) []int {
	var out []int
	for _, value := range values {
		out = append(out, value)
		out = append(out, -value)
	}
	return out
}

func spread(groups [][]int) []int {
	var out []int
	for _, group := range groups {
		out = append(out, group...)
	}
	return out
}

func several(values []int) []int {
	var out []int
	for _, value := range values {
		out = append(out, value, value)
	}
	return out
}

func broken(values []int) []int {
	var out []int
	for _, value := range values {
		if value < 0 {
			break
		}
		out = append(out, value)
	}
	return out
}

func continued(values []int) []int {
	var out []int
	for _, value := range values {
		out = append(out, value)
		if value < 0 {
			continue
		}
	}
	return out
}

func returned(values []int) []int {
	var out []int
	for _, value := range values {
		out = append(out, value)
		if value < 0 {
			return nil
		}
	}
	return out
}

func readInLoop(values []int) []int {
	var out []int
	for _, value := range values {
		out = append(out, value+len(out))
	}
	return out
}

func usedBetween(values []int) []int {
	var out []int
	out = append(out, 0)
	for _, value := range values {
		out = append(out, value)
	}
	return out
}

func prefilled(values []int) []int {
	out := []int{0}
	for _, value := range values {
		out = append(out, value)
	}
	return out
}

func sized(values []int) []int {
	out := make([]int, 0, 4)
	for _, value := range values {
		out = append(out, value)
	}
	return out
}

func otherSlice(values []int, other []int) []int {
	var out []int
	for _, value := range values {
		out = append(other, value)
	}
	return out
}

func text(value string) []rune {
	var out []rune
	for _, character := range value {
		out = append(out, character)
	}
	return out
}

func channel(values chan int) []int {
	var out []int
	for value := range values {
		out = append(out, value)
	}
	return out
}

func unbounded(values []int) []int {
	var out []int
	for index := 0; ; index++ {
		out = append(out, values[index])
	}
}

func stepped(count int) []int {
	var out []int
	for index := 0; index < count; index += 2 {
		out = append(out, index)
	}
	return out
}

func changed(count int) []int {
	var out []int
	for index := 0; index < count; index++ {
		out = append(out, index)
		count--
	}
	return out
}

func nested(groups [][]int) []int {
	var out []int
	for _, group := range groups {
		for _, value := range group {
			out = append(out, value)
		}
	}
	return out
}

func notNext(values []int) []int {
	var out []int
	total := 0
	for _, value := range values {
		out = append(out, value)
		total += value
	}
	_ = total
	return out
}

func closure(values []int) []int {
	var out []int
	for _, value := range values {
		func() { out = append(out, value) }()
	}
	return out
}

func blank(values []int) {
	var _ []int
	for range values {
	}
}

func grouped(values []int) ([]int, []int) {
	var (
		out   []int
		other []int
	)
	for _, value := range values {
		out = append(out, value)
	}
	return out, other
}

func pair() ([]int, []int) { return nil, nil }

func multiple(values []int) []int {
	var out, other = pair()
	for _, value := range values {
		out = append(out, value)
	}
	return append(out, other...)
}

func assigned(count int) []int {
	var out []int
	index := 0
	for index = 0; index < count; index++ {
		out = append(out, index)
	}
	return out
}

func otherCounter(count int, limit int) []int {
	var out []int
	for index := 0; limit < count; index++ {
		out = append(out, index)
	}
	return out
}

func fromTwo(count int) []int {
	var out []int
	for index := 2; index < count; index++ {
		out = append(out, index)
	}
	return out
}

func called(count func() int) []int {
	var out []int
	for index := 0; index < count(); index++ {
		out = append(out, index)
	}
	return out
}

func scaled(count int) []int {
	var out []int
	for index := 0; index < count*2; index++ {
		out = append(out, index)
	}
	return out
}

func addressed(count int) []int {
	var out []int
	for index := 0; index < count; index++ {
		out = append(out, index)
		pointer := &count
		_ = pointer
	}
	return out
}

func floating(limit float64) []float64 {
	var out []float64
	for value := 0.0; value < limit; value++ {
		out = append(out, value)
	}
	return out
}

func labeledLoop(values []int) []int {
	var out []int
outer:
	for _, value := range values {
		out = append(out, value)
		continue outer
	}
	return out
}

func labeledPlain(values []int) []int {
	var out []int
here:
	for _, value := range values {
		out = append(out, value)
	}
	goto here
}

func lengthShadowed(len func([]int) int, values []int) []int {
	var out []int
	for index := 0; index < len(values); index++ {
		out = append(out, index)
	}
	return out
}

func iterator(sequence func(func(int) bool)) []int {
	var out []int
	for value := range sequence {
		out = append(out, value)
	}
	return out
}
`
	result := runOnePedanticRule(t, "preallocatable-slice", input)
	if diagnostics := result.Files[0].Diagnostics;
		len(diagnostics) != 1 ||
			!strings.Contains(diagnostics[0].Message, "slice out ") ||
			strings.Index(input, "func notNext") > diagnostics[0].Range.Start ||
			strings.Index(input, "func closure") < diagnostics[0].Range.Start ||
			len(diagnostics[0].Fixes) != 0 {
		t.Fatalf("preallocatable-slice near misses = %#v", diagnostics)
	}
}

func TestPreallocatableSliceFixMakesTheSliceWithCapacity(t *testing.T) {
	t.Parallel()

	input := `package sample

type item struct{ name string }

func names(items []item) []string {
	var out []string
	for _, item := range items {
		out = append(out, item.name)
	}
	return out
}

func squares(count int) []int {
	squares := make([]int, 0)
	for index := 0; index < count; index++ {
		squares = append(squares, index*index)
	}
	return squares
}

func keys(values map[string]int) []string {
	keys := []string{}
	for key := range values {
		keys = append(keys, key)
	}
	return keys
}

func signed(count int, size uint) ([]int, []uint, []int) {
	var ranged []int
	for index := range count {
		ranged = append(ranged, index)
	}
	var unsigned []uint
	for index := range size {
		unsigned = append(unsigned, index)
	}
	var fixed []int
	for index := range 3 {
		fixed = append(fixed, index)
	}
	return ranged, unsigned, fixed
}
`
	result := runOnePedanticRule(t, "preallocatable-slice", input)
	for index, diagnostic := range result.Files[0].Diagnostics {
		if len(diagnostic.Fixes) != 1 ||
			diagnostic.Fixes[0].Name != "make-with-capacity" ||
			diagnostic.Fixes[0].Safety != rules.FixSuggestion {
			t.Fatalf("preallocatable-slice fix[%d] = %#v", index, diagnostic.Fixes)
		}
	}
	applied := applyAllSuggestedFixes(t, result)
	want := `package sample

type item struct {
	name string
}

func names(items []item) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		out = append(out, item.name)
	}
	return out
}

func squares(count int) []int {
	squares := make([]int, 0, max(count, 0))
	for index := 0; index < count; index++ {
		squares = append(squares, index * index)
	}
	return squares
}

func keys(values map[string]int) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	return keys
}

func signed(count int, size uint) ([]int, []uint, []int) {
	ranged := make([]int, 0, max(count, 0))
	for index := range count {
		ranged = append(ranged, index)
	}
	unsigned := make([]uint, 0, size)
	for index := range size {
		unsigned = append(unsigned, index)
	}
	fixed := make([]int, 0, 3)
	for index := range 3 {
		fixed = append(fixed, index)
	}
	return ranged, unsigned, fixed
}
`
	if applied != want {
		t.Fatalf("preallocatable-slice fixed source = %q", applied)
	}
	second := runOnePedanticRule(t, "preallocatable-slice", applied)
	if len(second.Files[0].Diagnostics) != 0 {
		t.Fatalf("fixed preallocatable-slice result = %#v", second)
	}
}

func TestPreallocatableSliceWithholdsUnsafeFixes(t *testing.T) {
	t.Parallel()

	input := `package sample

func lengthFunction(len func([]int) int, values []int) []int {
	var out []int
	for _, value := range values {
		out = append(out, value)
	}
	return out
}

func makeShadowed(make int, values []int) []int {
	var out []int
	for _, value := range values {
		out = append(out, value)
	}
	return out
}

func maxShadowed(max int, count int) []int {
	var out []int
	for index := 0; index < count; index++ {
		out = append(out, index+max)
	}
	return out
}

func call(values func() []int) []int {
	var out []int
	for _, value := range values() {
		out = append(out, value)
	}
	return out
}

func commented(values []int) []int {
	var out /* result */ []int
	for _, value := range values {
		out = append(out, value)
	}
	return out
}

func grouped(values []int) []int {
	var out, other []int
	for _, value := range values {
		out = append(out, value)
	}
	return append(out, other...)
}
`
	diagnostics := runOnePedanticRule(t, "preallocatable-slice", input).Files[0].Diagnostics
	if len(diagnostics) != 6 {
		t.Fatalf("preallocatable-slice withheld result = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
		if len(diagnostic.Fixes) != 0 {
			t.Fatalf(
				"preallocatable-slice withheld diagnostic[%d] = %#v",
				index,
				diagnostic,
			)
		}
	}
}

func TestPreallocatableSliceMetadataAndInvalidInput(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	metadata, found := registry.Metadata("preallocatable-slice")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetPerformance}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireTypes ||
		!reflect.DeepEqual(
			metadata.NodeInterests,
			[]rules.NodeKind{
				rules.NodeBlockStmt,
				rules.NodeCaseClause,
				rules.NodeCommClause,
			},
		) ||
		!reflect.DeepEqual(
			metadata.Categories,
			[]rules.Category{rules.CategoryPerformance},
		) ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		len(metadata.Fixes) != 1 ||
		metadata.Fixes[0].Name != "make-with-capacity" ||
		metadata.Fixes[0].Safety != rules.FixSuggestion ||
		metadata.Why == "" ||
		!strings.Contains(metadata.Documentation, "prealloc v1.1.0") {
		t.Fatalf("preallocatable-slice metadata = %#v, found = %v", metadata, found)
	}
	rule := rules.NewPreallocatableSliceRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, &ast.BlockStmt{}); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, block) = %#v, %v", findings, err)
	}
	if findings, err := rule.RunTypes(nil, &ast.Ident{}); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, identifier) = %#v, %v", findings, err)
	}
}
