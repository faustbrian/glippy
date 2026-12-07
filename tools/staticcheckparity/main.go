// Command staticcheckparity holds Glippy's mapping of every Staticcheck
// check to the Glippy rule that covers it and compares both tools' findings.
// It is test tooling and is not part of the Glippy binary.
//
//	staticcheckparity table
//	staticcheckparity compare -glippy BIN [-staticcheck BIN] \
//	    [-goos linux -goarch amd64 -cgo=false] DIR...
//
//	staticcheckparity config DIR
//
// table prints docs/staticcheck-parity.md. compare runs the pinned
// Staticcheck with the covered and partial checks and Glippy with the
// covered checks' rules on each module directory, for one target, and
// normalizes both reports to path, line and check. A Staticcheck finding
// of a covered check matches any Glippy finding of one of its rules on the
// same line. It lists the covered-check findings only one tool reports,
// ignoring Glippy findings on a line where Staticcheck reports a partial
// check of the same rule. It exits 1 on any difference and 2 on a tool or
// usage failure.
//
// config prints the [lint.rules], rule options, and [[lint.overrides]]
// tables that give Glippy the same check selection as the staticcheck.conf
// files at or below DIR, merged from DIR down as Staticcheck merges them.
// initialisms, dot_import_whitelist and http_status_code_whitelist become
// rule options. Keys Staticcheck ignores are noted on stderr; a setting
// Glippy cannot express, such as a rule whose checks are partly enabled or a
// per-directory initialisms, dot_import_whitelist or
// http_status_code_whitelist list, makes it exit 1.
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// StaticcheckVersion is the Staticcheck release the mapping and the
// comparison are pinned to.
const StaticcheckVersion = "v0.8.2"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(arguments []string, stdout, stderr io.Writer) int {
	if len(arguments) == 0 {
		fmt.Fprintln(stderr, "usage: staticcheckparity table|compare|config ...")
		return 2
	}
	var err error
	exitCode := 0
	switch arguments[0] {
	case "table":
		if len(arguments) != 1 {
			err = errors.New("table takes no arguments")
			break
		}
		var table string
		table, err = Table()
		if err == nil {
			_, err = io.WriteString(stdout, table)
		}
	case "compare":
		exitCode, err = runCompare(arguments[1:], stdout)
	case "config":
		if len(arguments) != 2 {
			err = errors.New("config takes one directory")
			break
		}
		var migration Migration
		migration, err = MigrateConfig(arguments[1])
		if err != nil {
			break
		}
		if _, err = io.WriteString(stdout, migration.TOML); err != nil {
			break
		}
		for _, note := range migration.Notes {
			fmt.Fprintln(stderr, "note:", note)
		}
		for _, setting := range migration.Unmigrated {
			fmt.Fprintln(stderr, "not migrated:", setting)
			exitCode = 1
		}
	default:
		err = fmt.Errorf("unknown command %q", arguments[0])
	}
	if err != nil {
		fmt.Fprintln(stderr, "staticcheckparity:", err)
		return 2
	}
	return exitCode
}

func runCompare(arguments []string, stdout io.Writer) (int, error) {
	flags := flag.NewFlagSet("compare", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	glippy := flags.String("glippy", "", "glippy executable")
	staticcheck := flags.String(
		"staticcheck",
		"",
		"staticcheck executable at " +
			StaticcheckVersion +
			"; default installs that version",
	)
	var target Target
	flags.StringVar(&target.GOOS, "goos", "linux", "analysis GOOS")
	flags.StringVar(&target.GOARCH, "goarch", "amd64", "analysis GOARCH")
	flags.BoolVar(&target.CGOEnabled, "cgo", false, "analysis CGO_ENABLED")
	if err := flags.Parse(arguments); err != nil {
		return 0, err
	}
	if *glippy == "" || flags.NArg() == 0 {
		return 0, errors.New("compare requires -glippy and module directories")
	}
	glippyPath, err := toolPath(*glippy)
	if err != nil {
		return 0, err
	}
	var command []string
	if *staticcheck != "" {
		path, err := toolPath(*staticcheck)
		if err != nil {
			return 0, err
		}
		command = []string{path}
	} else {
		bin, err := installStaticcheck()
		if err != nil {
			return 0, err
		}
		defer os.RemoveAll(bin)
		command = []string{filepath.Join(bin, "staticcheck")}
	}
	if err := checkStaticcheckVersion(command); err != nil {
		return 0, err
	}
	covers, err := CoveredRules()
	if err != nil {
		return 0, err
	}
	partial := PartialRules()
	config, err := writeGlippyConfig(covers, target)
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(filepath.Dir(config))
	exitCode := 0
	for _, directory := range flags.Args() {
		root, err := filepath.Abs(directory)
		if err == nil {
			root, err = filepath.EvalSymlinks(root)
		}
		if err != nil {
			return 0, err
		}
		staticReport, err := runTool(
			root,
			target,
			command[0],
			append(
				command[1:],
				"-f",
				"json",
				"-checks",
				strings.Join(append(CoveredChecks(), PartialChecks()...), ","),
				"./...",
			)...,
		)
		if err != nil {
			return 0, fmt.Errorf("staticcheck in %s: %w", root, err)
		}
		glippyReport, err := runTool(
			root,
			target,
			glippyPath,
			"lint",
			"--config=" + config,
			"--reporter=json",
			"./...",
		)
		if err != nil {
			return 0, fmt.Errorf("glippy in %s: %w", root, err)
		}
		reported, err := StaticcheckFindings(
			staticReport,
			root,
			append(CoveredChecks(), PartialChecks()...),
		)
		if err != nil {
			return 0, err
		}
		expected := slices.DeleteFunc(
			slices.Clone(reported),
			func(finding Finding) bool {
				return !slices.Contains(CoveredChecks(), finding.Checks[0])
			},
		)
		actual, err := GlippyFindings(glippyReport, root, covers)
		if err != nil {
			return 0, err
		}
		onlyStaticcheck, onlyGlippy := Difference(expected, actual)
		onlyGlippy = withoutPartialMatches(onlyGlippy, reported, partial)
		fmt.Fprintf(
			stdout,
			"%s: %d staticcheck, %d glippy, %d only staticcheck, %d only glippy\n",
			root,
			len(expected),
			len(actual),
			len(onlyStaticcheck),
			len(onlyGlippy),
		)
		for _, finding := range onlyStaticcheck {
			fmt.Fprintf(stdout, "  only staticcheck: %s\n", finding)
		}
		for _, finding := range onlyGlippy {
			fmt.Fprintf(stdout, "  only glippy: %s\n", finding)
		}
		if len(onlyStaticcheck) != 0 || len(onlyGlippy) != 0 {
			exitCode = 1
		}
	}
	return exitCode, nil
}

// installStaticcheck builds the pinned Staticcheck for the host into a new
// directory, which the caller removes. It is built for the host, not the
// analyzed target, so it runs whatever -goos and -goarch select.
func installStaticcheck() (string, error) {
	bin, err := os.MkdirTemp("", "staticcheckparity-bin-")
	if err != nil {
		return "", err
	}
	install := exec.Command(
		"go",
		"install",
		"honnef.co/go/tools/cmd/staticcheck@" + StaticcheckVersion,
	)
	install.Env = append(
		os.Environ(),
		"GOBIN=" + bin,
		"GOWORK=off",
		"GOFLAGS=",
		"GOOS=",
		"GOARCH=",
		"GOTOOLCHAIN=local",
	)
	if output, err := install.CombinedOutput(); err != nil {
		os.RemoveAll(bin)
		return "", fmt.Errorf(
			"install staticcheck %s: %w: %s",
			StaticcheckVersion,
			err,
			bytes.TrimSpace(output),
		)
	}
	return bin, nil
}

// checkStaticcheckVersion refuses a Staticcheck other than the pinned one,
// whose checks the mapping describes.
func checkStaticcheckVersion(command []string) error {
	output, err := exec.Command(command[0], append(command[1:], "-version")...).Output()
	if err != nil {
		return fmt.Errorf("staticcheck -version: %w", err)
	}
	want := "(" + strings.TrimPrefix(StaticcheckVersion, "v") + ")"
	if !bytes.Contains(output, []byte(want)) {
		return fmt.Errorf(
			"staticcheck reports %q; the mapping is pinned to %s",
			bytes.TrimSpace(output),
			StaticcheckVersion,
		)
	}
	return nil
}

// Target is the build configuration both tools analyze.
type Target struct {
	GOOS, GOARCH string
	CGOEnabled bool
}

// toolPath makes a tool path absolute, because the tools run in each
// module directory; a bare name is looked up on PATH.
func toolPath(path string) (string, error) {
	if !strings.ContainsRune(path, filepath.Separator) {
		return path, nil
	}
	return filepath.Abs(path)
}

// writeGlippyConfig writes a configuration that enables exactly the rules
// that cover a compared check, with their parity options, for target.
func writeGlippyConfig(covers map[string][]string, target Target) (string, error) {
	directory, err := os.MkdirTemp("", "staticcheckparity-")
	if err != nil {
		return "", err
	}
	var config strings.Builder
	fmt.Fprintf(
		&config,
		"version = 1\n\n[analysis]\ngoos = %q\ngoarch = %q\ncgo-enabled = %t\n\n[lint]\npresets = []\n\n[lint.rules]\n",
		target.GOOS,
		target.GOARCH,
		target.CGOEnabled,
	)
	for _, rule := range sortedKeys(covers) {
		fmt.Fprintf(&config, "%q = \"warn\"\n", rule)
	}
	for _, rule := range sortedKeysOf(parityOptions) {
		if _, compared := covers[rule]; compared {
			fmt.Fprintf(
				&config,
				"\n[lint.rule-options.%q]\n%s",
				rule,
				parityOptions[rule],
			)
		}
	}
	path := filepath.Join(directory, "glippy.toml")
	if err := os.WriteFile(path, []byte(config.String()), 0o600); err != nil {
		os.RemoveAll(directory)
		return "", err
	}
	return path, nil
}

// runTool runs one analysis with the environment both tools must share:
// Glippy ignores the go env file, toolchain switching and packages drivers,
// so Staticcheck must too. Exit status 1 is a successful analysis only when
// the tool printed a report; both tools exit 1 on a failed load as well.
func runTool(directory string, target Target, binary string, arguments ...string) ([]byte, error) {
	cgoEnabled := "0"
	if target.CGOEnabled {
		cgoEnabled = "1"
	}
	command := exec.Command(binary, arguments...)
	command.Dir = directory
	command.Env = append(
		os.Environ(),
		"PWD=" + directory,
		"GOWORK=off",
		"GOENV=off",
		"GOFLAGS=",
		"GOTOOLCHAIN=local",
		"GOPACKAGESDRIVER=off",
		"GOOS=" + target.GOOS,
		"GOARCH=" + target.GOARCH,
		"CGO_ENABLED=" + cgoEnabled,
	)
	var stderr bytes.Buffer
	command.Stderr = &stderr
	output, err := command.Output()
	var exitError *exec.ExitError
	if err != nil &&
		!(errors.As(err, &exitError) &&
			exitError.ExitCode() == 1 &&
			len(bytes.TrimSpace(output)) != 0) {
		return nil, fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return output, nil
}
