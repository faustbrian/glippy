package rulecatalog_test

import (
	"testing"
)

const redundantDeleteGuardMessage = "unnecessary guard around call to delete"

func TestRedundantDeleteGuardReportsGuardedDeletes(t *testing.T) {
	t.Parallel()

	input := `package sample

type registry struct{ entries map[string]int }

func key() string { return "" }

func table() map[string]int { return nil }

func run(entries map[string]int, name string, owner registry, shards []map[string]int, flag bool, channel chan string, pointers map[*int]int, number int, funcs map[[1]any]int, names []string) {
	if _, ok := entries[name]; ok {
		delete(entries, name)
	}
	if _, ok := entries[name]; ok {
		delete(entries, name)
	} else {
	}
	if _, found := (entries)[(name)]; (found) {
		(delete((entries), name))
	}
	if _, ok := owner.entries[name]; ok {
		delete(owner.entries, name)
	}
	if _, ok := shards[len(names)][names[0]]; ok {
		delete(shards[len(names)], names[0])
	}
	if _, ok := entries[key()]; ok {
		delete(entries, key())
	}
	if _, ok := table()[name]; ok {
		delete(table(), name)
	}
	if _, ok := entries[<-channel]; ok {
		delete(entries, <-channel)
	}
	if _, ok := pointers[&number]; ok {
		delete(pointers, &number)
	}
	if _, ok := funcs[[1]any{func() {}}]; ok {
		delete(funcs, [1]any{func() {}})
	}
	if _, ok := entries[string(rune(number))]; ok {
		delete(entries, string(rune(number)))
	}
	if flag {
	} else if _, ok := entries[name]; ok {
		delete(entries, name)
	}
	if _, ok := entries[name]; ok {
		// lost comment
		delete(entries, name)
	}
	if _, ok := entries[name]; ok {
		delete(entries /* kept */, name)
	}
}
`
	result := runOnePedanticRule(t, "redundant-delete-guard", input)
	checkRedundantGuardDiagnostics(
		t,
		"redundant-delete-guard",
		"remove-delete-guard",
		redundantDeleteGuardMessage,
		input,
		result,
		[]redundantGuardWant{
			{line: 10, fix: "delete(entries, name)"},
			{line: 13, fix: "delete(entries, name)"},
			{line: 17, fix: "(delete((entries), name))"},
			{line: 20, fix: "delete(owner.entries, name)"},
			{line: 23, fix: "delete(shards[len(names)], names[0])"},
			{line: 26},
			{line: 29},
			{line: 32},
			{line: 35},
			{line: 38, fix: "delete(funcs, [1]any{func() {}})"},
			{line: 41},
			{line: 45},
			{line: 48, withheld: true},
			{line: 52, fix: "delete(entries /* kept */, name)"},
		},
	)
}

func TestRedundantDeleteGuardFixesCompile(t *testing.T) {
	t.Parallel()

	input := `package sample

func run(entries map[string]int, name string) {
	if _, ok := entries[name]; ok {
		delete(entries, name)
	}
	if _, ok := entries[name]; ok {
		delete(entries,
			name)
	}
	if _, ok := entries[name]; ok { delete(entries, name) }
}
`
	result := runOnePedanticRule(t, "redundant-delete-guard", input)
	fixed, after := applyRedundantGuardFixes(t, "redundant-delete-guard", input, result)
	want := `package sample

func run(entries map[string]int, name string) {
	delete(entries, name)
	delete(entries,
		name)
	delete(entries, name)
}
`
	if len(result.Files[0].Diagnostics) != 3 ||
		fixed != want ||
		len(after.Files[0].Diagnostics) != 0 {
		t.Fatalf("redundant-delete-guard fixed source =\n%s\nafter = %#v", fixed, after)
	}
}

func TestRedundantDeleteGuardIgnoresOtherShapes(t *testing.T) {
	t.Parallel()

	input := `package sample

func use(...any) {}

func run(entries map[string]int, others map[string]int, name, other string, ok bool, flags map[bool]int, value any) {
	if _, ok := entries[name]; !ok {
		delete(entries, name)
	}
	if _, ok := entries[name]; ok {
		use("deleting")
		delete(entries, name)
	}
	if count, ok := entries[name]; ok && count > 0 {
		delete(entries, name)
	}
	if count, ok := entries[name]; ok {
		delete(entries, name)
		use(count)
	}
	if _, ok := entries[name]; ok {
		delete(entries, other)
	}
	if _, ok := entries[name]; ok {
		delete(others, name)
	}
	if _, ok := entries[name]; ok {
		delete(entries, name+"")
	}
	if _, ok := entries[name]; ok {
		delete(entries, name)
	} else {
		use("not deleted")
	}
	if _, ok = entries[name]; ok {
		delete(entries, name)
	}
	if _, found := entries[name]; ok {
		delete(entries, name)
	} else if found {
	}
	if _, ok := flags[ok]; ok {
		delete(flags, ok)
	}
	if _, ok := value.(string); ok {
		delete(entries, name)
	}
	if _, ok := entries[name]; ok {
		use(entries, name)
	}
	if _, ok := entries[name]; ok {
		_ = len(entries)
	}
	{
		delete := func(map[string]int, string) {}
		if _, ok := entries[name]; ok {
			delete(entries, name)
		}
	}
}
`
	result := runOnePedanticRule(t, "redundant-delete-guard", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("redundant-delete-guard negative result = %#v", result)
	}
}
