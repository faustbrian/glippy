package modulefile_test

import (
	"fmt"
	"strings"
	"testing"

	"golang.org/x/mod/modfile"

	"github.com/faustbrian/glippy/internal/policy"
	"github.com/faustbrian/glippy/internal/policy/modulefile"
)

func parse(t *testing.T, contents string) *modfile.File {
	t.Helper()
	file, err := modfile.Parse("go.mod", []byte(contents), nil)
	if err != nil {
		t.Fatal(err)
	}
	return file
}

func TestNewRequireRejectsInvalidPolicy(t *testing.T) {
	t.Parallel()

	tooMany := make([]policy.RequiredModulePolicy, 1025)
	for index := range tooMany {
		tooMany[index] = policy.RequiredModulePolicy{
			Module: fmt.Sprintf("example.com/m%d", index),
			Reason: "shared",
		}
	}
	for _, test := range
		[]struct {
			name string
			entries []policy.RequiredModulePolicy
			want string
		}{
			{"too many", tooMany, "required-modules accepts at most 1024 entries"},
			{
				"not a module path",
				[]policy.RequiredModulePolicy{
					{Module: "telemetry", Reason: "shared"},
				},
				`required-modules entry 0: module "telemetry" must be a module path: `,
			},
			{
				"blank reason",
				[]policy.RequiredModulePolicy{
					{Module: "example.com/telemetry", Reason: " "},
				},
				"required-modules entry 0: reason is required",
			},
			{
				"duplicate",
				[]policy.RequiredModulePolicy{
					{Module: "example.com/telemetry", Reason: "shared"},
					{Module: "example.com/telemetry", Reason: "again"},
				},
				`required-modules entry 1: module "example.com/telemetry" is listed twice`,
			},
		} {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()

				check, err := modulefile.NewRequire(test.entries)
				if check != nil ||
					err == nil ||
					!strings.HasPrefix(err.Error(), test.want) {
					t.Fatalf(
						"NewRequire() = %v, %v; want error %q",
						check != nil,
						err,
						test.want,
					)
				}
			},
		)
	}
}

func TestNewRequireReportsMissingRequirementsAtTheModuleLine(t *testing.T) {
	t.Parallel()

	check, err := modulefile.NewRequire(
		[]policy.RequiredModulePolicy{
			{Module: "example.com/telemetry", Reason: " shared observability "},
			{Module: "example.com/money", Reason: "shared amounts"},
			{Module: "example.com/indirect", Reason: "shared transport"},
			{Module: "example.com/service", Reason: "the module itself"},
			{Module: "example.com/errors", Reason: "shared errors"},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	contents := "// The service.\nmodule example.com/service\n\ngo 1.25\n\n" +
		"require (\n\texample.com/money v1.2.0\n\texample.com/indirect v1.0.0 // indirect\n)\n\n" +
		"require example.com/errors/v2 v2.0.0\n"
	findings, err := check(parse(t, contents))
	if err != nil {
		t.Fatal(err)
	}
	start := strings.Index(contents, "module")
	end := start + len("module example.com/service")
	want := []modulefile.Finding{
		{
			Start: start,
			End: end,
			Key: "example.com/telemetry",
			Message: "architecture/module-require: example.com/service does not require " +
				"example.com/telemetry: shared observability",
			WholeFile: true,
		},
		{
			Start: start,
			End: end,
			Key: "example.com/errors",
			Message: "architecture/module-require: example.com/service does not require " +
				"example.com/errors: shared errors",
			WholeFile: true,
		},
	}
	if fmt.Sprint(findings) != fmt.Sprint(want) {
		t.Fatalf("findings = %v, want %v", findings, want)
	}
}

func TestNewRequireRejectsAModuleFileWithoutAModuleDirective(t *testing.T) {
	t.Parallel()

	check, err := modulefile.NewRequire(nil)
	if err != nil {
		t.Fatal(err)
	}
	findings, err := check(parse(t, "go 1.25\n"))
	if findings != nil || err == nil || err.Error() != "go.mod has no module directive" {
		t.Fatalf("check() = %v, %v", findings, err)
	}
}
