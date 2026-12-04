package rulecatalog_test

import (
	"testing"
)

const redundantMapAccessGuardMessage = "unnecessary guard around map access"

func TestRedundantMapAccessGuardReportsZeroValueGuards(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"sort"
	. "sort"
)

type names []string

func label() string { return "" }

func run(groups map[string][]string, counts map[string]int, totals map[string]float64, texts map[string]string, queries map[string]sort.StringSlice, matrix map[string][][]int, rows [][]int, key, item string, amount float64, flag bool) {
	if _, ok := groups[key]; ok {
		groups[key] = append(groups[key], item, "b")
	} else {
		groups[key] = []string{item, "b"}
	}
	if _, found := (groups)[(key)]; (found) {
		(groups[key]) = (append((groups[key]), (item)))
	} else {
		groups[key] = names{item}
	}
	if _, ok := counts[key]; ok {
		counts[key] += 4
	} else {
		counts[key] = 4
	}
	if _, ok := counts[key]; ok {
		counts[key]++
	} else {
		counts[key] = 1
	}
	if _, ok := counts[key+"x"]; ok {
		counts[key+"x"]++
	} else {
		counts[key+"x"] = +0x1
	}
	if _, ok := counts[key]; ok {
		counts[key]++
	} else {
		counts[key] = -(-1)
	}
	if _, ok := texts[key]; ok {
		texts[key] += item
	} else {
		texts[key] = item
	}
	if _, ok := totals[key]; ok {
		totals[key] += 2.5
	} else {
		totals[key] = 2.5
	}
	if _, ok := totals[key]; ok {
		totals[key] += amount
	} else {
		totals[key] = amount
	}
	if _, ok := groups[key]; ok {
		groups[key] = append(groups[key], label())
	} else {
		groups[key] = []string{label()}
	}
	if _, ok := counts[key]; ok {
		counts[key] += len(label())
	} else {
		counts[key] = len(label())
	}
	if _, ok := queries[key]; ok {
		queries[key] = append(queries[key], item)
	} else {
		queries[key] = sort.StringSlice{item}
	}
	if _, ok := matrix[key]; ok {
		matrix[key] = append(matrix[key], rows[0][1:], rows[len(rows)-1][:1:1])
	} else {
		matrix[key] = [][]int{rows[0][1:], rows[len(rows)-1][:1:1]}
	}
	if flag {
	} else if _, ok := counts[key]; ok {
		counts[key]++
	} else {
		counts[key] = 1
	}
	if _, ok := counts[key]; ok {
		// lost comment
		counts[key]++
	} else {
		counts[key] = 1
	}
	if _, ok := groups[key]; ok {
		groups[key] = append(groups[key],
			item)
	} else {
		groups[key] = []string{item}
	}
	if _, ok := groups[key]; ok {
		groups[key] = append(groups[key], item)
	} else {
		groups[key] = StringSlice{item}
	}
}

func generic[V int | float64](values map[string]V, key string, value V) {
	if _, ok := values[key]; ok {
		values[key] += value
	} else {
		values[key] = value
	}
}
`
	result := runOnePedanticRule(t, "redundant-map-access-guard", input)
	checkRedundantGuardDiagnostics(
		t,
		"redundant-map-access-guard",
		"remove-map-access-guard",
		redundantMapAccessGuardMessage,
		input,
		result,
		[]redundantGuardWant{
			{
				line: 13,
				fix: "groups[key] = append(groups[key], item, \"b\")",
				suggestion: true,
			},
			{
				line: 18,
				fix: "(groups[key]) = (append((groups[key]), (item)))",
				suggestion: true,
			},
			{line: 23, fix: "counts[key] += 4"},
			{line: 28, fix: "counts[key]++"},
			{line: 33, fix: "counts[key+\"x\"]++"},
			{line: 38, fix: "counts[key]++"},
			{line: 43, fix: "texts[key] += item"},
			{line: 48, fix: "totals[key] += 2.5"},
			{line: 53},
			{line: 58},
			{line: 63},
			{line: 68},
			{line: 73},
			{line: 79},
			{line: 84, withheld: true},
			{
				line: 90,
				fix: "groups[key] = append(groups[key],\n\t\titem)",
				suggestion: true,
			},
			{line: 96},
			{line: 104},
		},
	)
	fixed, after := applyRedundantGuardFixes(t, "redundant-map-access-guard", input, result)
	if len(after.Files[0].Diagnostics) != 9 {
		t.Fatalf("redundant-map-access-guard after fixes = %#v\n%s", after, fixed)
	}
}

func TestRedundantMapAccessGuardIgnoresOtherShapes(t *testing.T) {
	t.Parallel()

	input := `package sample

func label() string { return "" }

func variadic(...any) any { return nil }

func run(groups map[string][]string, anys map[string][]any, counts map[string]int, totals map[string]float64, key, other, item string, items []any, ok bool, flags map[bool][]bool, keys map[string]int) {
	if _, ok := groups[key]; ok {
		groups[key] = append(groups[key])
	} else {
		groups[key] = []string{}
	}
	if _, ok := anys[key]; ok {
		anys[key] = append(anys[key], items...)
	} else {
		anys[key] = []any{items}
	}
	if _, ok := anys[key]; ok {
		anys[key] = append(anys[key], ok)
	} else {
		anys[key] = []any{ok}
	}
	if _, ok := anys[key]; ok {
		anys[key] = append(anys[key], variadic(items...))
	} else {
		anys[key] = []any{variadic(items)}
	}
	if _, ok := anys[key]; ok {
		anys[key] = append(anys[key], variadic(1, 2))
	} else {
		anys[key] = []any{variadic(1)}
	}
	if _, ok := anys[key]; ok {
		anys[key] = append(anys[key], variadic(1))
	} else {
		anys[key] = []any{variadic(2)}
	}
	if _, ok := groups[key]; ok {
		groups[key] = append(groups[key], item)
	} else {
		groups[key] = []string{item, item}
	}
	if _, ok := groups[key]; ok {
		groups[key] = append(groups[key], item)
	} else {
		groups[key] = []string{other}
	}
	if _, ok := groups[key]; ok {
		groups[key] = append(groups[other], item)
	} else {
		groups[key] = []string{item}
	}
	if _, ok := groups[key]; ok {
		groups[other] = append(groups[other], item)
	} else {
		groups[key] = []string{item}
	}
	if _, ok := groups[key]; ok {
		groups[key] = append(groups[key], item)
	} else {
		groups[key] = nil
	}
	if _, ok := groups[key]; ok {
		groups[key] = groups[other]
	} else {
		groups[key] = []string{item}
	}
	if _, ok := counts[key[:len(key)]]; ok {
		counts[key[:len(key)]]++
	} else {
		counts[key[:len(key)]] = 1
	}
	if _, ok := groups[label()]; ok {
		groups[label()] = append(groups[label()], item)
	} else {
		groups[label()] = []string{item}
	}
	if _, ok := counts[key]; ok {
		counts[key] += 4
	} else {
		counts[key] = 3
	}
	if _, ok := counts[key]; ok {
		counts[key] -= 1
	} else {
		counts[key] = 1
	}
	if _, ok := counts[key]; ok {
		counts[key]--
	} else {
		counts[key] = 1
	}
	if _, ok := counts[key]; ok {
		counts[key]++
	} else {
		counts[key] = 2
	}
	if _, ok := counts[key]; ok {
		counts[key]++
	} else {
		counts[key] = keys[key]
	}
	if _, ok := totals[key]; ok {
		totals[key]++
	} else {
		totals[key] = 1.0
	}
	if _, ok := counts[key]; ok {
		counts[key]++
	} else if ok {
		counts[key] = 1
	}
	if _, ok := counts[key]; ok {
		counts[key]++
	} else {
		counts[key] = 1
		counts[other] = 1
	}
	if _, ok := counts[key]; ok {
		counts[key]++
	} else {
		counts[other] = 1
	}
	if _, ok := counts[key]; ok {
		counts[key]++
	} else {
		counts[key], counts[other] = 1, 1
	}
	if _, ok := counts[key]; ok {
		counts[key], counts[other] = 1, 1
	} else {
		counts[key] = 1
	}
	if _, ok := counts[key]; ok {
		_ = counts[key]
	} else {
		counts[key] = 1
	}
	if _, ok := counts[key]; ok {
		label()
	} else {
		counts[key] = 1
	}
	if _, ok := counts[key]; ok {
		counts[key]++
	} else {
		label()
	}
	if _, ok := counts[key]; !ok {
		counts[key]++
	} else {
		counts[key] = 1
	}
	if _, ok := flags[ok]; ok {
		flags[ok] = append(flags[ok], true)
	} else {
		flags[ok] = []bool{true}
	}
	if _, ok := groups[key]; ok {
		groups[key] = append(groups[key], item)
	} else {
		groups[key] = []string{0: item}
	}
	{
		append := func(values []string, value string) []string { return values }
		if _, ok := groups[key]; ok {
			groups[key] = append(groups[key], item)
		} else {
			groups[key] = []string{item}
		}
	}
}
`
	result := runOnePedanticRule(t, "redundant-map-access-guard", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("redundant-map-access-guard negative result = %#v", result)
	}
}
