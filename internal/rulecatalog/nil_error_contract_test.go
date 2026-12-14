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

// nilErrorContractWrappers wrap the error beside a non-nil value from
// Delegated, which only returns what Open returns. Open's contract proves
// that error nil there. qualifier names the client package, or is empty in
// the client package itself.
func nilErrorContractWrappers(packageName string, qualifier string) string {
	imports := `import "fmt"`
	if qualifier != "" {
		imports = `import (
	"fmt"

	"example.com/nilerrorcontract/client"
)`
	}
	return `package ` +
		packageName +
		`

` +
		imports +
		`

func wrapDelegated() error {
	value, err := ` +
		qualifier +
		`Delegated(false)
	if value != nil { return fmt.Errorf("open: %w", err) }
	return err
}
`
}

func TestResourceNotClosedAppliesNilErrorContractsInEveryPass(t *testing.T) {
	t.Parallel()

	// A configured relation wins over the callee's own summary for the
	// same pair, whether the callee is analyzed in the caller's pass or
	// before it, so every placement reports the same findings.
	findings := nilErrorContractFindings(
		t,
		"resource-not-closed",
		map[string]string{
			"client/helpers.go": nilErrorContractHelpers("client", ""),
			"caller/caller.go": nilErrorContractHelpers("caller", "client."),
		},
	)
	want := map[string][]string{
		"batch": {"caller/caller.go strict", "client/helpers.go strict"},
		"batch-same-package": {"client/helpers.go strict"},
		"session": {"caller/caller.go strict", "client/helpers.go strict"},
	}
	for mode, got := range findings {
		if !slices.Equal(got, want[mode]) {
			t.Errorf("%s findings = %q, want %q", mode, got, want[mode])
		}
	}
}

func TestNilErrorWrapReadsNilErrorContractsThroughHelpersInEveryPass(t *testing.T) {
	t.Parallel()

	// Delegated's own summary comes from Open's contract in every pass, so
	// a helper in the same package or another editor root reads it as one
	// in a later pass does.
	findings := nilErrorContractFindings(
		t,
		"nil-error-wrap",
		map[string]string{
			"client/delegated.go": `package client

func Delegated(fail bool) (*Client, error) { return Open(fail) }
`,
			"client/wrap.go": nilErrorContractWrappers("client", ""),
			"caller/wrap.go": nilErrorContractWrappers("caller", "client."),
		},
	)
	want := map[string][]string{
		"batch": {"caller/wrap.go err", "client/wrap.go err"},
		"batch-same-package": {"client/wrap.go err"},
		"session": {"caller/wrap.go err", "client/wrap.go err"},
	}
	for mode, got := range findings {
		if !slices.Equal(got, want[mode]) {
			t.Errorf("%s findings = %q, want %q", mode, got, want[mode])
		}
	}
}

// nilErrorContractFindings writes the client package, the given files and
// the contracts for Open and Strict, runs rule as a batch over every
// package, as a batch over the client package alone and in an editor
// package session over every package, and returns each run's sorted
// findings as package directory, file name and reported text.
func nilErrorContractFindings(
	t *testing.T,
	rule string,
	files map[string]string,
) map[string][]string {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/nilerrorcontract\n\ngo 1.26.0\n",
	)
	writeFixture(t, filepath.Join(root, "client", "client.go"), nilErrorContractClient)
	for path, content := range files {
		writeFixture(t, filepath.Join(root, filepath.FromSlash(path)), content)
	}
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
	findings := make(map[string][]string)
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
				Overrides: map[string]rules.Severity{rule: rules.SeverityWarn},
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
		got := make([]string, 0)
		for _, file := range result.Files {
			content, err := os.ReadFile(file.Path)
			if err != nil {
				t.Fatal(err)
			}
			for _, diagnostic := range file.Diagnostics {
				if diagnostic.RuleID != rule {
					t.Fatalf("%s diagnostic = %#v", test.name, diagnostic)
				}
				reported := content[diagnostic.Range.Start:diagnostic.Range.End]
				name := filepath.Join(
					filepath.Base(filepath.Dir(diagnostic.Path)),
					filepath.Base(diagnostic.Path),
				)
				got = append(got, filepath.ToSlash(name) + " " + string(reported))
			}
		}
		slices.Sort(got)
		findings[test.name] = got
	}
	return findings
}
