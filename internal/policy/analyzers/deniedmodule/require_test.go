package deniedmodule_test

import (
	"fmt"
	"strings"
	"testing"

	"golang.org/x/mod/modfile"

	"github.com/faustbrian/glippy/internal/policy"
	"github.com/faustbrian/glippy/internal/policy/analyzers/deniedmodule"
	"github.com/faustbrian/glippy/internal/policy/modulefile"
)

func TestNewRequireCheckReportsDirectRequirementsOfDeniedModules(t *testing.T) {
	t.Parallel()

	check, err := deniedmodule.NewRequireCheck(
		[]policy.DeniedModulePolicy{
			{
				Module: "legacy.example/errors",
				Reason: " use the standard errors package ",
			},
			{Module: "other.example/m", Reason: "retired", Transitive: true},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	contents := "module example.com/app\n\ngo 1.25\n\n" +
		"require legacy.example/errors v1.0.0\n\n" +
		"require (\n" +
		"\tlegacy.example/errors/wrap v1.1.0 // the wrapper\n" +
		"\n" +
		"\tother.example/m v1.0.0 // indirect\n" +
		"\tother.example/m/v2 v2.0.0\n" +
		"\tlegacy.example/errorsx v1.0.0\n" +
		")\n"
	file, err := modfile.Parse("go.mod", []byte(contents), nil)
	if err != nil {
		t.Fatal(err)
	}
	findings, err := check(file)
	if err != nil {
		t.Fatal(err)
	}
	direct := strings.Index(contents, "require legacy")
	nested := strings.Index(contents, "legacy.example/errors/wrap")
	want := []modulefile.Finding{
		{
			Start: direct,
			End: direct + len("require legacy.example/errors v1.0.0"),
			Key: "legacy.example/errors",
			Message: "architecture/module-require-deny: go.mod requires denied module " +
				"legacy.example/errors: use the standard errors package",
		},
		{
			Start: nested,
			End: nested + len("legacy.example/errors/wrap v1.1.0"),
			Key: "legacy.example/errors/wrap",
			Message: "architecture/module-require-deny: go.mod requires " +
				"legacy.example/errors/wrap, which belongs to denied module " +
				"legacy.example/errors: use the standard errors package",
		},
	}
	if fmt.Sprint(findings) != fmt.Sprint(want) {
		t.Fatalf("findings = %v, want %v", findings, want)
	}
}

func TestNewRequireCheckRejectsInvalidPolicy(t *testing.T) {
	t.Parallel()

	check, err := deniedmodule.NewRequireCheck(
		[]policy.DeniedModulePolicy{{Module: "legacy.example/errors"}},
	)
	if check != nil ||
		err == nil ||
		err.Error() != "denied-modules entry 0: reason is required" {
		t.Fatalf("NewRequireCheck() = %v, %v", check != nil, err)
	}
}
