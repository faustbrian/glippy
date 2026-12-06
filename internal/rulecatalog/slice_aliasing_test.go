package rulecatalog_test

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestSharedAppendBaseReportsSecondAppendWhileFirstIsUsed(t *testing.T) {
	t.Parallel()

	input := `package sample

import "slices"

func use(...[]string) {}

func reported(prefix []string) {
	left := append(prefix, "left")
	right := append(prefix, "right")
	use(left, right)
}

func reassignedFirst(prefix []string) {
	var left []string
	left = append(prefix, "left")
	other := append(prefix, "other")
	use(left, other)
}

func clipped(prefix []string) {
	prefix = slices.Clip(prefix)
	left := append(prefix, "left")
	right := append(prefix, "right")
	use(left, right)
}

func baseGrows(prefix []string) {
	prefix = append(prefix, "one")
	prefix = append(prefix, "two")
	use(prefix)
}

func firstDropped(prefix []string) {
	left := append(prefix, "left")
	use(left)
	right := append(prefix, "right")
	use(right)
}

func baseChanged(prefix []string) {
	left := append(prefix, "left")
	prefix = []string{"fresh"}
	right := append(prefix, "right")
	use(left, right)
}

func noValues(prefix []string, extra []string) {
	left := append(prefix)
	right := append(prefix, extra...)
	use(left, right)
}

func fieldBase(holder struct{ items []string }) {
	left := append(holder.items, "left")
	right := append(holder.items, "right")
	use(left, right)
}

func literalBase() {
	args := []string{"git"}
	status := append(args, "status")
	log := append(args, "log")
	use(status, log)
}

func madeBase(count int) {
	base := make([]string, count)
	left := append(base, "left")
	right := append(base, "right")
	use(left, right)
}

func nilBase() {
	var base []string
	left := append(base, "left")
	right := append(base, "right")
	use(left, right)
}

func clippedDeclaration(prefix []string, count int) {
	var base = prefix[:count:count]
	left := append(base, "left")
	right := append(base, "right")
	use(left, right)
}

func grow(items *[]string) {}

func addressTaken(prefix []string) {
	left := append(prefix, "left")
	grow(&prefix)
	right := append(prefix, "right")
	use(left, right)
}

func rangeAssigned(prefix []string, groups [][]string) {
	left := append(prefix, "left")
	for _, prefix = range groups {
	}
	right := append(prefix, "right")
	use(left, right)
}

type list []string

func (items *list) reset() {}

func methodReceiver(prefix list) {
	left := append(prefix, "left")
	prefix.reset()
	right := append(prefix, "right")
	use(left, right)
}

func firstOverwritten(prefix []string, other []string) {
	left := append(prefix, "left")
	right := append(prefix, "right")
	left = other
	use(left, right)
}

func firstClearedOnly(prefix []string, left []string) {
	left = append(prefix, "left")
	right := append(prefix, "right")
	left = nil
	use(right)
}

func loopOnce(prefix []string, names []string) {
	for _, name := range names {
		item := append(prefix, name)
		use(item)
	}
}

func capacityLeft(count int) {
	capped := make([]string, 0, count)
	first := append(capped, "first")
	second := append(capped, "second")
	use(first, second)
}

func exclusive(prefix []string, flag bool) {
	var left, right []string
	if flag {
		left = append(prefix, "a")
	} else {
		right = append(prefix, "b")
	}
	use(left, right)
}

func branchReset(prefix []string, keep bool) {
	left := append(prefix, "left")
	right := append(prefix, "kept")
	if !keep {
		left = nil
	}
	use(left, right)
}

func paths(segments []string) {
	path := []string{}
	for _, segment := range segments {
		left := append(path, segment+"L")
		right := append(path, segment+"R")
		use(left, right)
		path = append(path, segment)
	}
}
`
	result := runOnePedanticRule(t, "shared-append-base", input)
	assertRuleRanges(
		t,
		input,
		result,
		"shared-append-base",
		"shared-append-base",
		[]string{
			`append(prefix, "right")`,
			`append(prefix, "other")`,
			`append(capped, "second")`,
			`append(prefix, "kept")`,
			`append(path, segment+"R")`,
		},
	)
	if result.Files[0].Diagnostics[0].Message !=
		"append to prefix can overwrite the element left already holds, because both share prefix's backing array when it has spare capacity" {
		t.Fatalf("shared-append-base message = %q", result.Files[0].Diagnostics[0].Message)
	}
}

func TestCopyIntoEmptySliceReportsZeroLengthDestinations(t *testing.T) {
	t.Parallel()

	input := `package sample

func reported(source []byte) ([]byte, []byte, []byte) {
	made := make([]byte, 0, len(source))
	copy(made, source)
	var declared []byte
	copy(declared, source)
	literal := []byte{}
	copy(literal, source)
	return made, declared, literal
}

func sized(source []byte) []byte {
	destination := make([]byte, len(source))
	copy(destination, source)
	return destination
}

func appended(source []byte) []byte {
	destination := make([]byte, 0, len(source))
	destination = append(destination, 0)
	copy(destination, source)
	return destination
}

func resliced(source []byte) []byte {
	destination := make([]byte, 0, len(source))
	destination = destination[:len(source)]
	copy(destination, source)
	return destination
}

func fill(target *[]byte) {}

func addressed(source []byte) []byte {
	destination := make([]byte, 0, len(source))
	fill(&destination)
	copy(destination, source)
	return destination
}

func dynamicLength(source []byte, length int) []byte {
	destination := make([]byte, length)
	copy(destination, source)
	return destination
}

func branchSized(source []byte, big bool) []byte {
	var destination []byte
	if big {
		destination = make([]byte, len(source))
	} else {
		destination = []byte{}
	}
	copy(destination, source)
	return destination
}

func closureCopy(source []byte) []byte {
	destination := make([]byte, 0)
	fill := func() { copy(destination, source) }
	destination = make([]byte, len(source))
	fill()
	return destination
}

func loopReset(chunks [][]byte, size int) {
	buffer := make([]byte, size)
	for _, chunk := range chunks {
		copy(buffer, chunk)
		buffer = buffer[:0]
	}
}

func sameBlock(source []byte, ready bool) []byte {
	if ready {
		var empty []byte
		copy(empty, source)
		return empty
	}
	return nil
}

func rangeAssigned(source []byte, buffers [][]byte) []byte {
	destination := make([]byte, 0)
	for _, destination = range buffers {
	}
	copy(destination, source)
	return destination
}

type buffer []byte

func (b *buffer) resize(size int) {}

func slidingWindow(source []byte, width int) {
	window := make([]byte, 0, width)
	for start := 0; start+width <= len(source); start++ {
		copy(window, source[start:])
		window = window[:width]
	}
}

func methodResized(source []byte) []byte {
	destination := buffer{}
	destination.resize(len(source))
	copy(destination, source)
	return destination
}
`
	result := runOnePedanticRule(t, "copy-into-empty-slice", input)
	assertRuleRanges(
		t,
		input,
		result,
		"copy-into-empty-slice",
		"copy-into-empty-slice",
		[]string{
			"copy(made, source)",
			"copy(declared, source)",
			"copy(literal, source)",
			"copy(empty, source)",
		},
	)
	if result.Files[0].Diagnostics[0].Message !=
		"copy into made copies nothing, because made has length zero" {
		t.Fatalf(
			"copy-into-empty-slice message = %q",
			result.Files[0].Diagnostics[0].Message,
		)
	}
}

func TestLostMapValueUpdateReportsUnstoredCopies(t *testing.T) {
	t.Parallel()

	input := `package sample

type order struct {
	Status string
	Count  int
	Totals [2]int
	Items  []string
	Next   *order
}

func reported(orders map[string]order, id string) {
	value := orders[id]
	value.Status = "sent"
}

func reportedCommaOK(orders map[string]order, id string) {
	value, ok := orders[id]
	if !ok {
		return
	}
	value.Count++
}

func reportedArray(orders map[string]order, id string) {
	var value = orders[id]
	value.Totals[0] = 1
}

func storedBack(orders map[string]order, id string) {
	value := orders[id]
	value.Status = "sent"
	orders[id] = value
}

func returned(orders map[string]order, id string) order {
	value := orders[id]
	value.Status = "sent"
	return value
}

func sharedSlice(orders map[string]order, id string) {
	value := orders[id]
	value.Items[0] = "first"
}

func throughPointer(orders map[string]order, id string) {
	value := orders[id]
	value.Next.Status = "sent"
}

func pointerValues(orders map[string]*order, id string) {
	value := orders[id]
	value.Status = "sent"
}

func readAfter(orders map[string]order, id string) string {
	value := orders[id]
	value.Status = "sent"
	return value.Status
}

type inner struct{ Hits int }

type entry struct{ *inner }

func embeddedPointer(entries map[string]entry, id string) {
	value := entries[id]
	value.Hits++
}

type store struct{ entries map[string]order }

func deferredStore(s *store, id string) {
	value := s.entries[id]
	defer func() { s.entries[id] = value }()
	value.Count++
}

func keep(value *order) {}

func addressed(orders map[string]order, id string) {
	value := orders[id]
	keep(&value)
	value.Status = "sent"
}

func (o *order) touch() {}

func methodAddressed(orders map[string]order, id string) {
	value := orders[id]
	value.touch()
	value.Status = "sent"
}

type counter struct {
	Stats [2]int
	Count int
}

func statsAddressed(counters map[string]counter, id string, sink func(*[2]int)) {
	value := counters[id]
	sink(&value.Stats)
	value.Count++
}

func loopRead(orders map[string]order, ids []string) {
	current := orders["first"]
	for range ids {
		_ = current.Status
		current.Count++
	}
}

func accumulator(orders map[string]order, amounts []int) {
	total := orders["all"]
	for _, amount := range amounts {
		total.Count = total.Count + amount
	}
}

func selfRead(orders map[string]order, id string) {
	item := orders[id]
	item.Count = item.Count + 1
}

func handler(orders map[string]order) func(string) {
	return func(id string) {
		value := orders[id]
		value.Status = "closed"
	}
}

func loopObserved(orders map[string]order, ids []string) {
	tally := orders["first"]
	for range ids {
		if tally.Count > 3 {
			break
		}
		tally.Count++
	}
}

func loopWhole(orders map[string]order, ids []string, sink func(order)) {
	whole := orders["first"]
	for range ids {
		sink(whole)
		whole.Count++
	}
}

func (o order) full() bool { return o.Count > 3 }

func loopMethod(orders map[string]order, ids []string) {
	tally := orders["first"]
	for range ids {
		if tally.full() {
			break
		}
		tally.Count++
	}
}

type base struct{ Count int }

func (b base) full() bool { return b.Count > 3 }

type layered struct {
	base
	Label string
}

func (l *layered) bump() { l.Count++ }

type handle *layered

func handleCount(h handle) int { return h.Count }

func loopPromoted(entries map[string]layered, ids []string) {
	tally := entries["first"]
	for range ids {
		if tally.Count > 3 {
			break
		}
		tally.base.Count++
	}
}

func loopPromotedMethod(entries map[string]layered, ids []string) {
	tally := entries["first"]
	for range ids {
		if tally.full() {
			break
		}
		tally.base.Count++
	}
}

func loopEmbeddedMethod(entries map[string]layered, ids []string) {
	tally := entries["first"]
	for range ids {
		if tally.base.full() {
			break
		}
		tally.Count++
	}
}

func loopPromotedOther(entries map[string]layered, ids []string) {
	labelled := entries["first"]
	for range ids {
		_ = labelled.Label
		labelled.base.Count++
	}
}
`
	result := runOnePedanticRule(t, "lost-map-value-update", input)
	assertRuleRanges(
		t,
		input,
		result,
		"lost-map-value-update",
		"lost-map-value-update",
		[]string{
			"value.Status",
			"value.Count",
			"value.Totals[0]",
			"current.Count",
			"total.Count",
			"item.Count",
			"value.Status",
			"labelled.base.Count",
		},
	)
	if result.Files[0].Diagnostics[0].Message !=
		"value.Status changes a copy of a map value that is never stored back, so the map keeps the old value" {
		t.Fatalf(
			"lost-map-value-update message = %q",
			result.Files[0].Diagnostics[0].Message,
		)
	}
}

func TestSliceAliasingRulesInTestFiles(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/aliasingtests\n\ngo 1.25.0\n",
	)
	writeFixture(t, filepath.Join(root, "sample.go"), "package sample\n")
	writeFixture(
		t,
		filepath.Join(root, "sample_test.go"),
		`package sample

import "testing"

type order struct{ Status string }

func TestIsolation(t *testing.T) {
	orders := map[string]order{"a": {}}
	value := orders["a"]
	value.Status = "changed"
	source := []byte("data")
	made := make([]byte, 0, len(source))
	copy(made, source)
	t.Log(made)
}
`,
	)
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
				"copy-into-empty-slice": rules.SeverityWarn,
				"lost-map-value-update": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
			Tests: true,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	var reported []string
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			reported = append(
				reported,
				filepath.Base(file.Path) + ": " + diagnostic.RuleID,
			)
		}
	}
	want := []string{"sample_test.go: copy-into-empty-slice"}
	if !slices.Equal(reported, want) {
		t.Fatalf("test-file diagnostics = %q, want %q", reported, want)
	}
}
