package rulecatalog_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

const largeValueCopySource = `package sample

import "slices"

type big struct{ data [16]int64 }

type medium struct{ data [10]int64 }

type small struct{ data [9]int64 }

type linked struct {
	data [16]int64
	next *big
}

type pair[T any] struct {
	data [16]int64
	value T
}

func (b big) Sum() int64 { return b.data[0] + b.data[1] }

func (b *big) Reset() { b.data = [16]int64{} }

func read(b big) int64 { return b.data[0] }

func readMedium(m medium) int64 { return m.data[0] }

func readArray(values [12]int64) int64 { return values[0] }

func throughPointer(l linked) { l.next.data[0] = 1 }

var literal = func(b big) int64 { return b.data[1] }

func total(items []big, array *[4]big) int64 {
	var sum int64
	for _, item := range items {
		sum += item.data[0]
	}
	for _, item := range array {
		sum += item.data[0]
	}
	return sum
}

func readSmall(s small) int64 { return s.data[0] }

func assigned(b big) big {
	b.data[0] = 1
	return b
}

func incremented(b big) big {
	b.data[1]++
	return b
}

func addressed(b big) *big { return &b }

func fieldAddress(b big) *int64 { return &b.data[2] }

func sliced(b big) []int64 { return b.data[:] }

func pointerMethod(b big) big {
	b.Reset()
	return b
}

func captured(b big) func() int64 {
	return func() int64 { return b.data[0] }
}

func reassignedInRange(b big, values []int64) big {
	for _, b.data[0] = range values {
	}
	return b
}

func boxed(value any) any { return value }

func unnamed(big) {}

func blank(_ big) {}

func generic[T any](value T) T { return value }

func genericStruct[T any](value pair[T]) T { return value.value }

type outer struct {
	*big
	data [16]int64
}

func (o outer) total() int64 {
	o.Reset()
	return o.data[0]
}

func (b big) String() string { return "big" }

func methodValue(b big) func() {
	return b.Reset
}

func sorted(items []big) {
	slices.SortFunc(items, func(left, right big) int { return int(left.data[0] - right.data[0]) })
	defer func(snapshot big) { _ = snapshot.data[0] }(items[0])
	go func(snapshot big) { _ = snapshot.data[0] }(items[0])
}

func visited(nodes []big, array [2]big) (int, int64) {
	count := 0
	for index, node := range nodes {
		nodes[index].data[0] = 1
		if node.data[0] == 0 {
			count++
		}
	}
	for index, node := range array {
		array[(index+1)%2] = node
	}
	return count, array[0].data[0]
}

func ranges(media []medium, table map[string]big, queue chan big, items []big) {
	for _, item := range media {
		_ = item
	}
	for _, item := range table {
		_ = item
	}
	for item := range queue {
		_ = item
	}
	var existing big
	for _, existing = range items {
	}
	_ = existing
	for _, item := range items {
		item.data[0] = 0
		_ = item
	}
}

type cart struct {
	items []big
	total int64
}

func (c *cart) sum() {
	for _, item := range c.items {
		c.total += item.data[0]
	}
}

func (c *cart) refill(fresh []big) {
	for _, item := range c.items {
		c.items = fresh
		c.total += item.data[0]
	}
}

func load() []big { return nil }

func fromCall() int64 {
	var sum int64
	for _, item := range load() {
		sum += item.data[0]
	}
	return sum
}

type shelf struct{ items []big }

type wrapper struct {
	shelf
	total int64
}

func (w *wrapper) restock(fresh []big) {
	for _, item := range w.items {
		w.shelf.items = fresh
		w.total += item.data[0]
	}
	for _, item := range w.shelf.items {
		w.items = fresh
		w.total += item.data[0]
	}
}
`

func TestLargeValueCopyReportsCopiesThatAreOnlyRead(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "large-value-copy", largeValueCopySource)
	want := []struct {
		at string
		message string
		help string
	}{
		{
			"b big) Sum",
			"receiver b copies 128 bytes of sample.big on every call",
			"use a pointer receiver",
		},
		{
			"b big) int64 { return b.data[0] }",
			"parameter b copies 128 bytes of sample.big on every call",
			"pass a pointer instead",
		},
		{
			"m medium",
			"parameter m copies 80 bytes of sample.medium on every call",
			"pass a pointer instead",
		},
		{
			"values [12]int64",
			"parameter values copies 96 bytes of [12]int64 on every call",
			"pass a pointer instead",
		},
		{
			"l linked",
			"parameter l copies 136 bytes of sample.linked on every call",
			"pass a pointer instead",
		},
		{
			"item := range items {\n\t\tsum",
			"range value item copies 128 bytes of sample.big on every iteration",
			"range over the index and read the element in place",
		},
		{
			"item := range array",
			"range value item copies 128 bytes of sample.big on every iteration",
			"range over the index and read the element in place",
		},
		{
			"o outer) total",
			"receiver o copies 136 bytes of sample.outer on every call",
			"use a pointer receiver",
		},
		{
			"item := range c.items {\n\t\tc.total",
			"range value item copies 128 bytes of sample.big on every iteration",
			"range over the index and read the element in place",
		},
		{
			"item := range load()",
			"range value item copies 128 bytes of sample.big on every iteration",
			"range over the index and read the element in place",
		},
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("large-value-copy result = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
		start := strings.Index(largeValueCopySource, want[index].at)
		name := strings.Fields(want[index].at)[0]
		if start < 0 ||
			diagnostic.RuleID != "large-value-copy" ||
			diagnostic.MessageKey != "large-value-copy" ||
			diagnostic.Message != want[index].message ||
			diagnostic.Help != want[index].help ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(name) {
			t.Fatalf("large-value-copy diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestLargeValueCopyOptions(t *testing.T) {
	t.Parallel()

	result := runRuleWithOptions(
		t,
		"large-value-copy",
		map[string]string{"sample.go": largeValueCopySource},
		map[string]rules.OptionValue{
			"parameter-size": rules.IntegerOption(129),
			"range-size": rules.IntegerOption(80),
		},
	)
	var messages []string
	for _, diagnostic := range result.Files[0].Diagnostics {
		messages = append(messages, diagnostic.Message)
	}
	if strings.Join(messages, "\n") !=
		strings.Join(
			[]string{
				"parameter l copies 136 bytes of sample.linked on every call",
				"range value item copies 128 bytes of sample.big on every iteration",
				"range value item copies 128 bytes of sample.big on every iteration",
				"receiver o copies 136 bytes of sample.outer on every call",
				"range value item copies 80 bytes of sample.medium on every iteration",
				"range value item copies 128 bytes of sample.big on every iteration",
				"range value item copies 128 bytes of sample.big on every iteration",
			},
			"\n",
		) {
		t.Fatalf("large-value-copy options = %q", messages)
	}
}

func TestLargeValueCopySkipsTestFiles(t *testing.T) {
	t.Parallel()

	result := runRuleWithOptions(
		t,
		"large-value-copy",
		map[string]string{
			"sample.go": "package sample\n\ntype big struct{ data [16]int64 }\n",
			"sample_test.go": "package sample\n\nfunc read(b big) int64 { return b.data[0] }\n",
		},
		nil,
	)
	loaded := false
	for _, file := range result.Files {
		loaded = loaded || filepath.Base(file.Path) == "sample_test.go"
	}
	if !loaded {
		t.Fatalf("large-value-copy did not load sample_test.go: %#v", result.Files)
	}
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("large-value-copy test file result = %#v", file.Diagnostics)
		}
	}
}

func TestLargeValueCopyHonorsSuppressionsGeneratedFilesAndTypeErrors(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/copies\n\ngo 1.25.0\n")
	writeFixture(
		t,
		filepath.Join(root, "suppressed.go"),
		"package sample\n\ntype big struct{ data [16]int64 }\n\n" +
			"//glippy:ignore large-value-copy -- a value keeps the caller's copy safe\n" +
			"func read(b big) int64 { return b.data[0] }\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "generated.go"),
		"// Code generated by fixture. DO NOT EDIT.\npackage sample\n\n" +
			"func generated(b big) int64 { return b.data[0] }\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "invalid", "invalid.go"),
		"package invalid\n\ntype big struct{ data [16]int64 }\n\n" +
			"func read(b big) int64 { return b.data[0] }\n\nvar broken string = 1\n",
	)
	result := runOneRulePackages(t, root, "large-value-copy")
	requirePolicyFiles(t, "large-value-copy", result)
}

func TestLargeValueCopyRequiresPackageTypes(t *testing.T) {
	t.Parallel()

	rule := rules.NewLargeValueCopyRule().(rules.PackageRule)
	if findings, err := rule.RunPackage(nil); err == nil || findings != nil {
		t.Fatalf("RunPackage(nil) = %#v, %v", findings, err)
	}
}
