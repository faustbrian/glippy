package rulecatalog_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

const execImportedHelpers = `package helper

import "os/exec"

var stored = exec.Command("worker")

type Factory struct{}

func Build() *exec.Cmd { return exec.Command("worker") }
func (Factory) Build() *exec.Cmd { return exec.Command("worker") }
func Stored() *exec.Cmd { return stored }
`

const execImportedCallers = `package sample

import (
	"log"
	"os"

	"example.com/exechelpers/helper"
)

func reused() {
	r := helper.Build()
	_ = r.Run()
	log.Print()
	_ = r.Run()
}

func built() error { a := helper.Build(); return a.Start() }
func method() error { b := helper.Factory{}.Build(); return b.Start() }
func stored() error { c := helper.Stored(); return c.Start() }
func variant() error { d := helper.Variant(); return d.Start() }

func redirected() ([]byte, error) {
	e := helper.Build()
	e.Stdout = os.Stdout
	return e.Output()
}

func storedRedirect() ([]byte, error) {
	f := helper.Stored()
	f.Stdout = os.Stdout
	return f.Output()
}

func variantRedirect() ([]byte, error) {
	g := helper.Variant()
	g.Stdout = os.Stdout
	return g.Output()
}
`

// execImportedHelperModule writes a module whose sample package calls
// the helpers of its helper package, one of them in a build-variant file.
func execImportedHelperModule(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/exechelpers\n\ngo 1.26.0\n",
	)
	writeFixture(t, filepath.Join(root, "helper", "helper.go"), execImportedHelpers)
	writeFixture(
		t,
		filepath.Join(root, "helper", "variant.go"),
		"//go:build !plan9\n\npackage helper\n\nimport \"os/exec\"\n\n" +
			"func Variant() *exec.Cmd { return exec.Command(\"worker\") }\n",
	)
	writeFixture(t, filepath.Join(root, "sample.go"), execImportedCallers)
	return root
}

// execImportedHelperFindings runs the rules over the module and returns
// each finding in sample.go as its rule and source text.
func execImportedHelperFindings(
	t *testing.T,
	root string,
	patterns []string,
	store *cache.Store,
	session *analysis.PackageSession,
	ruleIDs ...string,
) []string {
	t.Helper()
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	options := analysis.RunOptions{
		Presets: []rules.Preset{},
		Overrides: make(map[string]rules.Severity, len(ruleIDs)),
		SourceGoVersion: "go1.26",
		PackageSession: session,
	}
	for _, ruleID := range ruleIDs {
		options.Overrides[ruleID] = rules.SeverityWarn
	}
	if store != nil {
		options.Cache = &analysis.PackageCacheOptions{
			Store: store,
			ToolVersion: "v0.1.0",
			BuildGoVersion: runtime.Version(),
			SourceGoVersion: "1.26",
			Configuration: cache.DigestOf([]byte("configuration")),
			FormatterMode: "glippy-v1",
		}
	}
	result, err := runFixturePackages(
		context.Background(),
		registry,
		options,
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: patterns,
			ModuleMode: analysis.ModuleReadonly,
			Env: append(os.Environ(), "CGO_ENABLED=0", "GOENV=off"),
			GOOS: runtime.GOOS,
			GOARCH: runtime.GOARCH,
		},
	)
	if err != nil || len(result.LoadDiagnostics) != 0 {
		t.Fatalf("imported helper result = %v, %#v", err, result.LoadDiagnostics)
	}
	sample, err := os.ReadFile(filepath.Join(root, "sample.go"))
	if err != nil {
		t.Fatal(err)
	}
	findings := make([]string, 0)
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			if filepath.Base(diagnostic.Path) != "sample.go" {
				t.Fatalf("finding outside sample.go: %#v", diagnostic)
			}
			findings = append(
				findings,
				diagnostic.RuleID +
					" " +
					string(sample[diagnostic.Range.Start:diagnostic.Range.End]),
			)
		}
	}
	slices.Sort(findings)
	return findings
}

func TestExecRulesFollowHelpersInOtherPackages(t *testing.T) {
	t.Parallel()

	// A helper in another package that always returns a new command is
	// followed, whether its package is a root or only imported, and in an
	// editor session, where the roots' facts are not loaded with the
	// layers, by each rule selected alone; one that returns a stored
	// command, or is defined in a build-variant file, is not.
	want := map[string][]string{
		"exec-output-after-redirect": {"exec-output-after-redirect e.Output()"},
		"exec-start-not-waited": {
			"exec-start-not-waited a.Start()",
			"exec-start-not-waited b.Start()",
		},
	}
	root := execImportedHelperModule(t)
	for _, patterns := range [][]string{{"."}, {"./..."}} {
		for _, session := range
			[]*analysis.PackageSession{nil, analysis.NewPackageSession()} {
			for ruleID, expected := range want {
				got := execImportedHelperFindings(
					t,
					root,
					patterns,
					nil,
					session,
					ruleID,
				)
				if !slices.Equal(got, expected) {
					t.Errorf(
						"%v session %t %s findings = %q, want %q",
						patterns,
						session != nil,
						ruleID,
						got,
						expected,
					)
				}
			}
		}
	}
}

var execHelperRules = []string{"exec-output-after-redirect", "exec-start-not-waited"}

func TestExecHelperFactsInvalidateTheNativeCache(t *testing.T) {
	t.Parallel()

	root := execImportedHelperModule(t)
	store, err := cache.Open(filepath.Join(t.TempDir(), "cache"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(
		func() {
			if err := store.Close(); err != nil {
				t.Error(err)
			}
		},
	)
	cold := execImportedHelperFindings(t, root, []string{"."}, store, nil, execHelperRules...)
	warm := execImportedHelperFindings(t, root, []string{"."}, store, nil, execHelperRules...)
	if len(cold) != 3 || !slices.Equal(warm, cold) {
		t.Fatalf("cold findings = %q, warm findings = %q", cold, warm)
	}
	// Only the dependency changes: Build now returns the stored command,
	// so the cached findings that relied on it must not be restored.
	execStoredBuild(t, root)
	changed := execImportedHelperFindings(
		t,
		root,
		[]string{"."},
		store,
		nil,
		execHelperRules...,
	)
	want := []string{"exec-start-not-waited b.Start()"}
	if !slices.Equal(changed, want) {
		t.Fatalf("changed findings = %q, want %q", changed, want)
	}
}

// execStoredBuild changes the module's helper.Build to return the stored
// command.
func execStoredBuild(t *testing.T, root string) {
	t.Helper()
	writeFixture(
		t,
		filepath.Join(root, "helper", "helper.go"),
		strings.Replace(
			execImportedHelpers,
			"func Build() *exec.Cmd { return exec.Command(\"worker\") }",
			"func Build() *exec.Cmd { return stored }",
			1,
		),
	)
}

func TestExecHelperFactsFollowEditsInAPackageSession(t *testing.T) {
	t.Parallel()

	// A second run in the same editor session, after Build starts
	// returning the stored command, no longer follows it.
	for _, patterns := range [][]string{{"."}, {"./..."}} {
		root := execImportedHelperModule(t)
		session := analysis.NewPackageSession()
		before := execImportedHelperFindings(
			t,
			root,
			patterns,
			nil,
			session,
			execHelperRules...,
		)
		execStoredBuild(t, root)
		after := execImportedHelperFindings(
			t,
			root,
			patterns,
			nil,
			session,
			execHelperRules...,
		)
		want := []string{"exec-start-not-waited b.Start()"}
		if len(before) != 3 || !slices.Equal(after, want) {
			t.Errorf(
				"%v findings before = %q, after = %q, want %q",
				patterns,
				before,
				after,
				want,
			)
		}
	}
}

func TestExecCmdReusedIgnoresImportedHelperFacts(t *testing.T) {
	t.Parallel()

	// exec-cmd-reused does not require effect facts, so selecting a rule
	// that loads them must not change what it reports.
	root := execImportedHelperModule(t)
	reused := func(ruleIDs ...string) []string {
		findings := execImportedHelperFindings(t, root, []string{"."}, nil, nil, ruleIDs...)
		return slices.DeleteFunc(
			findings,
			func(finding string) bool {
				return !strings.HasPrefix(finding, "exec-cmd-reused ")
			},
		)
	}
	alone := reused("exec-cmd-reused")
	together := reused("exec-cmd-reused", "exec-start-not-waited")
	if !slices.Equal(alone, together) {
		t.Fatalf("exec-cmd-reused alone = %q, with effect facts = %q", alone, together)
	}
}
