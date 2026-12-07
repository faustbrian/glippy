package rulecatalog_test

import (
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

const staleElementPointerInput = `package sample

type entry struct {
	name  string
	count int
	next  *entry
}

type holder struct{ items []entry }

func last(items []entry, value entry) {
	current := &items[len(items)-1]
	items = append(items, value)
	current.count++
}

func field(items []entry, value entry) string {
	name := &items[0].name
	items = append(items, value)
	return *name
}

func conditional(items []entry, value entry, grow bool) {
	var first = &items[0]
	if grow {
		items = append(items, value)
	}
	first.count = 1
}

func looped(items []entry, values []entry) {
	for _, value := range values {
		pointer := &items[0]
		items = append(items, value)
		pointer.count = value.count
	}
}

func closure(items []entry, value entry) func() int {
	pointer := &items[0]
	items = append(items, value)
	return func() int { return pointer.count }
}

func beforeOnly(items []entry, value entry) []entry {
	pointer := &items[0]
	pointer.count++
	items = append(items, value)
	return items
}

func retaken(items []entry, value entry) {
	pointer := &items[0]
	items = append(items, value)
	pointer = &items[0]
	pointer.count++
}

func returned(items []entry, value entry, grow bool) []entry {
	pointer := &items[0]
	if grow {
		items = append(items, value)
		return items
	}
	pointer.count++
	return items
}

func otherSlice(items, others []entry, value entry) {
	pointer := &items[0]
	others = append(items, value)
	pointer.count++
	_ = others
}

func replaced(items, others []entry, value entry) {
	pointer := &items[0]
	items = others
	items = append(items, value)
	pointer.count++
}

func array(items [4]entry) {
	pointer := &items[0]
	pointer.count++
}

func pointers(items []*entry, value *entry) {
	element := items[0]
	follow := &items[0].next
	items = append(items, value)
	element.count++
	_ = follow
}

func fieldSlice(h *holder, value entry) {
	pointer := &h.items[0]
	h.items = append(h.items, value)
	pointer.count++
}

func readInAppend(items []entry) {
	pointer := &items[0]
	items = append(items, *pointer)
}

func grown(items []entry, value entry, grow func([]entry, entry) []entry) {
	pointer := &items[0]
	items = grow(items, value)
	pointer.count++
}

func misc(items []entry, value entry, lookup func() (*entry, bool)) {
	found, ok := lookup()
	local := value
	other := &local
	global := &shared[0]
	count := 0
	count += 1
	items = append(items, value)
	_, _, _, _, _ = found, ok, other, global, count
}

var shared []entry

func rangedPointer(items []entry, value entry, pointers []*entry) {
	pointer := &items[0]
	items = append(items, value)
	for _, pointer = range pointers {
		pointer.count--
	}
}

func branches(items []entry, value entry, flag bool) {
	pointer := &items[0]
	if flag {
		value.count++
	} else {
		value.count--
	}
	items = append(items, value)
	switch flag {
	default:
	}
	pointer.count += 2
}
`

func TestStaleElementPointerReportsUseAfterAppend(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "stale-element-pointer", staleElementPointerInput)
	// Each use is the identifier at the start of, or after the prefix in,
	// a statement that occurs once in the input.
	uses := []struct {
		statement, prefix, name string
	}{
		{"current.count++", "", "current"},
		{"return *name", "return *", "name"},
		{"first.count = 1", "", "first"},
		{"pointer.count = value.count", "", "pointer"},
		{
			"return func() int { return pointer.count }",
			"return func() int { return ",
			"pointer",
		},
		{"pointer.count += 2", "", "pointer"},
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(uses) {
		t.Fatalf("stale-element-pointer diagnostics = %#v", diagnostics)
	}
	for index, use := range uses {
		if strings.Count(staleElementPointerInput, use.statement) != 1 {
			t.Fatalf("statement %q is not unique", use.statement)
		}
		start := strings.Index(staleElementPointerInput, use.statement) + len(use.prefix)
		got := diagnostics[index]
		if got.RuleID != "stale-element-pointer" ||
			got.MessageKey != "stale-element-pointer" ||
			got.Range.Start != start ||
			got.Range.End != start + len(use.name) {
			t.Fatalf("stale-element-pointer diagnostic[%d] = %#v", index, got)
		}
	}
	diagnostic := diagnostics[0]
	if diagnostic.Message !=
		"current points into the array items had before the append, which may have moved items to a new array" ||
		len(diagnostic.Related) != 2 ||
		diagnostic.Related[0].Label != "element address taken here" ||
		diagnostic.Related[1].Label != "append may reallocate items here" ||
		len(diagnostic.Fixes) != 0 {
		t.Fatalf("stale-element-pointer diagnostic = %#v", diagnostic)
	}
}

func TestStaleElementPointerRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewStaleElementPointerRule().(rules.ControlFlowRule)
	if _, err := rule.RunControlFlow(nil); err == nil {
		t.Fatal("stale-element-pointer accepted a missing context")
	}
}
