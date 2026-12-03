// Command policyequivalence proves that Glippy's policy rules report exactly
// what go-analysis reports (ADR 0023). It converts a go-analysis policy to a
// .glippy.toml and compares both tools' findings module by module. It is
// test tooling and is not part of the Glippy binary.
//
//	policyequivalence convert -policy analysis.yml [-rules id,id] \
//	    [-goos linux -goarch amd64 -cgo=false]
//	policyequivalence compare -golib-analysis BIN -glippy BIN \
//	    -policy analysis.yml -config .glippy.toml [-rules id,id] DIR...
//
// -rules selects the rules Glippy has ported so far; the default is every
// go-analysis rule. compare analyzes the target in the configuration's
// [analysis] table with both tools, runs each tool twice per module, requires
// byte-identical repeated reports, requires Glippy severities to match the
// go-analysis status (error exactly for blocking rules), and requires the same
// multiset of rule, package, path, line, column, and message. That is strictly
// stronger than comparing reports normalized to enclosing declarations. It
// exits 1 on any difference and 2 on a tool or usage failure.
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

	"github.com/pelletier/go-toml/v2"
	"golang.org/x/mod/modfile"

	shared "github.com/faustbrian/go-analysis/analysis"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(arguments []string, stdout, stderr io.Writer) int {
	if len(arguments) == 0 {
		fmt.Fprintln(stderr, "usage: policyequivalence convert|compare ...")
		return 2
	}
	var err error
	exitCode := 0
	switch arguments[0] {
	case "convert":
		err = runConvert(arguments[1:], stdout)
	case "compare":
		exitCode, err = runCompare(arguments[1:], stdout)
	default:
		err = fmt.Errorf("unknown command %q", arguments[0])
	}
	if err != nil {
		fmt.Fprintln(stderr, "policyequivalence:", err)
		return 2
	}
	return exitCode
}

func runConvert(arguments []string, stdout io.Writer) error {
	flags := flag.NewFlagSet("convert", flag.ContinueOnError)
	policyPath := flags.String("policy", "", "go-analysis YAML policy")
	ruleList := flags.String(
		"rules",
		"",
		"comma-separated rule IDs; default every go-analysis rule",
	)
	goos := flags.String("goos", "linux", "analysis GOOS")
	goarch := flags.String("goarch", "amd64", "analysis GOARCH")
	cgo := flags.Bool("cgo", false, "analysis CGO_ENABLED")
	if err := flags.Parse(arguments); err != nil {
		return err
	}
	if *policyPath == "" || flags.NArg() != 0 {
		return errors.New("convert requires -policy and no arguments")
	}
	ruleIDs, err := selectedRules(*ruleList)
	if err != nil {
		return err
	}
	contents, err := os.ReadFile(*policyPath)
	if err != nil {
		return err
	}
	converted, err := ConvertPolicy(
		*policyPath,
		contents,
		Target{GOOS: *goos, GOARCH: *goarch, CGOEnabled: *cgo},
		ruleIDs,
	)
	if err != nil {
		return err
	}
	_, err = stdout.Write(converted)
	return err
}

// comparison holds the resolved inputs shared by every module.
type comparison struct {
	goAnalysis, glippy, policy, config string
	ruleIDs []string
	blocking map[string]bool
	target Target
}

func runCompare(arguments []string, stdout io.Writer) (int, error) {
	flags := flag.NewFlagSet("compare", flag.ContinueOnError)
	var settings comparison
	flags.StringVar(&settings.goAnalysis, "golib-analysis", "", "golib-analysis executable")
	flags.StringVar(&settings.glippy, "glippy", "", "glippy executable")
	flags.StringVar(&settings.policy, "policy", "", "go-analysis YAML policy")
	flags.StringVar(&settings.config, "config", "", "converted .glippy.toml")
	ruleList := flags.String("rules", "", "comma-separated rule IDs; default every rule")
	if err := flags.Parse(arguments); err != nil {
		return 2, err
	}
	required := []string{settings.goAnalysis, settings.glippy, settings.policy, settings.config}
	if slices.Contains(required, "") || flags.NArg() == 0 {
		return 2, errors.New(
			"compare requires -golib-analysis, -glippy, -policy, -config, and modules",
		)
	}
	var err error
	if settings.ruleIDs, err = selectedRules(*ruleList); err != nil {
		return 2, err
	}
	for _, path := range []*string{&settings.policy, &settings.config} {
		if *path, err = filepath.Abs(*path); err != nil {
			return 2, err
		}
	}
	policyContents, err := os.ReadFile(settings.policy)
	if err != nil {
		return 2, err
	}
	goAnalysisPolicy, err := parseGoAnalysisPolicy(settings.policy, policyContents)
	if err != nil {
		return 2, err
	}
	settings.blocking = make(map[string]bool)
	for ruleID, rulePolicy := range goAnalysisPolicy.Rules {
		settings.blocking[ruleID] = rulePolicy.Status == shared.StatusBlocking
	}
	if settings.target, err = configuredTarget(settings.config); err != nil {
		return 2, err
	}

	differences := 0
	for _, directory := range flags.Args() {
		expected, onlyGoAnalysis, onlyGlippy, err := settings.module(directory)
		if err != nil {
			return 2, fmt.Errorf("%s: %w", directory, err)
		}
		status := "identical"
		if len(onlyGoAnalysis) != 0 || len(onlyGlippy) != 0 {
			status = "DIFFERENT"
			differences++
		}
		fmt.Fprintf(stdout, "%s\tfindings=%d\t%s\n", directory, expected, status)
		for _, finding := range onlyGoAnalysis {
			fmt.Fprintf(stdout, "  only golib-analysis: %s\n", finding)
		}
		for _, finding := range onlyGlippy {
			fmt.Fprintf(stdout, "  only glippy: %s\n", finding)
		}
	}
	if differences != 0 {
		return 1, nil
	}
	return 0, nil
}

// module runs both tools on one module and returns the go-analysis finding
// count and the findings only one tool reported.
func (c comparison) module(directory string) (int, []Finding, []Finding, error) {
	root, err := canonicalRoot(directory)
	if err != nil {
		return 0, nil, nil, err
	}
	modulePath, err := modulePathOf(root)
	if err != nil {
		return 0, nil, nil, err
	}
	environment := analysisEnvironment(root, c.target)
	goArguments := []string{
		"check",
		"-config",
		c.policy,
		"-root",
		root,
		"-format",
		"json",
		"./...",
	}
	goReport, err := repeatedRun(root, environment, c.goAnalysis, goArguments...)
	if err != nil {
		return 0, nil, nil, fmt.Errorf("golib-analysis: %w", err)
	}
	glippyArguments := []string{"lint", "--config=" + c.config, "--reporter=json", "./..."}
	glippyReport, err := repeatedRun(root, environment, c.glippy, glippyArguments...)
	if err != nil {
		return 0, nil, nil, fmt.Errorf("glippy: %w", err)
	}
	expected, err := GoAnalysisFindings(goReport)
	if err != nil {
		return 0, nil, nil, err
	}
	unselected := func(finding Finding) bool {
		return !slices.Contains(c.ruleIDs, finding.Rule)
	}
	expected = slices.DeleteFunc(expected, unselected)
	actual, err := GlippyFindings(glippyReport, root, modulePath, c.ruleIDs, c.blocking)
	if err != nil {
		return 0, nil, nil, err
	}
	onlyGoAnalysis, onlyGlippy := Difference(expected, actual)
	return len(expected), onlyGoAnalysis, onlyGlippy, nil
}

func selectedRules(list string) ([]string, error) {
	known := goAnalysisRuleIDs()
	if list == "" {
		return known, nil
	}
	selected := strings.Split(list, ",")
	for _, ruleID := range selected {
		if !slices.Contains(known, ruleID) {
			return nil, fmt.Errorf("unknown go-analysis rule %q", ruleID)
		}
	}
	return selected, nil
}

// configuredTarget reads the target Glippy analyzes from the converted
// configuration, so go-analysis is run against the same one.
func configuredTarget(path string) (Target, error) {
	contents, err := os.ReadFile(path)
	if err != nil {
		return Target{}, err
	}
	var document struct {
		Analysis struct {
			GOOS string `toml:"goos"`
			GOARCH string `toml:"goarch"`
			CGOEnabled *bool `toml:"cgo-enabled"`
		} `toml:"analysis"`
	}
	if err := toml.Unmarshal(contents, &document); err != nil {
		return Target{}, fmt.Errorf("decode %s: %w", path, err)
	}
	analysisTable := document.Analysis
	if analysisTable.GOOS == "" ||
		analysisTable.GOARCH == "" ||
		analysisTable.CGOEnabled == nil {
		return Target{}, fmt.Errorf(
			"%s must set analysis goos, goarch, and cgo-enabled",
			path,
		)
	}
	return Target{
		GOOS: analysisTable.GOOS,
		GOARCH: analysisTable.GOARCH,
		CGOEnabled: *analysisTable.CGOEnabled,
	}, nil
}

// analysisEnvironment pins every input the two tools would otherwise read
// differently: Glippy ignores the go env file, toolchain switching and
// packages drivers, so go-analysis must too.
func analysisEnvironment(root string, target Target) []string {
	cgoEnabled := "0"
	if target.CGOEnabled {
		cgoEnabled = "1"
	}
	return append(
		os.Environ(),
		"PWD=" + root,
		"GOWORK=off",
		"GOENV=off",
		"GOFLAGS=",
		"GOTOOLCHAIN=local",
		"GOPACKAGESDRIVER=off",
		"GOOS=" + target.GOOS,
		"GOARCH=" + target.GOARCH,
		"CGO_ENABLED=" + cgoEnabled,
	)
}

// canonicalRoot resolves symlinks so both tools and the path comparison see
// the same physical module root.
func canonicalRoot(directory string) (string, error) {
	absolute, err := filepath.Abs(directory)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(absolute)
}

// repeatedRun runs one tool twice and requires identical reports. Exit
// statuses 0 and 1 (findings) are both successful analyses.
func repeatedRun(
	directory string,
	environment []string,
	binary string,
	arguments ...string,
) ([]byte, error) {
	var first []byte
	for attempt := range 2 {
		command := exec.Command(binary, arguments...)
		command.Dir = directory
		command.Env = environment
		var stderr bytes.Buffer
		command.Stderr = &stderr
		output, err := command.Output()
		var exitError *exec.ExitError
		if err != nil && !(errors.As(err, &exitError) && exitError.ExitCode() == 1) {
			return nil, fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
		}
		if attempt == 0 {
			first = output
		} else if !bytes.Equal(first, output) {
			return nil, errors.New("repeated runs produced different reports")
		}
	}
	return first, nil
}

func modulePathOf(root string) (string, error) {
	contents, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return "", err
	}
	modulePath := modfile.ModulePath(contents)
	if modulePath == "" {
		return "", fmt.Errorf("%s/go.mod declares no module", root)
	}
	return modulePath, nil
}
