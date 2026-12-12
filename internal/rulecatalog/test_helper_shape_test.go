package rulecatalog_test

import (
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

func TestTestHelperShapeReportsMisplacedHelperAndParameters(t *testing.T) {
	t.Parallel()

	findings := runToolingFixture(
		t,
		"test-helper-shape",
		map[string]string{
			"go.mod": "module example.com/helpers\n\ngo 1.25.0\n",
			"sample/sample.go": "package sample\n",
			"sample/helpers_test.go": `package sample

import (
	"context"
	"testing"
)

type suite struct{}

func lateHelper(t *testing.T, ok bool) { //@ diag
	if !ok {
		t.Helper()
		t.Fatal("late")
	}
}

func lastParameter(ok bool, t *testing.T) { //@ diag
	t.Helper()
}

func renamed(test *testing.T) { //@ diag
	test.Helper()
}

func renamedTB(t testing.TB) { //@ diag
	t.Helper()
}

func (suite) lateMethod(b *testing.B) { //@ diag
	b.Log("first")
	b.Helper()
}

func afterContext(ctx context.Context, t *testing.T) {
	t.Helper()
	_ = ctx
}

func good(t *testing.T) {
	t.Helper()
	t.Log("ok")
}

func goodTB(tb testing.TB, f *testing.F) {
	tb.Helper()
	_ = f
}

func neverHelped(t *testing.T) { t.Log("left to missing-test-helper-call") }

func unnamed(int, *testing.T) {} //@ diag

func blank(_ *testing.T) {}

func otherHelper(t *testing.T, other *testing.T) {
	t.Helper()
	other.Helper()
}

func namedBody(test *testing.T) { test.Fatal("a subtest body") }

func TestRuns(t *testing.T) { t.Run("named", namedBody) }

func TestNamed(test *testing.T) { test.Log("an entry point") }

func noTesting(ok bool) bool { return ok }

func otherFirst(t *testing.T, other *testing.T) { //@ diag
	other.Helper()
	t.Helper()
}

func receiveFirst(t *testing.T, done chan int) { //@ diag
	<-done
	t.Helper()
}
`,
		},
	)
	for line, want := range
		map[string]string{
			"sample/helpers_test.go:10": "lateHelper calls t.Helper() after other statements, so a failure before it names this function's line",
			"sample/helpers_test.go:17": "the *testing.T parameter of lastParameter is not its first parameter, or second after a context.Context",
			"sample/helpers_test.go:21": "the *testing.T parameter of renamed is named test instead of t",
			"sample/helpers_test.go:25": "the testing.TB parameter of renamedTB is named t instead of tb",
			"sample/helpers_test.go:29": "(suite).lateMethod",
			"sample/helpers_test.go:51": "the *testing.T parameter of unnamed is not its first parameter, or second after a context.Context",
		} {
		finding, found := findings[line]
		if !found || want != "(suite).lateMethod" && finding.diagnostic.Message != want {
			t.Fatalf("finding %s = %#v, want %q", line, finding, want)
		}
	}
	if findings["sample/helpers_test.go:29"].diagnostic.MessageKey != "helper-call-not-first" ||
		findings["sample/helpers_test.go:21"].diagnostic.Help !=
			"rename the testing parameter to the name thelper expects" {
		t.Fatalf("findings = %#v", findings)
	}
}

func TestTestHelperShapeRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewTestHelperShapeRule().(rules.TypesRule)
	if _, err := rule.RunTypes(nil, nil); err == nil {
		t.Fatal("RunTypes(nil, nil) error = nil")
	}
}
