package rulecatalog_test

import (
	"testing"
)

const redundantRangeGuardMessage = "unnecessary nil check around range"

func TestRedundantRangeGuardReportsNilChecksAroundRanges(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"os"
	. "os"
)

type ints []int

type stringer interface{ String() string }

func use(...any) {}

func run(values []string, counts map[string]int, flag bool) {
	if values != nil {
		for _, value := range values {
			use(value)
		}
	}
	if (counts) != (nil) {
		for key, count := range (counts) {
			use(key, count)
		}
	}
	if values != nil {
	outer:
		for range values {
			continue outer
		}
	}
	if values != nil {
		for range values {
		}
	} else {
	}
	if Args != nil {
		for range os.Args {
		}
	}
	if values != nil {
		for range values {
			use(` +
		"`raw\n\t\tline`" +
		`, /* kept
		inside */ 1)
		}
	}
	if values != nil { for range values { use(1) } }
	if flag {
	} else if values != nil {
		for range values {
		}
	}
	if values != nil {
		// lost comment
		for range values {
		}
	}
	if values != nil {
		for range values {
		}
	} else {
		// lost comment
	}
}

func generic[S []int | ints, M interface {
	~map[int]int
	stringer
}, L []string](s S, m M, l L) {
	if s != nil {
		for range s {
		}
	}
	if m != nil {
		for range m {
		}
	}
	if l != nil {
		for range l {
		}
	}
}
`
	result := runOnePedanticRule(t, "redundant-range-guard", input)
	checkRedundantGuardDiagnostics(
		t,
		"redundant-range-guard",
		"remove-nil-check",
		redundantRangeGuardMessage,
		input,
		result,
		[]redundantGuardWant{
			{line: 15, fix: "for _, value := range values {\n\t\tuse(value)\n\t}"},
			{
				line: 20,
				fix: "for key, count := range (counts) {\n\t\tuse(key, count)\n\t}",
			},
			{line: 25, fix: "outer:\n\tfor range values {\n\t\tcontinue outer\n\t}"},
			{line: 31, fix: "for range values {\n\t}"},
			{line: 36},
			{
				line: 40,
				fix: "for range values {\n\t\tuse(`raw\n\t\tline`, /* kept\n\t\tinside */ 1)\n\t}",
			},
			{line: 47, fix: "for range values { use(1) }"},
			{line: 49},
			{line: 53, withheld: true},
			{line: 58, withheld: true},
			{line: 70, fix: "for range s {\n\t}"},
			{line: 74, fix: "for range m {\n\t}"},
			{line: 78, fix: "for range l {\n\t}"},
		},
	)
	fixed, after := applyRedundantGuardFixes(t, "redundant-range-guard", input, result)
	if len(after.Files[0].Diagnostics) != 4 {
		t.Fatalf("redundant-range-guard after fixes = %#v\n%s", after, fixed)
	}
}

func TestRedundantRangeGuardIgnoresOtherShapesAndTypes(t *testing.T) {
	t.Parallel()

	input := `package sample

func use(...any) {}

func run(values, others []int, array *[3]int, channel chan int, sequence func(func(int) bool), matrix [][]int) {
	for range values {
	}
	if values != nil {
		values = append(values, 1)
		for range values {
		}
	}
	if nil != values {
		for range values {
		}
	}
	if values == nil {
		for range values {
		}
	}
	if values != nil {
		for range others {
		}
	}
	if values != nil {
		for range values {
		}
	} else {
		use()
	}
	if values := others; values != nil {
		for range values {
		}
	}
	if array != nil {
		for range array {
		}
	}
	if channel != nil {
		for range channel {
		}
	}
	if sequence != nil {
		for range sequence {
		}
	}
	if matrix[0] != nil {
		for range matrix[0] {
		}
	}
	if values != nil {
		use(values)
	}
	if values != nil {
	}
	if len(values) != 0 {
		for range values {
		}
	}
	if values != nil {
		for range values[:] {
		}
	}
}

func generic[C ~chan int](channel C) {
	if channel != nil {
		for range channel {
		}
	}
}
`
	result := runOnePedanticRule(t, "redundant-range-guard", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("redundant-range-guard negative result = %#v", result)
	}
}
