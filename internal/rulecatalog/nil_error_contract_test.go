package rulecatalog_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/contracts"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

// nilErrorContractClient holds two constructors with a configured
// nil_error contract. Open returns what a dynamic call returned, so its
// own return states know nothing; Strict proves its value nil beside a
// non-nil error, which its contract contradicts.
const nilErrorContractClient = `package client

import "errors"

type Client struct{}

func (*Client) Close() error { return nil }

var dial = func(fail bool) (*Client, error) {
	if fail { return nil, errors.New("unavailable") }
	return &Client{}, nil
}

func Open(fail bool) (*Client, error) {
	value, err := dial(fail)
	return value, err
}

func Strict(fail bool) (*Client, error) {
	if fail { return nil, errors.New("unavailable") }
	return &Client{}, nil
}
`

// nilErrorContractHelpers registers each constructor's cleanup only when
// its error is nil, and calls the helpers. qualifier names the client
// package, or is empty in the client package itself.
func nilErrorContractHelpers(packageName string, qualifier string) string {
	imports := `import "testing"`
	if qualifier != "" {
		imports = `import (
	"testing"

	"example.com/nilerrorcontract/client"
)`
	}
	return `package ` +
		packageName +
		`

` +
		imports +
		`

func openHelper(t *testing.T) (*` +
		qualifier +
		`Client, error) {
	value, err := ` +
		qualifier +
		`Open(false)
	if err == nil { t.Cleanup(func() { _ = value.Close() }) }
	return value, err
}

func strictHelper(t *testing.T) (*` +
		qualifier +
		`Client, error) {
	value, err := ` +
		qualifier +
		`Strict(false)
	if err == nil { t.Cleanup(func() { _ = value.Close() }) }
	return value, err
}

func use(t *testing.T) {
	opened, _ := openHelper(t)
	_ = opened
	strict, _ := strictHelper(t)
	_ = strict
}
`
}

func TestResourceNotClosedAppliesNilErrorContractsInEveryPass(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/nilerrorcontract\n\ngo 1.26.0\n",
	)
	writeFixture(t, filepath.Join(root, "client", "client.go"), nilErrorContractClient)
	writeFixture(
		t,
		filepath.Join(root, "client", "helpers.go"),
		nilErrorContractHelpers("client", ""),
	)
	writeFixture(
		t,
		filepath.Join(root, "caller", "caller.go"),
		nilErrorContractHelpers("caller", "client."),
	)
	set, err := contracts.ParseFiles(
		[]contracts.File{
			{
				Path: "contracts.toml",
				Bytes: []byte(
					`version = 1
[[functions]]
symbol = "example.com/nilerrorcontract/client.Open"
nil-error = [{ value = 0, error = 1, when-error-non-nil = "nil" }]

[[functions]]
symbol = "example.com/nilerrorcontract/client.Strict"
nil-error = [{ value = 0, error = 1, when-error-non-nil = "non-nil" }]
`,
				),
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	// A configured relation wins over the callee's own summary for the
	// same pair, whether the callee is analyzed in the caller's pass or
	// before it, so every placement reports the same findings.
	want := []string{"caller.go strict", "helpers.go strict"}
	for _, test := range
		[]struct {
			name string
			session *analysis.PackageSession
			patterns []string
		}{
			{name: "batch", patterns: []string{"./..."}},
			{name: "batch-same-package", patterns: []string{"./client"}},
			{
				name: "session",
				session: analysis.NewPackageSession(),
				patterns: []string{"./..."},
			},
		} {
		result, err := runFixturePackages(
			context.Background(),
			registry,
			analysis.RunOptions{
				Presets: []rules.Preset{},
				Overrides: map[string]rules.Severity{
					"resource-not-closed": rules.SeverityWarn,
				},
				SourceGoVersion: "go1.26",
				PackageSession: test.session,
			},
			analysis.PackageLoadOptions{
				Dir: root,
				Patterns: test.patterns,
				ModuleMode: analysis.ModuleReadonly,
				Contracts: set,
			},
		)
		if err != nil || len(result.LoadDiagnostics) != 0 {
			t.Fatalf("%s result = %v, %#v", test.name, err, result.LoadDiagnostics)
		}
		findings := make([]string, 0)
		for _, file := range result.Files {
			content, err := os.ReadFile(file.Path)
			if err != nil {
				t.Fatal(err)
			}
			for _, diagnostic := range file.Diagnostics {
				findings = append(
					findings,
					filepath.Base(diagnostic.Path) +
						" " +
						string(
							content[diagnostic.
								Range.
								Start:diagnostic.Range.End],
						),
				)
			}
		}
		slices.Sort(findings)
		expected := want
		if test.name == "batch-same-package" {
			expected = want[1:]
		}
		if !slices.Equal(findings, expected) {
			t.Errorf("%s findings = %q, want %q", test.name, findings, expected)
		}
	}
}
