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
	goBinary, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	log := filepath.Join(bin, "invocations")
	script := "#!/bin/sh\necho \"$*\" >> '" + log + "'\nexec '" + goBinary + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "go"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin + string(os.PathListSeparator) + os.Getenv("PATH"))
	invocations := func() int {
		contents, err := os.ReadFile(log)
		if os.IsNotExist(err) {
			return 0
		}
		if err != nil {
			t.Fatal(err)
		}
		return strings.Count(string(contents), "env GOVERSION\n")
	}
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
