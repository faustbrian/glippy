package rules_test

import (
	"archive/zip"
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/mod/sumdb/dirhash"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/contracts"
	"github.com/faustbrian/glippy/internal/rules"
)

const n16App = `package app

import (
	"errors"

	"go.uber.org/zap"
)

func load(ok bool) (*int, error) {
	if ok {
		value := 1
		return &value, nil
	}
	return nil, errors.New("not loaded")
}

func info(string) {}

func modeled(logger *zap.Logger, ok bool) int {
	p, err := load(ok)
	if err != nil {
		logger.Fatal("stop")
	}
	return *p
}

func unmodeled(ok bool) int {
	p, err := load(ok)
	if err != nil {
		info("continue")
	}
	return *p /* unmodeled */
}

func provenNil(logger *zap.Logger) int {
	var nilable *int
	logger.Fatal("stop")
	return *nilable /* proven */
}
`

// TestNilnessHonorsModeledNoReturn checks, on the real zap import path
// loaded at a version the zap model covers, that both nil-flow and nilness
// honor the model's no-return Fatal (DEVELOP-7069, formerly divergence
// N16): nil-flow's modeled and unmodeled pair differ, and nilness reports
// no dereference of a value proven nil after Fatal, also when it runs
// without nil-flow and so without nilability facts.
func TestNilnessHonorsModeledNoReturn(t *testing.T) {
	t.Parallel()

	for name, test := range
		map[string]struct {
			nilFlow bool
			returns bool
			want []string
		}{
			"with nil-flow": {
				true,
				false,
				[]string{"nil-flow return *p /* unmodeled */"},
			},
			"nilness alone": {false, false, nil},
			// A contract that declares Fatal returns retracts the model's
			// noreturn for both rules.
			"returns contract": {
				true,
				true,
				[]string{
					"nil-flow return *p",
					"nil-flow return *p /* unmodeled */",
					"nilness return *nilable /* proven */",
				},
			},
		} {
		t.Run(
			name,
			func(t *testing.T) {
				t.Parallel()
				if got := n16Diagnostics(t, test.nilFlow, test.returns);
					!slices.Equal(got, test.want) {
					t.Fatalf("diagnostics %q, want %q", got, test.want)
				}
			},
		)
	}
}

// TestNilnessHonorsModeledNoReturnAfterASessionGainsTheImport checks that
// a live package session, as watch mode and the editor use, applies the zap
// model's no-return Fatal once an edit adds the zap import, as a cold run
// does (DEVELOP-7380): the session first loads the app without zap, then
// reloads it incrementally with the zap app as an overlay, and nilness
// reports no dereference of a value proven nil after Fatal.
func TestNilnessHonorsModeledNoReturnAfterASessionGainsTheImport(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeN16Module(t, root, "package app\n\nfunc keep() int { return 1 }\n")
	var ruleset []rules.Rule
	for _, rule := range rules.DefaultRules() {
		if rule.Metadata().ID == "nilness" {
			ruleset = append(ruleset, rule)
		}
	}
	registry, err := rules.NewRegistry(ruleset...)
	if err != nil {
		t.Fatal(err)
	}
	session := analysis.NewPackageSession()
	options := analysis.PackageLoadOptions{
		Dir: filepath.Join(root, "app"),
		Patterns: []string{"."},
		Env: n16Env(root),
	}
	run := func() analysis.PackageResult {
		result, err := analysis.RunPackages(
			context.Background(),
			registry,
			analysis.RunOptions{
				Presets: []rules.Preset{
					rules.PresetNursery,
					rules.PresetSuspicious,
				},
				PackageSession: session,
			},
			options,
		)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	run()
	options.Overlay = map[string][]byte{filepath.Join(root, "app", "app.go"): []byte(n16App)}
	result := run()
	if statistics := session.Statistics(); statistics.IncrementalLoads != 1 {
		t.Fatalf("session statistics = %#v, want one incremental reload", statistics)
	}
	if got := n16Reported(result); len(got) != 0 {
		t.Fatalf("diagnostics after the session gained zap %q, want none", got)
	}
}

// n16Diagnostics lints the zap app with nilness, and nil-flow when asked,
// with a contract declaring that zap's Logger.Fatal returns when asked, and
// returns each diagnostic's rule and source line.
func n16Diagnostics(t *testing.T, nilFlow, returns bool) []string {
	t.Helper()

	root := t.TempDir()
	writeN16Module(t, root, n16App)

	var ruleset []rules.Rule
	if nilFlow {
		ruleset = append(ruleset, rules.NewNilFlowRule())
	}
	for _, rule := range rules.DefaultRules() {
		if rule.Metadata().ID == "nilness" {
			ruleset = append(ruleset, rule)
		}
	}
	registry, err := rules.NewRegistry(ruleset...)
	if err != nil {
		t.Fatal(err)
	}
	var contractSet contracts.Set
	if returns {
		contractSet, err = contracts.ParseFiles(
			[]contracts.File{
				{
					Path: "contracts.toml",
					Bytes: []byte(
						"version = 1\n[[functions]]\nsymbol = \"go.uber.org/zap.Logger.Fatal\"\nreturns = true\n",
					),
				},
			},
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
			Dir: filepath.Join(root, "app"),
			Patterns: []string{"."},
			Env: n16Env(root),
			Contracts: contractSet,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return n16Reported(result)
}

// n16Reported returns each of result's diagnostics on the zap app as its
// rule and source line, sorted.
func n16Reported(result analysis.PackageResult) []string {
	var reported []string
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			line := strings.Count(n16App[:diagnostic.Range.Start], "\n")
			reported = append(
				reported,
				diagnostic.RuleID +
					" " +
					strings.TrimSpace(strings.Split(n16App, "\n")[line]),
			)
		}
	}
	slices.Sort(reported)
	return reported
}

// writeN16Module writes the app module at root/app with app as its only
// source, requiring a zap at v1.27.0 that a module cache under root holds.
func writeN16Module(t *testing.T, root, app string) {
	t.Helper()
	stub, err := os.ReadFile(
		filepath.Join("..", "nilability", "models", "testdata", "stubs", "zap", "zap.go"),
	)
	if err != nil {
		t.Fatal(err)
	}
	const zapMod = "module go.uber.org/zap\n\ngo 1.26.0\n"
	download := filepath.Join(root, "modcache", "cache", "download", "go.uber.org", "zap", "@v")
	writeN16Files(
		t,
		root,
		map[string]string{
			"modcache/cache/download/go.uber.org/zap/@v/list": "v1.27.0\n",
			"modcache/cache/download/go.uber.org/zap/@v/v1.27.0.info": `{"Version":"v1.27.0","Time":"2024-02-20T00:00:00Z"}`,
			"modcache/cache/download/go.uber.org/zap/@v/v1.27.0.mod": zapMod,
		},
	)
	archive := filepath.Join(download, "v1.27.0.zip")
	writeN16Zip(
		t,
		archive,
		map[string]string{
			"go.uber.org/zap@v1.27.0/go.mod": zapMod,
			"go.uber.org/zap@v1.27.0/zap.go": string(stub),
		},
	)
	zipHash, err := dirhash.HashZip(archive, dirhash.Hash1)
	if err != nil {
		t.Fatal(err)
	}
	modHash, err := dirhash.Hash1(
		[]string{"go.mod"},
		func(string) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader(zapMod)), nil
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	writeN16Files(
		t,
		root,
		map[string]string{
			"app/go.mod": "module example.com/app\n\ngo 1.26.0\n\nrequire go.uber.org/zap v1.27.0\n",
			"app/go.sum": "go.uber.org/zap v1.27.0 " +
				zipHash +
				"\n" +
				"go.uber.org/zap v1.27.0/go.mod " +
				modHash +
				"\n",
			"app/app.go": app,
		},
	)
}

// n16Env is the go command environment that resolves the app module's zap
// from the module cache writeN16Module wrote.
func n16Env(root string) []string {
	return append(
		os.Environ(),
		"GOMODCACHE=" + filepath.Join(root, "modcache"),
		"GOFLAGS=-modcacherw",
		"GOSUMDB=off",
		"GOWORK=off",
	)
}

func writeN16Files(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func writeN16Zip(t *testing.T, path string, files map[string]string) {
	t.Helper()
	archive, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(archive)
	for _, name := range
		slices.Sorted(
			func(yield func(string) bool) {
				for name := range files {
					if !yield(name) {
						return
					}
				}
			},
		) {
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte(files[name])); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
}
