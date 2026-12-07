package fix

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestStandardLibraryNamesComeFromThePackageClause(t *testing.T) {
	t.Parallel()

	for path, want := range
		map[string]string{
			"math/rand/v2": "rand",
			"strings": "strings",
			"encoding/json": "json",
			"syscall/js": "js",
		} {
		if got := standardLibraryNames[path]; got != want {
			t.Errorf("standardLibraryNames[%q] = %q, want %q", path, got, want)
		}
	}
	for _, path := range
		[]string{"app/models", "gopkg.in/yaml.v3", "vendor/golang.org/x/net/http2/hpack"} {
		if name, found := standardLibraryNames[path]; found {
			t.Errorf("standardLibraryNames[%q] = %q, want missing", path, name)
		}
	}
}

func TestImportNamesTrustOnlyRecordedOrStandardLibraryNames(t *testing.T) {
	t.Parallel()

	names := newImportNames(map[string]string{"github.com/example/go-dice": "dice"}, nil)
	for _, test := range
		[]struct {
			path string
			name string
			certain bool
		}{
			{path: "github.com/example/go-dice", name: "dice", certain: true},
			{path: "math/rand/v2", name: "rand", certain: true},
			{path: "app/models", name: "models", certain: false},
		} {
		name, certain := names.name(test.path)
		if name != test.name || certain != test.certain {
			t.Errorf(
				"name(%q) = %q, %v, want %q, %v",
				test.path,
				name,
				certain,
				test.name,
				test.certain,
			)
		}
	}
}

func TestParseStandardLibraryNames(t *testing.T) {
	t.Parallel()

	names, err := parseStandardLibraryNames("math/rand/v2 rand\nstrings strings\n")
	if err != nil ||
		!reflect.DeepEqual(
			names,
			map[string]string{"math/rand/v2": "rand", "strings": "strings"},
		) {
		t.Fatalf("parseStandardLibraryNames() = %v, %v", names, err)
	}
	for _, list := range
		[]string{
			"strings",
			" strings",
			"strings ",
			"strings strings extra",
			"strings strings\r\nfmt fmt",
			"strings\r strings",
			"strings 1strings",
			"/strings strings",
			"strings strings\nstrings strings",
		} {
		if _, err := parseStandardLibraryNames(list); err == nil {
			t.Errorf("parseStandardLibraryNames(%q) succeeded", list)
		}
	}
}

func TestMustParseStandardLibraryNamesPanicsOnAMalformedTable(t *testing.T) {
	t.Parallel()

	defer func() {
		recovered := recover()
		err, ok := recovered.(error)
		if !ok || !strings.Contains(err.Error(), "malformed") {
			t.Fatalf("recover() = %v", recovered)
		}
	}()
	mustParseStandardLibraryNames("strings")
	t.Fatal("mustParseStandardLibraryNames() returned")
}

// TestStandardLibraryNamesMatchTheHostToolchain fails when the generated
// table is stale for the toolchain go.mod pins: regenerate it with go
// generate ./internal/fix. It lists the standard library with the
// generator's environment and skips when the local go command is another
// version, so it never downloads a toolchain.
func TestStandardLibraryNamesMatchTheHostToolchain(t *testing.T) {
	t.Parallel()

	goCommand, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go command unavailable")
	}
	modFile, err := os.ReadFile(filepath.Join("..", "..", "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	pinned := ""
	for _, line := range strings.Split(string(modFile), "\n") {
		if version, found := strings.CutPrefix(strings.TrimSpace(line), "toolchain ");
			found {
			pinned = strings.TrimSpace(version)
		}
	}
	if pinned == "" {
		t.Fatal("go.mod names no toolchain")
	}
	run := func(arguments ...string) string {
		command := exec.Command(goCommand, arguments...)
		command.Env = append(
			os.Environ(),
			"GOTOOLCHAIN=local",
			"GOENV=off",
			"GOFLAGS=",
			"GOEXPERIMENT=",
			"CGO_ENABLED=1",
		)
		output, err := command.Output()
		if err != nil {
			t.Fatalf("go %s: %v", strings.Join(arguments, " "), err)
		}
		return strings.TrimSpace(string(output))
	}
	if version := run("env", "GOVERSION"); version != pinned {
		t.Skipf("local go is %s, the table is generated with %s", version, pinned)
	}
	output := run("list", "-e", "-f", "{{.ImportPath}} {{.Name}}", "std")
	for _, line := range strings.Split(output, "\n") {
		path, name, _ := strings.Cut(line, " ")
		if strings.HasPrefix(path, "vendor/") {
			continue
		}
		if got, found := standardLibraryNames[path]; !found || got != name {
			t.Errorf(
				"standardLibraryNames[%q] = %q, %v, want %q",
				path,
				got,
				found,
				name,
			)
		}
	}
}
