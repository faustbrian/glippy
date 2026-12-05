package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

type glippyDiagnostic struct {
	rule string
	severity string
	path string
	digest string
	start int
}

func glippyJSON(category string, diagnostics ...glippyDiagnostic) string {
	records := make([]string, len(diagnostics))
	for index, diagnostic := range diagnostics {
		records[index] = `{"rule_id":` +
			quote(diagnostic.rule) +
			`,"severity":` +
			quote(diagnostic.severity) +
			`,"message":"lifecycle/no-init: package init","path":` +
			quote(diagnostic.path) +
			`,"source_digest":` +
			quote(diagnostic.digest) +
			`,"range":{"start":` +
			strconv.Itoa(diagnostic.start) +
			`}}`
	}
	return `{"command":"lint","outcome":{"category":` +
		quote(category) +
		`},"summary":{"complete":true},"errors":[],"diagnostics":[` +
		strings.Join(records, ",") +
		`]}`
}

func sourceDigest(source string) string {
	digest := sha256.Sum256([]byte(source))
	return hex.EncodeToString(digest[:])
}

func TestGlippyFindingsMatchGoAnalysisPositions(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	source := "package worker\n\nfunc init() {}\n\n\tfunc  init() {}\n"
	path := filepath.Join(root, "internal", "worker", "worker.go")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	digest := sourceDigest(source)
	report := glippyJSON(
		"success",
		glippyDiagnostic{
			"lifecycle/no-init",
			"warn",
			path,
			digest,
			strings.LastIndex(source, "init"),
		},
		glippyDiagnostic{
			"lifecycle/no-init",
			"warn",
			path,
			digest,
			strings.Index(source, "init"),
		},
		glippyDiagnostic{"nil-error-wrap", "warn", path, "unchecked", 0},
	)
	actual, err := GlippyFindings(
		[]byte(report),
		root,
		"example.com/service",
		[]string{"lifecycle/no-init"},
		map[string]bool{},
	)
	if err != nil {
		t.Fatal(err)
	}
	expected, err := GoAnalysisFindings(
		[]byte(
			`{"diagnostics":[` +
				`{"rule":"lifecycle/no-init","package":"example.com/service/internal/worker",` +
				`"filename":"internal/worker/worker.go","line":5,"column":8,"message":"lifecycle/no-init: package init"},` +
				`{"rule":"lifecycle/no-init","package":"example.com/service/internal/worker",` +
				`"filename":"internal/worker/worker.go","line":3,"column":6,"message":"lifecycle/no-init: package init"}]}`,
		),
	)
	if err != nil {
		t.Fatal(err)
	}
	onlyGoAnalysis, onlyGlippy := Difference(expected, actual)
	if len(onlyGoAnalysis) != 0 || len(onlyGlippy) != 0 || len(actual) != 2 {
		t.Fatalf("findings differ: %v / %v (actual %v)", onlyGoAnalysis, onlyGlippy, actual)
	}

	shifted := append([]Finding(nil), actual...)
	shifted[0].Column++
	onlyGoAnalysis, onlyGlippy = Difference(expected, shifted)
	if len(onlyGoAnalysis) != 1 || len(onlyGlippy) != 1 {
		t.Fatalf(
			"a column difference was not reported: %v / %v",
			onlyGoAnalysis,
			onlyGlippy,
		)
	}
	onlyGoAnalysis, onlyGlippy = Difference(append(expected, expected[0]), actual)
	if len(onlyGoAnalysis) != 1 || len(onlyGlippy) != 0 {
		t.Fatalf("a count difference was not reported: %v / %v", onlyGoAnalysis, onlyGlippy)
	}
}

func TestGlippyFindingsRejectUnprovableReports(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	source := "package a\n"
	path := filepath.Join(root, "a.go")
	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(filepath.Dir(root), "outside.go")
	digest := sourceDigest(source)
	rule := []string{"lifecycle/no-init"}
	blocking := map[string]bool{"lifecycle/no-init": true}
	cases := map[string]string{
		"incomplete": `{"command":"lint","summary":{"complete":false},"diagnostics":[]}`,
		"not lint": `{"command":"check","summary":{"complete":true},"diagnostics":[]}`,
		"package problem": `{"command":"lint","summary":{"complete":true},"package_diagnostics":[{}]}`,
		"changed source": glippyJSON(
			"findings",
			glippyDiagnostic{"lifecycle/no-init", "error", path, "00", 0},
		),
		"changed on second record": glippyJSON(
			"findings",
			glippyDiagnostic{"lifecycle/no-init", "error", path, digest, 0},
			glippyDiagnostic{"lifecycle/no-init", "error", path, "00", 0},
		),
		"advisory severity for blocking rule": glippyJSON(
			"success",
			glippyDiagnostic{"lifecycle/no-init", "warn", path, digest, 0},
		),
		"outcome disagrees": glippyJSON(
			"success",
			glippyDiagnostic{"lifecycle/no-init", "error", path, digest, 0},
		),
		"outside root": glippyJSON(
			"findings",
			glippyDiagnostic{"lifecycle/no-init", "error", outside, digest, 0},
		),
		"offset past source": glippyJSON(
			"findings",
			glippyDiagnostic{"lifecycle/no-init", "error", path, digest, 99},
		),
		"malformed": `{`,
	}
	if err := os.WriteFile(outside, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(
		func() {
			_ = os.Remove(outside)
		},
	)
	for name, report := range cases {
		if _, err := GlippyFindings([]byte(report), root, "example.com/a", rule, blocking);
			err == nil {
			t.Fatalf("%s: GlippyFindings() accepted the report", name)
		}
	}
	for name, report := range map[string]string{"malformed": "{", "no diagnostics list": "{}"} {
		if _, err := GoAnalysisFindings([]byte(report)); err == nil {
			t.Fatalf("%s: GoAnalysisFindings() accepted the report", name)
		}
	}
}

func TestModulePathOfIgnoresComments(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/service // comment\n\ngo 1.26.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	if modulePath, err := modulePathOf(root);
		err != nil || modulePath != "example.com/service" {
		t.Fatalf("modulePathOf() = %q, %v", modulePath, err)
	}
	empty := t.TempDir()
	if err := os.WriteFile(filepath.Join(empty, "go.mod"), []byte("go 1.26.0\n"), 0o600);
		err != nil {
		t.Fatal(err)
	}
	if _, err := modulePathOf(empty); err == nil {
		t.Fatal("modulePathOf() accepted a go.mod without a module")
	}
}

func TestRunReportsUsageFailures(t *testing.T) {
	t.Parallel()

	for _, arguments := range
		[][]string{
			{},
			{"unknown"},
			{"convert"},
			{"convert", "-policy", "analysis.yml", "-rules", "missing/rule"},
			{"compare", "-glippy", "glippy"},
			{
				"compare",
				"-golib-analysis",
				"a",
				"-glippy",
				"b",
				"-policy",
				"p",
				"-config",
				"c",
				"-rules",
				"missing/rule",
				".",
			},
		} {
		var stdout bytes.Buffer
		var stderr bytes.Buffer
		if exitCode := run(arguments, &stdout, &stderr);
			exitCode != 2 || stderr.Len() == 0 {
			t.Fatalf("run(%q) = %d, stderr %q", arguments, exitCode, stderr.String())
		}
	}
}

func quote(value string) string {
	return `"` + strings.ReplaceAll(value, `\`, `\\`) + `"`
}

// writeStub writes an executable that prints the reports in order, one per
// invocation, repeating the last, and exits with status.
func writeStub(t *testing.T, directory, name string, status int, reports ...string) string {
	t.Helper()
	counter := filepath.Join(directory, name + ".count")
	script := "#!/bin/sh\ncount=$(cat " +
		quote(counter) +
		" 2>/dev/null || echo 0)\n" +
		"echo $((count + 1)) > " +
		quote(counter) +
		"\n"
	for index, report := range reports {
		reportPath := filepath.Join(directory, name + "." + strconv.Itoa(index) + ".json")
		if err := os.WriteFile(reportPath, []byte(report), 0o600); err != nil {
			t.Fatal(err)
		}
		condition := "[ \"$count\" -ge " + strconv.Itoa(index) + " ]"
		script += "if " + condition + "; then report=" + quote(reportPath) + "; fi\n"
	}
	script += "cat \"$report\"\nexit " + strconv.Itoa(status) + "\n"
	path := filepath.Join(directory, name)
	writeExecutable(t, path, []byte(script))
	return path
}

// writeExecutable writes an executable file while holding syscall.ForkLock
// for reading. A parallel test that forks a child inherits every open file
// descriptor until the child execs, so a fork between opening and closing
// the file leaves a write descriptor in the child, and exec of the file
// then fails on Linux with ETXTBSY ("text file busy"). Forking takes
// ForkLock for writing, so no fork can happen while the file is open.
// Renaming a finished temporary file into place would not help: the
// inherited descriptor refers to the same inode.
//
// On Linux the os package probes for pidfd support once, with a clone that
// does not take ForkLock. Finding the current process runs that probe to
// completion first, so it cannot copy the descriptor either.
func writeExecutable(t *testing.T, path string, content []byte) {
	t.Helper()
	if process, err := os.FindProcess(os.Getpid()); err == nil {
		process.Release()
	}
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	if err := os.WriteFile(path, content, 0o700); err != nil {
		t.Fatal(err)
	}
}

func TestCompareRunsBothToolsPerModule(t *testing.T) {
	t.Parallel()

	module := t.TempDir()
	source := "package service\n\nfunc init() {}\n"
	sourcePath := filepath.Join(module, "service.go")
	tools := t.TempDir()
	policyPath := filepath.Join(tools, "analysis.yml")
	configPath := filepath.Join(tools, "glippy.toml")
	for path, contents := range
		map[string]string{
			filepath.Join(
				module,
				"go.mod",
			): "module example.com/service\n\ngo 1.26.0\n",
			sourcePath: source,
			policyPath: "version: 1\n",
			configPath: "version = 1\n[analysis]\ngoos = \"linux\"\ngoarch = \"amd64\"\ncgo-enabled = false\n",
		} {
		if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	resolvedSource, err := filepath.EvalSymlinks(sourcePath)
	if err != nil {
		t.Fatal(err)
	}
	digest := sourceDigest(source)
	goAnalysis := writeStub(
		t,
		tools,
		"golib-analysis",
		0,
		`{"diagnostics":[{"rule":"lifecycle/no-init","package":"example.com/service",` +
			`"filename":"service.go","line":3,"column":6,"message":"lifecycle/no-init: package init"}]}`,
	)
	report := func(start int) string {
		return glippyJSON(
			"success",
			glippyDiagnostic{
				"lifecycle/no-init",
				"warn",
				resolvedSource,
				digest,
				start,
			},
		)
	}
	matching := writeStub(t, tools, "glippy-matching", 0, report(strings.Index(source, "init")))
	shifted := writeStub(t, tools, "glippy-shifted", 0, report(0))
	unstable := writeStub(t, tools, "glippy-unstable", 0, report(0), report(1))
	failing := writeStub(t, tools, "glippy-failing", 3, "")
	compare := func(glippy string, extra ...string) (int, string) {
		arguments := append(
			[]string{
				"compare",
				"-golib-analysis",
				goAnalysis,
				"-glippy",
				glippy,
				"-policy",
				policyPath,
				"-config",
				configPath,
				"-rules",
				"lifecycle/no-init",
			},
			extra...,
		)
		var stdout bytes.Buffer
		var stderr bytes.Buffer
		exitCode := run(append(arguments, module), &stdout, &stderr)
		return exitCode, stdout.String() + stderr.String()
	}
	if exitCode, output := compare(matching);
		exitCode != 0 || !strings.Contains(output, "findings=1\tidentical") {
		t.Fatalf("matching compare = %d, %q", exitCode, output)
	}
	if exitCode, output := compare(shifted);
		exitCode != 1 ||
			!strings.Contains(output, "DIFFERENT") ||
			!strings.Contains(
				output,
				"only glippy: lifecycle/no-init\texample.com/service\tservice.go:1:1",
			) {
		t.Fatalf("shifted compare = %d, %q", exitCode, output)
	}
	if exitCode, output := compare(unstable);
		exitCode != 2 ||
			!strings.Contains(output, "repeated runs produced different reports") {
		t.Fatalf("unstable compare = %d, %q", exitCode, output)
	}
	if exitCode, output := compare(failing);
		exitCode != 2 || !strings.Contains(output, "glippy: exit status 3") {
		t.Fatalf("failing compare = %d, %q", exitCode, output)
	}
}

func TestConfiguredTargetRequiresTheAnalysisTable(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	path := filepath.Join(directory, "glippy.toml")
	if err := os.WriteFile(path, []byte("version = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := configuredTarget(path); err == nil {
		t.Fatal("configuredTarget() accepted a configuration without [analysis]")
	}
	environment := strings.Join(
		analysisEnvironment(
			"/module",
			Target{GOOS: "linux", GOARCH: "arm64", CGOEnabled: true},
		),
		"\n",
	)
	for _, want := range
		[]string{
			"PWD=/module",
			"GOENV=off",
			"GOTOOLCHAIN=local",
			"GOARCH=arm64",
			"CGO_ENABLED=1",
		} {
		if !strings.Contains(environment, want) {
			t.Fatalf("analysisEnvironment() lacks %s", want)
		}
	}
}
