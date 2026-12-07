package rulecatalog_test

import (
	"go/ast"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

// newMapInsteadOfClearInput adapts clippy's new_instead_of_clear to Go maps:
// a local map whose value never leaves the variable is replaced by a fresh
// empty map, which clear would empty in place. The near misses share the map
// or start from nil, where clear would change what the program does.
const newMapInsteadOfClearInput = `package sample

type state struct{ m map[int]int }

type set map[string]bool

func (s set) add(key string) { s[key] = true }

var global = map[int]int{}

func process(map[string]bool) {}

func words(lines [][]string) int {
	seen := make(map[string]bool)
	total := 0
	for _, line := range lines {
		if seen == nil || nil != seen {
			total--
		}
		seen = make(map[string]bool)
		for _, word := range line {
			if !seen[word] {
				seen[word] = true
				total++
			}
		}
	}
	return total
}

func batches(groups [][]int) int {
	counts := map[int]int{}
	n := 0
	for _, group := range groups {
		for _, value := range group {
			counts[value]++
		}
		for key := range counts {
			n += key
		}
		n += len(counts)
		delete(counts, 0)
		counts = map[int]int{}
	}
	return n
}

func declared() int {
	var m = make(map[int]bool, 4)
	m[1] = true
	m = make(map[int]bool, 8)
	return len(m)
}

func shadowedClear() int {
	clear := 0
	m := map[int]int{}
	m[1] = clear
	m = map[int]int{}
	return len(m)
}

func startsNil() int {
	var m map[int]int
	m = make(map[int]int)
	m[1] = 1
	m = make(map[int]int)
	return len(m)
}

func passed() {
	m := make(map[string]bool)
	process(m)
	m = make(map[string]bool)
	process(m)
}

func returned() map[int]int {
	m := map[int]int{}
	m[1] = 1
	m = map[int]int{}
	return m
}

func copied() int {
	m := map[int]int{1: 1}
	old := m
	m = map[int]int{}
	return len(old) + len(m)
}

func captured() int {
	m := map[int]int{}
	add := func() { m[1] = 1 }
	add()
	m = map[int]int{}
	return len(m)
}

func addressed() int {
	m := map[int]int{}
	p := &m
	m = map[int]int{}
	return len(*p)
}

func insideRange() int {
	m := map[int]int{1: 1, 2: 2}
	n := 0
	for key := range m {
		n += key
		m = map[int]int{}
	}
	return n
}

func field(s *state) {
	s.m = map[int]int{}
}

func packageVariable() {
	global = map[int]int{}
}

func parameter(m map[int]int) int {
	m = map[int]int{}
	return len(m)
}

func fromCall() int {
	m := make(map[int]int)
	m = buildMap()
	m = make(map[int]int)
	return len(m)
}

func buildMap() map[int]int { return map[int]int{} }

func slice() int {
	values := make([]int, 0)
	values = make([]int, 0)
	return len(values)
}

func namedType() int {
	m := set{}
	m = map[string]bool{}
	return len(m)
}

func otherMap(other map[int]int) int {
	m := map[int]int{}
	m = other
	m = map[int]int{}
	return len(m)
}

func nonEmpty() int {
	m := map[int]int{}
	m = map[int]int{1: 1}
	return len(m)
}

func methodReceiver() int {
	m := set{}
	m.add("x")
	m = set{}
	return len(m)
}

func composite() state {
	m := map[int]int{}
	m = map[int]int{}
	return state{m: m}
}

func sent(out chan map[int]int) {
	m := map[int]int{}
	out <- m
	m = map[int]int{}
	_ = len(m)
}

func multiple() int {
	m := map[int]int{}
	n := 0
	m, n = map[int]int{}, 1
	return len(m) + n
}
`

func TestNewMapInsteadOfClearReportsUnsharedLocalMaps(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "new-map-instead-of-clear", newMapInsteadOfClearInput)
	assertRuleRanges(
		t,
		newMapInsteadOfClearInput,
		result,
		"new-map-instead-of-clear",
		"new-map-instead-of-clear",
		[]string{
			"seen = make(map[string]bool)",
			"counts = map[int]int{}",
			"m = make(map[int]bool, 8)",
			"m = map[int]int{}",
		},
	)
	for index, diagnostic := range result.Files[0].Diagnostics {
		shadowed := index == 3
		if diagnostic.Message !=
			"this replaces a map that nothing else shares with a new empty one" ||
			len(diagnostic.Fixes) == 1 == shadowed ||
			!shadowed &&
				(diagnostic.Fixes[0].Name != "use-clear" ||
					diagnostic.Fixes[0].Safety != rules.FixSafe) {
			t.Fatalf("new-map-instead-of-clear diagnostic[%d] = %#v", index, diagnostic)
		}
	}
	applied := applyAllSafeFixes(t, result)
	for _, want := range
		[]string{
			"\t\tclear(seen)\n",
			"\t\tclear(counts)\n",
			"\tclear(m)\n\treturn len(m)\n}\n\nfunc shadowedClear",
			"\tm[1] = clear\n\tm = map[int]int{}\n",
		} {
		if !strings.Contains(applied, want) {
			t.Fatalf("fixed source lacks %q:\n%s", want, applied)
		}
	}
}

func TestNewMapInsteadOfClearRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewNewMapInsteadOfClearRule().(rules.TypesRule)
	if _, err := rule.RunTypes(nil, &ast.AssignStmt{}); err == nil {
		t.Fatal("new-map-instead-of-clear accepted a missing context")
	}
}
