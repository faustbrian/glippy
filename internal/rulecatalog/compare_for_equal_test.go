package rulecatalog_test

import (
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

const compareForEqualInput = `package sample

import (
	"bytes"
	b "bytes"
)

const zero = 0

func pair() ([]byte, []byte) { return nil, nil }

func run(left, right []byte) []bool {
	return []bool{
		bytes.Compare(nil, nil) == 0,
		bytes.Compare(left, right) != 0,
		(bytes.Compare(left, right)) == zero,
		b.Compare(left, right) != 0,
		bytes.Compare(pair()) == 0,
		bytes.Compare(left /* got */, right) == 0,
		bytes.Compare(left, right) == /* equal */ 0,
	}
}

type same bool

func named(left, right []byte) same {
	return bytes.Compare(left, right) == 0
}
`

func TestCompareForEqualReportsEqualityTestsWithSafeFixes(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "compare-for-equal", compareForEqualInput)
	equal := func(text, replacement string) expectedSimplification {
		call := replacement[:strings.Index(replacement, "(")]
		return expectedSimplification{
			text: text,
			message: "use " + call + " to test byte slices for equality",
			replacement: replacement,
		}
	}
	assertSimplifications(
		t,
		compareForEqualInput,
		result,
		"compare-for-equal",
		"use-bytes-equal",
		[]expectedSimplification{
			equal("bytes.Compare(nil, nil) == 0", "bytes.Equal(nil, nil)"),
			equal("bytes.Compare(left, right) != 0", "!bytes.Equal(left, right)"),
			equal("(bytes.Compare(left, right)) == zero", "bytes.Equal(left, right)"),
			equal("b.Compare(left, right) != 0", "!b.Equal(left, right)"),
			equal("bytes.Compare(pair()) == 0", "bytes.Equal(pair())"),
			equal(
				"bytes.Compare(left /* got */, right) == 0",
				"bytes.Equal(left /* got */, right)",
			),
			{
				text: "bytes.Compare(left, right) == /* equal */ 0",
				message: "use bytes.Equal to test byte slices for equality",
				withheld: true,
			},
			{
				text: "bytes.Compare(left, right) == 0",
				message: "use bytes.Equal to test byte slices for equality",
			},
		},
	)
	fixed := strings.
		NewReplacer(
			"bytes.Compare(nil, nil) == 0",
			"bytes.Equal(nil, nil)",
			"bytes.Compare(left, right) != 0",
			"!bytes.Equal(left, right)",
			"(bytes.Compare(left, right)) == zero",
			"bytes.Equal(left, right)",
			"b.Compare(left, right) != 0",
			"!b.Equal(left, right)",
			"bytes.Compare(pair()) == 0",
			"bytes.Equal(pair())",
			"bytes.Compare(left /* got */, right) == 0",
			"bytes.Equal(left /* got */, right)",
		).
		Replace(compareForEqualInput)
	assertFixedSourceIsClean(t, compareForEqualInput, result, "compare-for-equal", fixed)
}

func TestCompareForEqualIgnoresOrderingAndOtherComparisons(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"bytes"
	"strings"
)

type sorter struct{}

func (sorter) Compare([]byte, []byte) int { return 0 }

func run(left, right []byte, limit int, s sorter) []bool {
	return []bool{
		bytes.Compare(left, right) > 0,
		bytes.Compare(left, right) < 0,
		bytes.Compare(left, right) <= 0,
		bytes.Compare(left, right) == 1,
		bytes.Compare(left, right) == limit,
		0 == bytes.Compare(left, right),
		strings.Compare("", "") == 0,
		bytes.Index(left, right) == 0,
		s.Compare(left, right) == 0,
	}
}
`
	result := runOnePedanticRule(t, "compare-for-equal", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("compare-for-equal negative result = %#v", result)
	}
}

func TestCompareForEqualMetadata(t *testing.T) {
	t.Parallel()

	assertSimplificationMetadata(
		t,
		"compare-for-equal",
		[]rules.NodeKind{rules.NodeBinaryExpr},
		"use-bytes-equal",
	)
}

func TestCompareForEqualRejectsMissingTypeInformation(t *testing.T) {
	t.Parallel()

	rule := rules.NewCompareForEqualRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, nil) = %#v, %v", findings, err)
	}
}

func BenchmarkCompareForEqualPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"compare-for-equal",
		"package sample\nimport \"bytes\"\nfunc run(a, b []byte) bool { return bytes.Compare(a, b) == 0 }\n",
	)
}
