package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/contracts"
)

const wireFixture = `package wire

import "time"

//glippy:wire
type Order struct {
	ID string ` +
	"`json:\"order_id\" db:\"id\"`" +
	`
	At time.Time ` +
	"`json:\"at,omitempty\"`" +
	`
}

type Untracked struct {
	Name string ` +
	"`json:\"name\"`" +
	`
}
`

const wireContract = wireContractHeader +
	`version = 1

[[wire-types]]
symbol = 'example.com/wire.Order'

[[wire-types.fields]]
field = 'At'
key = 'json'
name = 'at'
type = 'time.Time'

[[wire-types.fields]]
field = 'ID'
key = 'json'
name = 'order_id'
type = 'string'

[[wire-types.fields]]
field = 'ID'
key = 'db'
name = 'id'
type = 'string'
`

func writeWireModule(t *testing.T, source string) string {
	t.Helper()
	root := t.TempDir()
	writeCLIFixture(t, filepath.Join(root, "go.mod"), "module example.com/wire\n\ngo 1.25.0\n")
	writeCLIFixture(t, filepath.Join(root, "wire.go"), source)
	writeCLIFixture(
		t,
		filepath.Join(root, "wire_test.go"),
		"package wire\n\n//glippy:wire\ntype Fake struct {\n\tName string `json:\"name\"`\n}\n",
	)
	return root
}

func TestRunWirePrintsAContractThatParses(t *testing.T) {
	t.Parallel()

	root := writeWireModule(t, wireFixture)
	var stdout, stderr bytes.Buffer
	exitCode := Run([]string{"wire", root}, bytes.NewReader(nil), &stdout, &stderr)
	if exitCode != ExitSuccess || stderr.Len() != 0 {
		t.Fatalf("wire exit = %d, stderr = %q", exitCode, stderr.String())
	}
	if stdout.String() != wireContract {
		t.Fatalf("wire output =\n%s", stdout.String())
	}
	set, err := contracts.ParseFiles(
		[]contracts.File{{Path: "wire.toml", Bytes: stdout.Bytes()}},
	)
	if err != nil || len(set.WireTypes()) != 1 {
		t.Fatalf("ParseFiles() = %#v, %v", set.WireTypes(), err)
	}
}

func TestRunWireSelectsConfiguredPackages(t *testing.T) {
	t.Parallel()

	root := writeWireModule(t, wireFixture)
	configuration := filepath.Join(root, "glippy.toml")
	writeCLIFixture(
		t,
		configuration,
		"version = 1\n\n[lint.rule-options.\"wire-contract-out-of-date\"]\npackages = [\"example.com/wire\"]\n",
	)
	var stdout, stderr bytes.Buffer
	exitCode := Run(
		[]string{"wire", "--config=" + configuration, root},
		bytes.NewReader(nil),
		&stdout,
		&stderr,
	)
	if exitCode != ExitSuccess ||
		!strings.Contains(stdout.String(), "symbol = 'example.com/wire.Untracked'") ||
		!strings.Contains(stdout.String(), "symbol = 'example.com/wire.Order'") {
		t.Fatalf(
			"wire exit = %d, stdout =\n%s, stderr = %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
}

func TestRunWireDefaultsToTheCurrentDirectoryAndEmptyContracts(t *testing.T) {
	root := writeWireModule(t, "package wire\n")
	working, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(root); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(
		func() {
			_ = os.Chdir(working)
		},
	)
	var stdout, stderr bytes.Buffer
	exitCode := Run([]string{"wire"}, bytes.NewReader(nil), &stdout, &stderr)
	if exitCode != ExitSuccess ||
		stdout.String() != wireContractHeader + "version = 1\nwire-types = []\n" {
		t.Fatalf(
			"wire exit = %d, stdout = %q, stderr = %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
}

func TestRunWireRejectsInvalidInvocationsAndInputs(t *testing.T) {
	t.Parallel()

	typeError := writeWireModule(t, "package wire\n\nvar x int = \"text\"\n")
	invalidConfig := writeWireModule(t, wireFixture)
	writeCLIFixture(
		t,
		filepath.Join(invalidConfig, ".glippy.toml"),
		"version = 1\nunknown = true\n",
	)
	noModule := t.TempDir()
	writeCLIFixture(t, filepath.Join(noModule, "go.mod"), "not a module file\n")
	for _, test := range
		[]struct {
			name string
			arguments []string
			exitCode int
			message string
		}{
			{
				"unknown flag",
				[]string{"wire", "--write"},
				ExitInvalidInvocation,
				"expected 'wire",
			},
			{
				"empty config",
				[]string{"wire", "--config="},
				ExitInvalidInvocation,
				"expected 'wire",
			},
			{
				"two directories",
				[]string{"wire", "a", "b"},
				ExitInvalidInvocation,
				"expected 'wire",
			},
			{
				"missing config",
				[]string{
					"wire",
					"--config=" + filepath.Join(noModule, "missing.toml"),
					noModule,
				},
				ExitFilesystemError,
				"glippy wire:",
			},
			{
				"invalid config",
				[]string{"wire", invalidConfig},
				ExitInvalidInvocation,
				"glippy wire:",
			},
			{
				"type error",
				[]string{"wire", typeError},
				ExitSourceError,
				"glippy wire:",
			},
			{
				"invalid module",
				[]string{"wire", noModule},
				ExitSourceError,
				"glippy wire:",
			},
		} {
		var stdout, stderr bytes.Buffer
		exitCode := Run(test.arguments, bytes.NewReader(nil), &stdout, &stderr)
		if exitCode != test.exitCode || !strings.Contains(stderr.String(), test.message) {
			t.Fatalf("%s: exit = %d, stderr = %q", test.name, exitCode, stderr.String())
		}
	}
}

func TestRunWireRequiresAContextAndAWritableOutput(t *testing.T) {
	t.Parallel()

	var stderr bytes.Buffer
	var missing context.Context
	exitCode := runWire(missing, []string{"wire"}, &bytes.Buffer{}, &stderr)
	if exitCode != ExitInternalError {
		t.Fatalf("runWire(nil) = %d", exitCode)
	}
	root := writeWireModule(t, wireFixture)
	stderr.Reset()
	if exitCode := runWire(
		context.Background(),
		[]string{"wire", root},
		failingWriter{},
		&stderr,
	);
		exitCode != ExitFilesystemError {
		t.Fatalf("runWire(failing writer) = %d, stderr = %q", exitCode, stderr.String())
	}
}

func TestRunWireUsesEveryAnalysisTarget(t *testing.T) {
	t.Parallel()

	root := writeWireModule(t, "package wire\n")
	writeCLIFixture(
		t,
		filepath.Join(root, "plan9.go"),
		"//go:build plan9\n\npackage wire\n\n//glippy:wire\ntype Plan9 struct {\n\tName string `json:\"name\"`\n}\n",
	)
	writeCLIFixture(
		t,
		filepath.Join(root, "windows.go"),
		"//go:build windows\n\npackage wire\n\n//glippy:wire\ntype Windows struct {\n\tName string `json:\"name\"`\n}\n",
	)
	writeCLIFixture(
		t,
		filepath.Join(root, ".glippy.toml"),
		"version = 1\n\n[[analysis.targets]]\ngoos = \"plan9\"\ngoarch = \"amd64\"\n\n" +
			"[[analysis.targets]]\ngoos = \"windows\"\ngoarch = \"amd64\"\n",
	)
	var stdout, stderr bytes.Buffer
	exitCode := Run([]string{"wire", root}, bytes.NewReader(nil), &stdout, &stderr)
	if exitCode != ExitSuccess ||
		!strings.Contains(stdout.String(), "example.com/wire.Plan9") ||
		!strings.Contains(stdout.String(), "example.com/wire.Windows") {
		t.Fatalf(
			"wire exit = %d, stdout =\n%s, stderr = %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
}
