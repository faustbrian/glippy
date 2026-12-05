package rulecatalog_test

import (
	"testing"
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
`
	result := runOnePedanticRule(t, "shared-append-base", input)
	assertRuleRanges(
		t,
		input,
		result,
		"shared-append-base",
		"shared-append-base",
		[]string{`append(prefix, "right")`, `append(prefix, "other")`},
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
`
	result := runOnePedanticRule(t, "copy-into-empty-slice", input)
	assertRuleRanges(
		t,
		input,
		result,
		"copy-into-empty-slice",
		"copy-into-empty-slice",
		[]string{"copy(made, source)", "copy(declared, source)", "copy(literal, source)"},
	)
	if result.Files[0].Diagnostics[0].Message !=
		"copy into made copies nothing, because made has length zero" {
		t.Fatalf("copy-into-empty-slice message = %q", result.Files[0].Diagnostics[0].Message)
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
`
	result := runOnePedanticRule(t, "lost-map-value-update", input)
	assertRuleRanges(
		t,
		input,
		result,
		"lost-map-value-update",
		"lost-map-value-update",
		[]string{"value.Status", "value.Count", "value.Totals[0]"},
	)
	if result.Files[0].Diagnostics[0].Message !=
		"value.Status changes a copy of a map value that is never stored back, so the map keeps the old value" {
		t.Fatalf("lost-map-value-update message = %q", result.Files[0].Diagnostics[0].Message)
	}
}
