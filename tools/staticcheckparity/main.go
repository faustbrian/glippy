// Command staticcheckparity holds Glippy's mapping of every Staticcheck
// check to the Glippy rule that covers it and compares both tools' findings.
// It is test tooling and is not part of the Glippy binary.
//
//	staticcheckparity table
//	staticcheckparity compare -glippy BIN [-staticcheck BIN] DIR...
//
// table prints docs/staticcheck-parity.md. compare runs the pinned
// Staticcheck with the covered checks and Glippy with their rules on each
// module directory, normalizes both reports to path, line and check, and
// lists the findings only one tool reports. It exits 1 on any difference
// and 2 on a tool or usage failure.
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
		fmt.Fprintln(stderr, "usage: staticcheckparity table|compare ...")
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
			"; default go run of that version",
	)
	if err := flags.Parse(arguments); err != nil {
		return 0, err
	}
	if *glippy == "" || flags.NArg() == 0 {
		return 0, errors.New("compare requires -glippy and module directories")
	}
	command := []string{"go", "run", "honnef.co/go/tools/cmd/staticcheck@" + StaticcheckVersion}
	if *staticcheck != "" {
		command = []string{*staticcheck}
	}
	if err := checkStaticcheckVersion(command); err != nil {
		return 0, err
	}
	covers, err := CoveredRules()
	if err != nil {
		return 0, err
	}
	config, err := writeGlippyConfig(covers)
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
			command[0],
			append(
				command[1:],
				"-f",
				"json",
				"-checks",
				strings.Join(CoveredChecks(), ","),
				"./...",
			)...,
		)
		if err != nil {
			return 0, fmt.Errorf("staticcheck in %s: %w", root, err)
		}
		glippyReport, err := runTool(
			root,
			*glippy,
			"lint",
			"--config=" + config,
			"--reporter=json",
			"./...",
		)
		if err != nil {
			return 0, fmt.Errorf("glippy in %s: %w", root, err)
		}
		expected, err := StaticcheckFindings(staticReport, root, CoveredChecks())
		if err != nil {
			return 0, err
		}
		actual, err := GlippyFindings(glippyReport, root, covers)
		if err != nil {
			return 0, err
		}
		onlyStaticcheck, onlyGlippy := Difference(expected, actual)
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

// writeGlippyConfig writes a configuration that enables exactly the rules
// that cover a compared check.
func writeGlippyConfig(covers map[string][]string) (string, error) {
	directory, err := os.MkdirTemp("", "staticcheckparity-")
	if err != nil {
		return "", err
	}
	var config strings.Builder
	config.WriteString("version = 1\n\n[lint]\npresets = []\n\n[lint.rules]\n")
	for _, rule := range sortedKeys(covers) {
		fmt.Fprintf(&config, "%q = \"warn\"\n", rule)
	}
	path := filepath.Join(directory, "glippy.toml")
	if err := os.WriteFile(path, []byte(config.String()), 0o600); err != nil {
		os.RemoveAll(directory)
		return "", err
	}
	return path, nil
}

// runTool runs one analysis with the environment both tools must share.
// Exit statuses 0 and 1, findings, are both successful analyses.
func runTool(directory, binary string, arguments ...string) ([]byte, error) {
	command := exec.Command(binary, arguments...)
	command.Dir = directory
	command.Env = append(
		os.Environ(),
		"PWD=" + directory,
		"GOWORK=off",
		"GOFLAGS=",
		"GOTOOLCHAIN=local",
	)
	var stderr bytes.Buffer
	command.Stderr = &stderr
	output, err := command.Output()
	var exitError *exec.ExitError
	if err != nil && !(errors.As(err, &exitError) && exitError.ExitCode() == 1) {
		return nil, fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return output, nil
}
