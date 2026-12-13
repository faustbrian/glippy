package analysis

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/faustbrian/glippy/internal/contracts"
	"github.com/faustbrian/glippy/internal/nilability"
	"github.com/faustbrian/glippy/internal/nilability/models"
)

func TestDeclaredNilabilityConversion(t *testing.T) {
	t.Parallel()

	if _, found := declaredNilability(models.Declared{}); found {
		t.Error("an empty declaration was converted")
	}
	if writes, found := declaredNilability(models.Declared{WritesNothing: true});
		!found || !writes.WritesNothing {
		t.Errorf("a writes-nothing declaration converted to %+v, %v", writes, found)
	}
	condition := contracts.ConditionNil
	truth := contracts.ConditionTrue
	falsity := contracts.ConditionFalse
	nonNil := contracts.ConditionNonNil
	declared, found := declaredNilability(
		models.Declared{
			NoReturn: true,
			Results: map[int]models.Result{
				0: {State: &contracts.NilResult{State: contracts.ResultNonNil}},
				1: {State: &contracts.NilResult{State: contracts.ResultMayNil}},
				2: {
					State: &contracts.NilResult{
						State: contracts.ResultFromParams,
						Params: []int{0, 2},
					},
				},
				3: {State: &contracts.NilResult{State: contracts.ResultUnknown}},
				4: {
					NilError: []contracts.NilErrorRelation{
						{
							Value: 4,
							Error: 6,
							WhenErrorNil: contracts.NilStateNonNil,
						},
					},
				},
				5: {
					NilError: []contracts.NilErrorRelation{
						{
							Value: 5,
							Error: 6,
							WhenErrorNil: contracts.NilStateNil,
						},
					},
				},
				7: {
					NilError: []contracts.NilErrorRelation{
						{
							Value: 7,
							Error: 6,
							WhenErrorNil: contracts.NilStateNonNil,
							WhenErrorNonNil: contracts.NilStateNonNil,
						},
					},
				},
				8: {
					NilError: []contracts.NilErrorRelation{
						{
							Value: 8,
							Error: 6,
							WhenErrorNonNil: contracts.NilStateNonNil,
						},
					},
				},
				9: {
					NilError: []contracts.NilErrorRelation{
						{
							Value: 9,
							Error: 6,
							WhenErrorNil: contracts.NilStateNonNil,
						},
						{
							Value: 9,
							Error: 10,
							WhenErrorNil: contracts.NilStateNonNil,
						},
					},
				},
				11: {
					State: &contracts.NilResult{
						State: contracts.ResultFromParams,
						Params: []int{63},
					},
				},
			},
			Params: map[int]models.Param{
				-1: {RequiresNonNil: true},
				1: {
					ReturnsOnlyIf: []contracts.ParamCondition{
						{Param: 1, State: condition},
					},
					TrueOnlyIf: []contracts.ParamCondition{
						{Param: 1, State: truth},
					},
				},
				2: {
					AssumesOnlyIf: []contracts.ParamCondition{
						{Param: 2, State: condition},
					},
				},
				3: {
					ReturnsOnlyIf: []contracts.ParamCondition{
						{Param: 3, State: falsity},
					},
					TrueOnlyIf: []contracts.ParamCondition{
						{Param: 3, State: nonNil},
					},
				},
			},
		},
	)
	if !found || !declared.NoReturn {
		t.Fatalf("declared = %+v, %t", declared, found)
	}
	want := map[int]nilability.Result{
		0: {State: nilability.ResultNonNil},
		1: {State: nilability.ResultMayNil},
		2: {State: nilability.ResultFromParams, Params: 0b1010, Floor: nilability.NonNil},
		3: {State: nilability.ResultUnknown},
		4: {State: nilability.ResultNilWithError, Guards: 1 << 6},
		5: {State: nilability.ResultMayNil},
		7: {State: nilability.ResultNonNil},
		8: {State: nilability.ResultUnknown},
		// Two relations unite their guards: nil where either error failed.
		9: {State: nilability.ResultNilWithError, Guards: 1 << 6 | 1 << 10},
		11: {State: nilability.ResultUnknown},
	}
	for index, result := range want {
		if declared.Results[index] != result {
			t.Errorf(
				"result %d = %+v, want %+v",
				index,
				declared.Results[index],
				result,
			)
		}
	}
	if !declared.Params[-1].Demands.Has(nilability.SinkDemandedParam) {
		t.Errorf("receiver demand = %+v", declared.Params[-1])
	}
	if _, found := declared.Params[1]; found {
		t.Error("a parameter with only conditions got a demand")
	}
	if !slices.Contains(
		declared.ReturnsOnlyIf,
		nilability.Condition{Param: 1, Holds: nilability.ConditionNil},
	) ||
		!slices.Contains(
			declared.ReturnsOnlyIf,
			nilability.Condition{Param: 3, Holds: nilability.ConditionFalse},
		) ||
		!slices.Contains(
			declared.TrueOnlyIf,
			nilability.Condition{Param: 1, Holds: nilability.ConditionTrue},
		) ||
		!slices.Contains(
			declared.TrueOnlyIf,
			nilability.Condition{Param: 3, Holds: nilability.ConditionNonNil},
		) ||
		len(declared.AssumesOnlyIf) != 1 ||
		declared.AssumesOnlyIf[0].Param != 2 {
		t.Errorf(
			"conditions = %+v %+v %+v",
			declared.ReturnsOnlyIf,
			declared.TrueOnlyIf,
			declared.AssumesOnlyIf,
		)
	}
}

func TestStandardImportPath(t *testing.T) {
	t.Parallel()

	for path, want := range
		map[string]bool{
			"errors": true,
			"net/url": true,
			"example.com/project": false,
			"command-line-arguments": false,
			"": false,
		} {
		if standardImportPath(path) != want {
			t.Errorf("standardImportPath(%q) = %t", path, !want)
		}
	}
}

// TestGoCommandVersionUsesTheLoadEnvironment checks that the version is
// asked under the load's environment, which pins the local toolchain, not
// one a GOTOOLCHAIN setting would switch to.
func TestGoCommandVersionUsesTheLoadEnvironment(t *testing.T) {
	t.Parallel()

	version, err := goCommandVersion(
		context.Background(),
		PackageLoadOptions{
			Dir: t.TempDir(),
			Env: append(os.Environ(), "GOTOOLCHAIN=go1.999.0"),
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(version, "go1.") ||
		strings.Contains(version, "999") ||
		strings.Contains(version, " ") {
		t.Errorf("version = %q", version)
	}
}

// TestGoCommandVersionAsksOncePerDirectoryAndEnvironment checks that the
// go command is asked for its version once per directory and environment,
// however many loads and goroutines ask, through a go command on PATH that
// counts its own invocations.
func TestGoCommandVersionAsksOncePerDirectoryAndEnvironment(t *testing.T) {
	_, invocations := countingGoCommand(t, "")
	first := PackageLoadOptions{Dir: t.TempDir()}
	var group sync.WaitGroup
	versions := make([]string, 8)
	errs := make([]error, len(versions))
	for index := range versions {
		group.Go(
			func() {
				versions[index], errs[index] = goCommandVersion(
					context.Background(),
					first,
				)
			},
		)
	}
	group.Wait()
	for index, version := range versions {
		if errs[index] != nil {
			t.Fatal(errs[index])
		}
		if version != versions[0] || !strings.HasPrefix(version, "go1.") {
			t.Fatalf("versions = %q", versions)
		}
	}
	if got := invocations(); got != 1 {
		t.Fatalf("go env GOVERSION ran %d times for one directory", got)
	}
	second := PackageLoadOptions{Dir: t.TempDir()}
	if _, err := goCommandVersion(context.Background(), second); err != nil {
		t.Fatal(err)
	}
	changed := first
	changed.Env = append(os.Environ(), "GLIPPY_TEST_MARKER=1")
	if _, err := goCommandVersion(context.Background(), changed); err != nil {
		t.Fatal(err)
	}
	if got := invocations(); got != 3 {
		t.Fatalf("go env GOVERSION ran %d times for three keys", got)
	}
}

// TestGoCommandVersionAsksAgainWhenTheBinaryIsReplaced checks that a go
// command replaced at the same path, as a long-lived editor session can
// see, is asked again instead of serving the old binary's version.
func TestGoCommandVersionAsksAgainWhenTheBinaryIsReplaced(t *testing.T) {
	install, invocations := countingGoCommand(t, "")
	options := PackageLoadOptions{Dir: t.TempDir()}
	if _, err := goCommandVersion(context.Background(), options); err != nil {
		t.Fatal(err)
	}
	install("# replaced\n")
	if _, err := goCommandVersion(context.Background(), options); err != nil {
		t.Fatal(err)
	}
	if got := invocations(); got != 2 {
		t.Fatalf("go env GOVERSION ran %d times across a replacement", got)
	}
}

// TestGoCommandVersionDoesNotKeepAFailedAsk checks that a failed ask
// returns its error and leaves the next load to ask again.
func TestGoCommandVersionDoesNotKeepAFailedAsk(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "failed")
	_, invocations := countingGoCommand(
		t,
		"if [ ! -e '" + marker + "' ]; then : > '" + marker + "'; exit 1; fi\n",
	)
	options := PackageLoadOptions{Dir: t.TempDir()}
	if _, err := goCommandVersion(context.Background(), options); err == nil {
		t.Fatal("the failing go command reported a version")
	}
	version, err := goCommandVersion(context.Background(), options)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(version, "go1.") {
		t.Fatalf("version = %q", version)
	}
	if got := invocations(); got != 2 {
		t.Fatalf("go env GOVERSION ran %d times after a failure", got)
	}
}

// countingGoCommand puts first on PATH a go command that logs each
// invocation, runs prelude, and then runs the real go command. It returns
// a function that installs the command again with another prelude at the
// same path, and one that counts the version asks so far.
func countingGoCommand(
	t *testing.T,
	prelude string,
) (install func(string), invocations func() int) {
	t.Helper()
	goBinary, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	log := filepath.Join(bin, "invocations")
	install = func(prelude string) {
		script := "#!/bin/sh\necho \"$*\" >> '" +
			log +
			"'\n" +
			prelude +
			"exec '" +
			goBinary +
			"' \"$@\"\n"
		// A new file renamed over the old one replaces the binary without
		// writing to a file that may still be executing, which Linux
		// refuses with ETXTBSY (golang/go#22315), and gives it a new inode.
		staged, err := os.CreateTemp(bin, "go-*")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := staged.WriteString(script); err != nil {
			t.Fatal(err)
		}
		if err := staged.Chmod(0o755); err != nil {
			t.Fatal(err)
		}
		if err := staged.Close(); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(staged.Name(), filepath.Join(bin, "go")); err != nil {
			t.Fatal(err)
		}
	}
	install(prelude)
	t.Setenv("PATH", bin + string(os.PathListSeparator) + os.Getenv("PATH"))
	invocations = func() int {
		contents, err := os.ReadFile(log)
		if os.IsNotExist(err) {
			return 0
		}
		if err != nil {
			t.Fatal(err)
		}
		return strings.Count(string(contents), "env GOVERSION\n")
	}
	return install, invocations
}
