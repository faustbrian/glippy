package rulecatalog_test

import (
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

func TestBenchmarkNInLoopReportsReadsInsideLoop(t *testing.T) {
	t.Parallel()

	findings := runToolingFixture(
		t,
		"benchmark-n-in-loop",
		map[string]string{
			"go.mod": "module example.com/bloop\n\ngo 1.25.0\n",
			"sample/sample.go": "package sample\n\nfunc work(int) {}\n",
			"sample/bench_test.go": `package sample

import "testing"

func BenchmarkLoop(b *testing.B) {
	for b.Loop() {
		work(b.N) //@ diag
		func() { work(b.N) }() //@ diag
		defer func() { b.ReportMetric(float64(b.N), "items/op") }()
		defer work(b.N) //@ diag
		b.Cleanup(func() { work(b.N) })
		report := func() { work(b.N) }
		b.Cleanup(report)
	}
	b.ReportMetric(float64(b.N), "items/op")
}

func BenchmarkClassic(b *testing.B) {
	for i := 0; i < b.N; i++ {
		work(i)
	}
}

func BenchmarkNested(b *testing.B) {
	b.Run("inner", func(inner *testing.B) {
		for inner.Loop() {
			work(b.N)
		}
	})
}

func BenchmarkCondition(b *testing.B) {
	for b.Loop() && b.N < 10 {
		work(b.N)
	}
}

func keep(int) bool { return false }

func done() bool { return true }

type looper struct{}

func (looper) Loop() bool { return false }

func BenchmarkOtherConditions(b *testing.B) {
	for keep(b.N) {
		work(b.N)
	}
	for done() {
		work(b.N)
	}
	for {
		work(b.N)
		break
	}
	var other looper
	for other.Loop() {
		work(b.N)
	}
	for (looper{}).Loop() {
		work(b.N)
	}
}

func BenchmarkBefore(b *testing.B) {
	work(b.N)
	for range 3 {
		work(b.N)
	}
	for b.Loop() {
	}
}
`,
		},
	)
	finding := findings["sample/bench_test.go:7"]
	if finding.text != "b.N" ||
		finding.diagnostic.Message !=
			"b.N is read inside a b.Loop loop, where it does not count the iterations; it holds the total only after Loop returns false" ||
		len(finding.diagnostic.Related) != 1 ||
		finding.diagnostic.Related[0].Label != "the b.Loop loop" {
		t.Fatalf(
			"benchmark-n-in-loop finding = %#v over %q",
			finding.diagnostic,
			finding.text,
		)
	}
}

func TestBenchmarkNInLoopRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewBenchmarkNInLoopRule().(rules.TypesRule)
	if _, err := rule.RunTypes(nil, nil); err == nil {
		t.Fatal("benchmark-n-in-loop accepted a missing context")
	}
}
