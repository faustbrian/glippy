package rules_test

import (
	"context"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/contracts"
	"github.com/faustbrian/glippy/internal/rules"
)

const interfaceContractApp = `package app

import (
	"errors"
	"testing"
)

type Store interface {
	Get() *int
}

func read(s Store) int {
	return *s.Get()
}

func load(ok bool) (*int, error) {
	if ok {
		value := 1
		return &value, nil
	}
	return nil, errors.New("not loaded")
}

func check(t testing.TB, ok bool) int {
	p, err := load(ok)
	if err != nil {
		t.FailNow()
	}
	return *p
}
`

// TestNilFlowHonorsContractOnInterfaceMethod checks that a project contract
// naming a method the project's own interface declares binds to calls made
// through that interface, so nil-flow reports the dereference of a result
// it declares may be nil, and that returns on testing.TB.FailNow resolves
// but leaves the call never returning, as glippy treats testing failures by
// definition (DEVELOP-7019).
func TestNilFlowHonorsContractOnInterfaceMethod(t *testing.T) {
	t.Parallel()

	if got := interfaceContractDiagnostics(t, ""); got != 0 {
		t.Fatalf("diagnostics without a contract = %d, want none", got)
	}
	mayNil := "version = 1\n[[functions]]\nsymbol = \"example.com/app.Store.Get\"\n" +
		"nil-results = [{ result = 0, state = \"may-nil\" }]\n"
	if got := interfaceContractDiagnostics(t, mayNil); got != 1 {
		t.Fatalf("diagnostics under a may-nil contract = %d, want the dereference", got)
	}
	returns := "version = 1\n[[functions]]\nsymbol = \"testing.TB.FailNow\"\nreturns = true\n"
	if got := interfaceContractDiagnostics(t, returns); got != 0 {
		t.Fatalf(
			"diagnostics under a returns contract on testing.TB.FailNow = %d, want none",
			got,
		)
	}
}

// interfaceContractDiagnostics lints the app with nil-flow under the given
// contract file, when one is given, and returns how many diagnostics it
// reports.
func interfaceContractDiagnostics(t *testing.T, contract string) int {
	t.Helper()

	root := t.TempDir()
	writeN16Files(
		t,
		root,
		map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.26.0\n",
			"app.go": interfaceContractApp,
		},
	)
	registry, err := rules.NewRegistry(rules.NewNilFlowRule())
	if err != nil {
		t.Fatal(err)
	}
	var contractSet contracts.Set
	if contract != "" {
		contractSet, err = contracts.ParseFiles(
			[]contracts.File{{Path: "contracts.toml", Bytes: []byte(contract)}},
		)
		if err != nil {
			t.Fatal(err)
		}
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{rules.PresetNursery, rules.PresetSuspicious},
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			Contracts: contractSet,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, file := range result.Files {
		count += len(file.Diagnostics)
	}
	return count
}
