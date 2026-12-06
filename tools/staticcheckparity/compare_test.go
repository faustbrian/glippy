package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

// writeModule writes a module whose a.go has line 3 and line 5 findings.
func writeModule(t *testing.T) (string, string, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	source := "package a\n\nvar x = 1\n\nvar y = 2\n"
	path := filepath.Join(root, "a.go")
	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte(source))
	return root, path, hex.EncodeToString(digest[:])
}

func glippyJSON(path, digest string, findings ...string) string {
	diagnostics := make([]string, len(findings))
	for index, finding := range findings {
		rule, offset, _ := strings.Cut(finding, "@")
		diagnostics[index] = fmt.Sprintf(
			`{"rule_id":%q,"message":"m","path":%q,"source_digest":%q,"range":{"start":%s}}`,
			rule,
			path,
			digest,
			offset,
		)
	}
	return `{"command":"lint","summary":{"complete":true},"diagnostics":[` +
		strings.Join(diagnostics, ",") +
		`]}`
}

func staticJSON(path string, findings ...string) string {
	var lines []string
	for _, finding := range findings {
		code, line, _ := strings.Cut(finding, "@")
		lines = append(
			lines,
			fmt.Sprintf(
				`{"code":%q,"location":{"file":%q,"line":%s},"message":"m"}`,
				code,
				path,
				line,
			),
		)
	}
	return strings.Join(lines, "\n") + "\n"
}

func TestFindingsAndDifference(t *testing.T) {
	t.Parallel()

	root, path, digest := writeModule(t)
	expected, err := StaticcheckFindings(
		[]byte(staticJSON(path, "SA4024@3", "SA1024@5", "ST1000@1") + "\n"),
		root,
		[]string{"SA4024", "SA1024"},
	)
	if err != nil {
		t.Fatal(err)
	}
	covers := map[string][]string{"tautological-comparison": {"SA4024", "SA4028"}}
	actual, err := GlippyFindings(
		[]byte(
			glippyJSON(
				path,
				digest,
				"tautological-comparison@11",
				"tautological-comparison@22",
				"other@11",
			),
		),
		root,
		covers,
	)
	if err != nil {
		t.Fatal(err)
	}
	onlyStaticcheck, onlyGlippy := Difference(expected, actual)
	if len(expected) != 2 || len(actual) != 2 {
		t.Fatalf("expected %v, actual %v", expected, actual)
	}
	if len(onlyStaticcheck) != 1 || onlyStaticcheck[0].String() != "a.go:5 SA1024 (m)" {
		t.Fatalf("only staticcheck = %v", onlyStaticcheck)
	}
	if len(onlyGlippy) != 1 ||
		onlyGlippy[0].String() != "a.go:5 SA4024,SA4028 (tautological-comparison)" {
		t.Fatalf("only glippy = %v", onlyGlippy)
	}
}

func TestReportsRejectBrokenInput(t *testing.T) {
	t.Parallel()

	root, path, digest := writeModule(t)
	covers := map[string][]string{"r": {"SA4024"}}
	for _, test := range
		[]struct {
			name string
			err func() error
			want string
		}{
			{
				"staticcheck json",
				func() error {
					_, err := StaticcheckFindings([]byte("{"), root, nil)
					return err
				},
				"decode staticcheck report",
			},
			{
				"staticcheck compile",
				func() error {
					_, err := StaticcheckFindings(
						[]byte(`{"code":"compile","message":"boom"}`),
						root,
						nil,
					)
					return err
				},
				"could not analyze: boom",
			},
			{
				"staticcheck outside",
				func() error {
					_, err := StaticcheckFindings(
						[]byte(staticJSON("/elsewhere/b.go", "SA4024@1")),
						root,
						[]string{"SA4024"},
					)
					return err
				},
				"outside the module root",
			},
			{
				"staticcheck long line",
				func() error {
					_, err := StaticcheckFindings(
						bytes.Repeat([]byte("x"), 17 << 20),
						root,
						nil,
					)
					return err
				},
				"read staticcheck report",
			},
			{
				"glippy json",
				func() error {
					_, err := GlippyFindings([]byte("{"), root, covers)
					return err
				},
				"decode glippy report",
			},
			{
				"glippy incomplete",
				func() error {
					_, err := GlippyFindings(
						[]byte(`{"command":"lint"}`),
						root,
						covers,
					)
					return err
				},
				"not a complete lint report",
			},
			{
				"glippy errors",
				func() error {
					_, err := GlippyFindings(
						[]byte(
							`{"command":"lint","summary":{"complete":true},"errors":[{}]}`,
						),
						root,
						covers,
					)
					return err
				},
				"has errors",
			},
			{
				"glippy missing source",
				func() error {
					_, err := GlippyFindings(
						[]byte(
							glippyJSON(
								filepath.Join(root, "missing.go"),
								digest,
								"r@0",
							),
						),
						root,
						covers,
					)
					return err
				},
				"read analyzed source",
			},
			{
				"glippy digest",
				func() error {
					_, err := GlippyFindings(
						[]byte(glippyJSON(path, "00", "r@0")),
						root,
						covers,
					)
					return err
				},
				"changed after analysis",
			},
			{
				"glippy offset",
				func() error {
					_, err := GlippyFindings(
						[]byte(glippyJSON(path, digest, "r@999")),
						root,
						covers,
					)
					return err
				},
				"outside the source",
			},
			{
				"glippy outside",
				func() error {
					_, err := GlippyFindings(
						[]byte(glippyJSON(path, digest, "r@0")),
						filepath.Join(root, "sub"),
						covers,
					)
					return err
				},
				"outside the module root",
			},
		} {
		if err := test.err(); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: error = %v, want %q", test.name, err, test.want)
		}
	}
}

// fakeTool writes an executable shell script.
func fakeTool(t *testing.T, name, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	writeExecutable(t, path, []byte("#!/bin/sh\n" + body))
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

func TestRunCompare(t *testing.T) {
	t.Parallel()

	root, path, digest := writeModule(t)
	reportPath := filepath.Join(t.TempDir(), "static.json")
	if err := os.WriteFile(reportPath, []byte(staticJSON(path, "SA4024@3")), 0o600);
		err != nil {
		t.Fatal(err)
	}
	glippyReport := filepath.Join(t.TempDir(), "glippy.json")
	if err := os.WriteFile(
		glippyReport,
		[]byte(glippyJSON(path, digest, "tautological-comparison@11")),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	staticcheck := fakeTool(
		t,
		"staticcheck",
		`if [ "$1" = -version ]; then echo "staticcheck 2026.2.2 (0.8.2)"; exit 0; fi
cat ` +
			reportPath +
			`
exit 1
`,
	)
	glippy := fakeTool(
		t,
		"glippy",
		`cat ` +
			glippyReport +
			`
`,
	)
	var stdout, stderr bytes.Buffer
	code := run(
		[]string{"compare", "-glippy", glippy, "-staticcheck", staticcheck, root},
		&stdout,
		&stderr,
	)
	if code != 0 ||
		!strings.Contains(
			stdout.String(),
			"1 staticcheck, 1 glippy, 0 only staticcheck, 0 only glippy",
		) {
		t.Fatalf("code %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
	}
	if err := os.WriteFile(
		glippyReport,
		[]byte(glippyJSON(path, digest, "tautological-comparison@22")),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	code = run(
		[]string{"compare", "-glippy", glippy, "-staticcheck", staticcheck, root},
		&stdout,
		&stderr,
	)
	if code != 1 ||
		!strings.Contains(stdout.String(), "only staticcheck: a.go:3 SA4024") ||
		!strings.Contains(stdout.String(), "only glippy: a.go:5") {
		t.Fatalf("code %d, stdout %q", code, stdout.String())
	}
}

func TestRunRejectsBadUsageAndTools(t *testing.T) {
	t.Parallel()

	root, _, _ := writeModule(t)
	good := fakeTool(
		t,
		"staticcheck",
		`if [ "$1" = -version ]; then echo "staticcheck (0.8.2)"; exit 0; fi
echo '{"code":"compile","message":"broken"}'
`,
	)
	failing := fakeTool(t, "failing", "echo nope >&2; exit 3\n")
	old := fakeTool(t, "old", `echo "staticcheck 2025.1 (0.6.1)"` + "\n")
	emptyGlippy := fakeTool(t, "glippy", "echo '{'\n")
	for _, test := range
		[]struct {
			arguments []string
			want string
		}{
			{nil, "usage"},
			{[]string{"unknown"}, `unknown command "unknown"`},
			{[]string{"table", "extra"}, "table takes no arguments"},
			{[]string{"compare", "-bogus"}, "flag provided but not defined"},
			{
				[]string{"compare", "-glippy", "g"},
				"requires -glippy and module directories",
			},
			{
				[]string{"compare", "-glippy", "g", "-staticcheck", failing, root},
				"staticcheck -version",
			},
			{
				[]string{"compare", "-glippy", "g", "-staticcheck", old, root},
				"pinned to v0.8.2",
			},
			{
				[]string{
					"compare",
					"-glippy",
					emptyGlippy,
					"-staticcheck",
					good,
					filepath.Join(root, "missing"),
				},
				"no such file",
			},
			{
				[]string{
					"compare",
					"-glippy",
					emptyGlippy,
					"-staticcheck",
					good,
					root,
				},
				"could not analyze: broken",
			},
		} {
		var stdout, stderr bytes.Buffer
		if code := run(test.arguments, &stdout, &stderr);
			code != 2 || !strings.Contains(stderr.String(), test.want) {
			t.Errorf(
				"run(%q) = %d, %q; want %q",
				test.arguments,
				code,
				stderr.String(),
				test.want,
			)
		}
	}
	staticFails := fakeTool(
		t,
		"staticfails",
		`if [ "$1" = -version ]; then echo "(0.8.2)"; exit 0; fi
echo bad >&2; exit 3
`,
	)
	var stdout, stderr bytes.Buffer
	if code := run(
		[]string{"compare", "-glippy", emptyGlippy, "-staticcheck", staticFails, root},
		&stdout,
		&stderr,
	);
		code != 2 || !strings.Contains(stderr.String(), "staticcheck in") {
		t.Fatalf("staticcheck failure = %d, %q", code, stderr.String())
	}
	staticEmpty := fakeTool(
		t,
		"staticempty",
		`if [ "$1" = -version ]; then echo "(0.8.2)"; exit 0; fi
exit 0
`,
	)
	stderr.Reset()
	if code := run(
		[]string{"compare", "-glippy", failing, "-staticcheck", staticEmpty, root},
		&stdout,
		&stderr,
	);
		code != 2 || !strings.Contains(stderr.String(), "glippy in") {
		t.Fatalf("glippy failure = %d, %q", code, stderr.String())
	}
	stderr.Reset()
	if code := run(
		[]string{"compare", "-glippy", emptyGlippy, "-staticcheck", staticEmpty, root},
		&stdout,
		&stderr,
	);
		code != 2 || !strings.Contains(stderr.String(), "decode glippy report") {
		t.Fatalf("glippy report failure = %d, %q", code, stderr.String())
	}
}

func TestRunTable(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	if code := run([]string{"table"}, &stdout, &stderr);
		code != 0 || !strings.HasPrefix(stdout.String(), "# Staticcheck Parity") {
		t.Fatalf("table = %d, %q", code, stderr.String())
	}
	if !slices.Contains(CoveredChecks(), "U1000") {
		t.Fatal("U1000 is not compared")
	}
}

func TestConfigDiagnosticsAndMultiCheckMatches(t *testing.T) {
	t.Parallel()

	root, path, digest := writeModule(t)
	if _, err := StaticcheckFindings(
		[]byte(`{"code":"config","message":"parse error"}`),
		root,
		nil,
	);
		err == nil || !strings.Contains(err.Error(), "could not analyze: parse error") {
		t.Fatalf("config diagnostic error = %v", err)
	}
	expected, err := StaticcheckFindings(
		[]byte(staticJSON(path, "SA5009@3", "SA1019@5")),
		root,
		[]string{"SA5009", "SA1019"},
	)
	if err != nil {
		t.Fatal(err)
	}
	actual, err := GlippyFindings(
		[]byte(glippyJSON(path, digest, "printf-arguments@11", "partial-rule@22")),
		root,
		map[string][]string{
			"printf-arguments": {"SA1006", "SA5009"},
			"partial-rule": {"SA4024"},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	covered := expected[:1]
	onlyStaticcheck, onlyGlippy := Difference(covered, actual)
	if len(onlyStaticcheck) != 0 || len(onlyGlippy) != 1 {
		t.Fatalf("difference = %v, %v", onlyStaticcheck, onlyGlippy)
	}
	kept := withoutPartialMatches(
		onlyGlippy,
		expected,
		map[string][]string{"partial-rule": {"SA1019"}},
	)
	if len(kept) != 0 {
		t.Fatalf("partial match kept %v", kept)
	}
	kept = withoutPartialMatches(
		onlyGlippy,
		expected,
		map[string][]string{"partial-rule": {"SA4028"}},
	)
	if len(kept) != 1 {
		t.Fatalf("unrelated partial check dropped %v", onlyGlippy)
	}
}

// TestRunCompareRunsBothToolsForTheTarget records each tool's arguments and
// environment, and checks that a failed load exiting 1 with no report is a
// tool failure.
func TestRunCompareRunsBothToolsForTheTarget(t *testing.T) {
	t.Parallel()

	root, _, _ := writeModule(t)
	record := t.TempDir()
	staticcheck := fakeTool(
		t,
		"staticcheck",
		`if [ "$1" = -version ]; then echo "(0.8.2)"; exit 0; fi
echo "$@ GOOS=$GOOS GOARCH=$GOARCH CGO_ENABLED=$CGO_ENABLED GOENV=$GOENV GOPACKAGESDRIVER=$GOPACKAGESDRIVER" > ` +
			record +
			`/static
exit 0
`,
	)
	glippy := fakeTool(
		t,
		"glippy",
		`config=${2#--config=}
cp "$config" ` +
			record +
			`/config.toml
echo '{"command":"lint","summary":{"complete":true},"diagnostics":[]}'
`,
	)
	relative, err := filepath.Rel(".", glippy)
	if err != nil {
		relative = glippy
	}
	var stdout, stderr bytes.Buffer
	code := run(
		[]string{
			"compare",
			"-glippy",
			relative,
			"-staticcheck",
			staticcheck,
			"-goos",
			"darwin",
			"-goarch",
			"arm64",
			"-cgo",
			root,
		},
		&stdout,
		&stderr,
	)
	if code != 0 {
		t.Fatalf("code %d, %q", code, stderr.String())
	}
	static, err := os.ReadFile(filepath.Join(record, "static"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range
		[]string{
			"-f json -checks ",
			"U1000",
			"SA4003",
			"./...",
			"GOOS=darwin GOARCH=arm64 CGO_ENABLED=1 GOENV=off GOPACKAGESDRIVER=off",
		} {
		if !strings.Contains(string(static), want) {
			t.Errorf("staticcheck ran with %q, missing %q", static, want)
		}
	}
	config, err := os.ReadFile(filepath.Join(record, "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range
		[]string{
			`goos = "darwin"`,
			`goarch = "arm64"`,
			"cgo-enabled = true",
			`"unused-identifier" = "warn"`,
			"[lint.rule-options.\"nil-context\"]\ninclude-tests = true\n",
		} {
		if !strings.Contains(string(config), want) {
			t.Errorf("config %q is missing %q", config, want)
		}
	}
	if strings.Contains(string(config), `"impossible-comparison"`) ||
		strings.Contains(string(config), `"exported-api-documentation"`) {
		t.Errorf("config enables a rule of a partial check only: %q", config)
	}
	failedLoad := fakeTool(
		t,
		"failedload",
		`if [ "$1" = -version ]; then echo "(0.8.2)"; exit 0; fi
echo "go list failed" >&2
exit 1
`,
	)
	stderr.Reset()
	if code := run(
		[]string{"compare", "-glippy", glippy, "-staticcheck", failedLoad, root},
		&stdout,
		&stderr,
	);
		code != 2 || !strings.Contains(stderr.String(), "go list failed") {
		t.Fatalf("failed load = %d, %q", code, stderr.String())
	}
}
