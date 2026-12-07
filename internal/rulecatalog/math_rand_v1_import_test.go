package rulecatalog_test

import (
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

func TestMathRandV1ImportReportsTheOriginalAPI(t *testing.T) {
	t.Parallel()

	for _, test := range
		[]struct {
			input string
			want []string
		}{
			{
				input: "package sample\n\nimport \"math/rand\"\n\nfunc pick() int { return rand.Intn(3) }\n",
				want: []string{`"math/rand"`},
			},
			{
				input: "package sample\n\nimport (\n\t\"testing\"\n\n\tlegacy \"math/rand\"\n\tother \"math/rand\"\n)\n\nfunc TestPick(t *testing.T) { _, _ = legacy.Int(), other.Int() }\n",
				want: []string{`legacy "math/rand"`, `other "math/rand"`},
			},
			{
				input: "package sample\n\nimport random \"math/rand/v2\"\n\nfunc choose() int { return random.IntN(3) }\n",
			},
			{
				input: "package sample\n\nimport \"crypto/rand\"\n\nvar _ = rand.Reader\n",
			},
		} {
		diagnostics := runAdoptionSyntaxRule(
			t,
			"math-rand-v1-import",
			test.input,
		).Diagnostics
		if len(diagnostics) != len(test.want) {
			t.Fatalf(
				"math-rand-v1-import diagnostics = %#v, want %v",
				diagnostics,
				test.want,
			)
		}
		for index, diagnostic := range diagnostics {
			if text := test.input[diagnostic.Range.Start:diagnostic.Range.End];
				text != test.want[index] ||
					diagnostic.Message !=
						"math/rand is the original random API; math/rand/v2 replaces it" ||
					diagnostic.Help !=
						"import math/rand/v2: Intn and its siblings become IntN, and the generator needs no seeding" {
				t.Fatalf(
					"math-rand-v1-import diagnostic = %#v over %q",
					diagnostic,
					text,
				)
			}
		}
	}
}

func TestMathRandV1ImportRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewMathRandV1ImportRule().(rules.SyntaxRule)
	if _, err := rule.RunSyntax(nil, nil); err == nil {
		t.Fatal("math-rand-v1-import accepted a missing context")
	}
}
