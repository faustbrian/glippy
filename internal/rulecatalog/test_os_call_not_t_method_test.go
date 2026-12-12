package rulecatalog_test

import (
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

func TestTestOSCallNotTMethodReportsProcessState(t *testing.T) {
	t.Parallel()

	findings := runToolingFixture(
		t,
		"test-os-call-not-t-method",
		map[string]string{
			"go.mod": "module example.com/oscalls\n\ngo 1.25.0\n",
			"sample/sample.go": `package sample

import (
	"os"
	"testing"
)

func setUp(t *testing.T) { _ = os.Setenv("A", "1") }
`,
			"sample/env_test.go": `package sample

import (
	"io/ioutil"
	"os"
	"testing"
)

func TestEnvironment(t *testing.T) {
	_ = os.Setenv("A", "1") //@ diag
	_ = os.Chdir("/tmp") //@ diag
	dir, _ := os.MkdirTemp("", "case") //@ diag
	legacy, _ := ioutil.TempDir("", "case") //@ diag
	_, _ = os.MkdirTemp("/var/data", "case")
	file, _ := os.CreateTemp("", "case") //@ diag
	_, _ = os.CreateTemp(dir, "case")
	_ = os.TempDir() //@ diag
	legacyFile, _ := ioutil.TempFile("", "case") //@ diag
	_, _ = file, legacyFile
	_, _ = dir, legacy
	_ = len(dir)
	t.Run("sub", func(t *testing.T) {
		_ = os.Setenv("B", "2") //@ diag
	})
	t.Cleanup(func() { _ = os.Setenv("A", "") })
}

func TestParallel(t *testing.T) {
	t.Parallel()
	_ = os.Setenv("A", "1")
	_ = os.Chdir("/")
	dir, _ := os.MkdirTemp("", "case") //@ diag
	_ = dir
	_, _ = os.CreateTemp("", "case") //@ diag
	_ = os.TempDir() //@ diag
	_, _ = ioutil.TempFile("", "case") //@ diag
	_, _ = ioutil.TempFile(dir, "case")
	_, _ = ioutil.TempDir(dir, "case")
}

func BenchmarkEnvironment(b *testing.B) {
	_ = os.Setenv("A", "1") //@ diag
}

func chdirHelper(tb testing.TB) {
	_ = os.Chdir("/") //@ diag
}

func TestMain(m *testing.M) {
	_ = os.Setenv("A", "1")
	os.Exit(m.Run())
}

func noTesting() { _ = os.Setenv("A", "1") }

func blankTesting(_ *testing.T) { _ = os.Setenv("A", "1") }

func TestParallelParent(t *testing.T) {
	t.Parallel()
	t.Run("sub", func(t *testing.T) {
		_ = os.Setenv("A", "1")
		_ = os.Chdir("/")
		dir, _ := os.MkdirTemp("", "case") //@ diag
		_ = dir
	})
}
`,
		},
	)
	requireToolingFinding(
		t,
		findings,
		"sample/env_test.go:10",
		"os.Setenv changes the environment for the rest of the process; t.Setenv restores it when the test ends",
		`os.Setenv("A", "1")`,
	)
	requireToolingFinding(
		t,
		findings,
		"sample/env_test.go:11",
		"os.Chdir changes the working directory for the rest of the process; t.Chdir restores it when the test ends",
		`os.Chdir("/tmp")`,
	)
	requireToolingFinding(
		t,
		findings,
		"sample/env_test.go:13",
		"ioutil.TempDir leaves the directory behind unless the test removes it; t.TempDir removes it when the test ends",
		`ioutil.TempDir("", "case")`,
	)
	requireToolingFinding(
		t,
		findings,
		"sample/env_test.go:41",
		"os.Chdir changes the working directory for the rest of the process; tb.Chdir restores it when the test ends",
		`os.Chdir("/")`,
	)
	requireToolingFinding(
		t,
		findings,
		"sample/env_test.go:15",
		"os.CreateTemp leaves the file behind in the shared temporary directory unless the test removes it; t.TempDir gives it a directory that is removed when the test ends",
		`os.CreateTemp("", "case")`,
	)
	requireToolingFinding(
		t,
		findings,
		"sample/env_test.go:17",
		"os.TempDir returns the temporary directory every test and process shares; t.TempDir gives the test its own directory and removes it when the test ends",
		`os.TempDir()`,
	)
	if help := findings["sample/env_test.go:15"].diagnostic.Help;
		help != "create the file with os.CreateTemp(t.TempDir(), pattern)" {
		t.Fatalf("test-os-call-not-t-method help = %q", help)
	}
	if help := findings["sample/env_test.go:18"].diagnostic.Help;
		help != "create the file with os.CreateTemp(t.TempDir(), pattern)" {
		t.Fatalf("test-os-call-not-t-method help = %q", help)
	}
	if help := findings["sample/env_test.go:12"].diagnostic.Help; help != "use t.TempDir()" {
		t.Fatalf("test-os-call-not-t-method help = %q", help)
	}
}

func TestTestOSCallNotTMethodRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewTestOSCallNotTMethodRule().(rules.TypesRule)
	if _, err := rule.RunTypes(nil, nil); err == nil {
		t.Fatal("test-os-call-not-t-method accepted a missing context")
	}
}
