package cli

import (
	"bytes"
	"context"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/faustbrian/glippy/internal/config"
	glippyreport "github.com/faustbrian/glippy/internal/report"
)

func targetIDs(targets []config.AnalysisTarget) []string {
	ids := make([]string, len(targets))
	for index, target := range targets {
		ids[index] = target.ID()
	}
	return ids
}

func TestParseLintAndCheckInvocationsReadTargetFlags(t *testing.T) {
	t.Parallel()

	want := []string{"linux/amd64+tags=integration", "windows/amd64+cgo"}
	lint, valid := parseLintInvocation(
		[]string{
			"lint",
			"--target=windows/amd64+cgo",
			"--target",
			"linux/amd64+tags=integration",
			"./...",
		},
	)
	if !valid ||
		!slices.Equal(targetIDs(lint.targets), want) ||
		!slices.Equal(lint.paths, []string{"./..."}) {
		t.Fatalf("parseLintInvocation(targets) = %#v, %t", lint, valid)
	}
	check, valid := parseCheckInvocation(
		[]string{
			"check",
			"--target",
			"windows/amd64+cgo",
			"--target=linux/amd64+tags=integration",
		},
	)
	if !valid || !slices.Equal(targetIDs(check.targets), want) {
		t.Fatalf("parseCheckInvocation(targets) = %#v, %t", check, valid)
	}
}

func TestParseLintAndCheckInvocationsRejectInvalidTargetFlags(t *testing.T) {
	t.Parallel()

	tooMany := []string{}
	for index := range config.MaxAnalysisTargets + 1 {
		tooMany = append(tooMany, "--target=linux/amd64+tags=t" + strconv.Itoa(index))
	}
	invalid := [][]string{
		{"--target=linux"},
		{"--target=linux/amd64", "--target=linux/amd64"},
		{"--target=linux/amd64+tags=b,a", "--target", "linux/amd64+tags=a,b"},
		{"--target"},
		{"--target", "--config=glippy.toml"},
		{"--target", "linux"},
		tooMany,
	}
	for _, arguments := range invalid {
		if invocation, valid := parseLintInvocation(append([]string{"lint"}, arguments...));
			valid {
			t.Errorf("parseLintInvocation(%q) = %#v, true", arguments, invocation)
		}
		if invocation, valid := parseCheckInvocation(
			append([]string{"check"}, arguments...),
		);
			valid {
			t.Errorf("parseCheckInvocation(%q) = %#v, true", arguments, invocation)
		}
	}
	if invocation, valid := parseLintInvocation(
		append([]string{"lint"}, tooMany[:config.MaxAnalysisTargets]...),
	);
		!valid || len(invocation.targets) != config.MaxAnalysisTargets {
		t.Errorf(
			"parseLintInvocation(32 targets) = %d targets, %t",
			len(invocation.targets),
			valid,
		)
	}
	for _, fix := range [][]string{{"--fix"}, {"--fix-suggestions"}, {"--fix-unsafe"}} {
		arguments := append([]string{"lint", "--target=linux/amd64"}, fix...)
		if invocation, valid := parseLintInvocation(arguments); valid {
			t.Errorf("parseLintInvocation(%q) = %#v, true", arguments, invocation)
		}
	}
}

func TestRunLintTargetFlagsReplaceConfiguredTargets(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/targets\n\ngo 1.26.0\n",
	)
	linuxPath := filepath.Join(root, "linux.go")
	writeChangedCLIFile(
		t,
		linuxPath,
		"//go:build linux\n\npackage targets\n\nfunc linux() { target() }\nfunc target() {}\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, "darwin.go"),
		"//go:build darwin\n\npackage targets\n\nfunc darwin() { target() }\nfunc target() {}\n",
	)
	configurationPath := filepath.Join(root, ".glippy.toml")
	writeChangedCLIFile(
		t,
		configurationPath,
		"version = 1\n\n[[analysis.targets]]\ngoos = \"darwin\"\ngoarch = \"arm64\"\n",
	)
	targets := []config.AnalysisTarget{{GOOS: "linux", GOARCH: "amd64"}}
	want := linuxPath +
		":5:16: warn[typed-call][linux/amd64]: typed call requires review\n" +
		levelLines("typed-call", "warn", defaultProfileOrigin, configurationPath)
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := runLintCheck(
		context.Background(),
		lintInvocation{
			configPath: configurationPath,
			targets: targets,
			paths: []string{filepath.Join(root, "...")},
			reporter: glippyreport.Short,
		},
		&stdout,
		&stderr,
		newCLITypesRegistry(t),
	)
	if exitCode != ExitFindings || stdout.String() != want || stderr.Len() != 0 {
		t.Fatalf(
			"runLintCheck(--target) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	stdout.Reset()
	stderr.Reset()
	exitCode = runCombinedCheck(
		context.Background(),
		checkInvocation{
			configPath: configurationPath,
			targets: targets,
			paths: []string{filepath.Join(root, "...")},
			reporter: glippyreport.Short,
		},
		&stdout,
		&stderr,
		newCLITypesRegistry(t),
	)
	if exitCode != ExitFindings ||
		!strings.HasSuffix(stdout.String(), "\n" + want) ||
		strings.Contains(stdout.String(), "darwin") ||
		stderr.Len() != 0 {
		t.Fatalf(
			"runCombinedCheck(--target) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
}

func TestRunLintTargetMatrixReusesCachedTargetsWhenTheMatrixGrows(t *testing.T) {
	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/targets\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, "common.go"),
		"package targets\n\nfunc common() { target() }\nfunc target() {}\n",
	)
	configurationPath := filepath.Join(root, ".glippy.toml")
	writeChangedCLIFile(
		t,
		configurationPath,
		"version = 1\n\n[cache]\nenabled = true\nmax-entries = 64\nmax-bytes = 1048576\n",
	)
	t.Setenv("GLIPPY_CACHE_DIR", filepath.Join(t.TempDir(), "analysis-cache"))
	runs := new(atomic.Int64)
	registry := newCLITypesRegistryWithRuns(t, runs)
	lint := func(targets ...config.AnalysisTarget) {
		t.Helper()
		var stdout bytes.Buffer
		var stderr bytes.Buffer
		exitCode := runLintCheck(
			context.Background(),
			lintInvocation{
				configPath: configurationPath,
				targets: targets,
				paths: []string{filepath.Join(root, "...")},
				reporter: glippyreport.Short,
			},
			&stdout,
			&stderr,
			registry,
		)
		if exitCode != ExitFindings || stderr.Len() != 0 {
			t.Fatalf(
				"runLintCheck(%v) = exit %d, stdout %q, stderr %q",
				targetIDs(targets),
				exitCode,
				stdout.String(),
				stderr.String(),
			)
		}
	}
	linux := config.AnalysisTarget{GOOS: "linux", GOARCH: "amd64"}
	windows := config.AnalysisTarget{GOOS: "windows", GOARCH: "amd64"}
	lint(linux)
	perTarget := runs.Load()
	if perTarget == 0 {
		t.Fatal("cold target run executed no rule")
	}
	lint(linux, windows)
	if runs.Load() != 2 * perTarget {
		t.Fatalf(
			"growing the matrix ran the rule %d times, want %d",
			runs.Load() - perTarget,
			perTarget,
		)
	}
}
