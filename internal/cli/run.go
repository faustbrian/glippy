// Package cli owns Glippy command dispatch and process-facing I/O contracts.
package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/completion"
	"github.com/faustbrian/glippy/internal/config"
	glippydiff "github.com/faustbrian/glippy/internal/diff"
	"github.com/faustbrian/glippy/internal/discovery"
	"github.com/faustbrian/glippy/internal/filesystem"
	glippyformat "github.com/faustbrian/glippy/internal/format"
	"github.com/faustbrian/glippy/internal/goversion"
	glippyreport "github.com/faustbrian/glippy/internal/report"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
	glippyversion "github.com/faustbrian/glippy/internal/version"
)

const (
	ExitSuccess = 0
	ExitFindings = 1
	ExitSourceError = 2
	ExitInvalidInvocation = 3
	ExitConflict = 4
	ExitFilesystemError = 5
	ExitInternalError = 6
	ExitCanceled = 130
)

var defaultFormatOptions = glippyformat.Options{Width: 100, TabWidth: 8, FitBudget: 1_000}

const formatUsage = "glippy: expected 'fmt [--write|--check|--diff] [--reporter=text|json] [--config=<path>] [--stdin-filepath=<path>] [--fragment=declaration|statement|expression] [path...]'\n"

const completionUsage = "glippy: expected 'completion <bash|zsh|fish>'\n"

const initUsage = "glippy: expected 'init [--profile=<profile>] [directory]'\n"

const configUsage = "glippy: expected 'config <check|show> [--config=<path>] [path]'\n"

const rulesUsage = "glippy: expected 'rules [--preset=<preset>] [--fixable] [--tier=lexical|syntax|types|cfg|ssa]'\n"

const explainUsage = "glippy: expected 'explain <rule> [--json]'\n"

const versionUsage = "glippy: expected 'version'\n"

const maximumFormatWorkers = 8

type formatInvocation struct {
	fragmentKind source.FragmentKind
	stdinFilepath string
	configPath string
	paths []string
	reporter glippyreport.Format
	check bool
	diff bool
	write bool
}

// Run executes one Glippy invocation against explicit process streams.
func Run(arguments []string, stdin io.Reader, stdout, stderr io.Writer) int {
	return RunContext(context.Background(), arguments, stdin, stdout, stderr)
}

// RunContext executes one Glippy invocation and observes cancellation between bounded operations.
func RunContext(
	ctx context.Context,
	arguments []string,
	stdin io.Reader,
	stdout, stderr io.Writer,
) int {
	if stdin == nil || stdout == nil || stderr == nil {
		if stderr == nil {
			return ExitFilesystemError
		}
		return report(stderr, ExitFilesystemError, "glippy: process streams are required\n")
	}
	if topic, requested, valid := parseHelpInvocation(arguments); requested {
		if !valid {
			return report(stderr, ExitInvalidInvocation, helpUsage)
		}
		return runHelp(ctx, topic, stdout, stderr)
	}
	if len(arguments) > 0 && arguments[0] == "version" {
		return runVersion(ctx, arguments, stdout, stderr)
	}
	if len(arguments) > 0 && arguments[0] == "lsp" {
		invocation, valid := parseLSPInvocation(arguments)
		if !valid {
			return report(stderr, ExitInvalidInvocation, lspUsage)
		}
		registry, err := rulecatalog.NewRegistry()
		if err != nil {
			return report(
				stderr,
				ExitInternalError,
				"glippy lsp: initialize rule registry: %v\n",
				err,
			)
		}
		return runLSP(ctx, invocation, stdin, stdout, stderr, registry)
	}
	if len(arguments) > 0 && arguments[0] == "completion" {
		registry, err := rulecatalog.NewRegistry()
		if err != nil {
			return report(
				stderr,
				ExitInternalError,
				"glippy completion: initialize rule registry: %v\n",
				err,
			)
		}
		return runCompletion(ctx, arguments, stdout, stderr, registry)
	}
	if len(arguments) > 0 && arguments[0] == "init" {
		return runInit(ctx, arguments, stdout, stderr)
	}
	if len(arguments) > 0 && arguments[0] == "config" {
		registry, err := rulecatalog.NewRegistry()
		if err != nil {
			return report(
				stderr,
				ExitInternalError,
				"glippy config: initialize rule registry: %v\n",
				err,
			)
		}
		return runConfig(ctx, arguments, stdout, stderr, registry)
	}
	if len(arguments) > 0 && arguments[0] == "rules" {
		registry, err := rulecatalog.NewRegistry()
		if err != nil {
			return report(
				stderr,
				ExitInternalError,
				"glippy rules: initialize rule registry: %v\n",
				err,
			)
		}
		return runRules(ctx, arguments, stdout, stderr, registry)
	}
	if len(arguments) > 0 && arguments[0] == "wire" {
		return runWire(ctx, arguments, stdout, stderr)
	}
	if len(arguments) > 0 && arguments[0] == "explain" {
		registry, err := rulecatalog.NewRegistry()
		if err != nil {
			return report(
				stderr,
				ExitInternalError,
				"glippy explain: initialize rule registry: %v\n",
				err,
			)
		}
		return runExplain(ctx, arguments, stdout, stderr, registry)
	}
	if len(arguments) > 0 && arguments[0] == "check" {
		invocation, valid := parseCheckInvocation(arguments)
		if !valid {
			return reportInvalidCheckInvocation(arguments, stdout, stderr)
		}
		registry, err := rulecatalog.NewRegistry()
		if err != nil {
			return report(
				stderr,
				ExitInternalError,
				"glippy check: initialize rule registry: %v\n",
				err,
			)
		}
		return runCombinedCheck(ctx, invocation, stdout, stderr, registry)
	}
	if len(arguments) > 0 && arguments[0] == "lint" {
		invocation, valid := parseLintInvocation(arguments)
		if !valid {
			reporter, requested := requestedDiagnosticReporter(arguments, "lint")
			if reporter == glippyreport.JSON {
				return reportLintJSON(
					stdout,
					stderr,
					"invalid",
					ExitInvalidInvocation,
					false,
					nil,
					errors.New(strings.TrimSpace(lintUsage)),
				)
			}
			if requested && isIntegrationReporter(reporter) {
				return reportIntegrationOutput(
					"lint",
					reporter,
					stdout,
					stderr,
					ExitInvalidInvocation,
					glippyreport.IntegrationInput{
						Errors: integrationError(
							errors.New(strings.TrimSpace(lintUsage)),
						),
					},
				)
			}
			return report(stderr, ExitInvalidInvocation, lintUsage)
		}
		registry, err := rulecatalog.NewRegistry()
		if err != nil {
			return report(
				stderr,
				ExitInternalError,
				"glippy lint: initialize rule registry: %v\n",
				err,
			)
		}
		if invocation.generateBaseline != "" {
			return runLintGenerateBaseline(ctx, invocation, stdout, stderr, registry)
		}
		if invocation.fixEnabled() {
			return runLintFix(ctx, invocation, stdout, stderr, registry)
		}
		return runLintCheck(ctx, invocation, stdout, stderr, registry)
	}
	if len(arguments) > 0 && arguments[0] != "fmt" {
		return report(
			stderr,
			ExitInvalidInvocation,
			"glippy: unknown command %q\n",
			arguments[0],
		)
	}
	invocation, valid := parseFormatInvocation(arguments)
	if !valid {
		if requestsJSONReporter(arguments) {
			return reportFormatJSON(
				stdout,
				stderr,
				invalidFormatInvocationMode(arguments),
				ExitInvalidInvocation,
				0,
				0,
				nil,
				errors.New(strings.TrimSpace(formatUsage)),
			)
		}
		return report(stderr, ExitInvalidInvocation, formatUsage)
	}
	if ctx == nil {
		if invocation.reporter == glippyreport.JSON {
			return reportFormatJSON(
				stdout,
				stderr,
				formatInvocationMode(invocation),
				ExitInternalError,
				0,
				0,
				nil,
				errors.New("context is required"),
			)
		}
		return report(stderr, ExitInternalError, "glippy: context is required\n")
	}
	if err := ctx.Err(); err != nil {
		if invocation.reporter == glippyreport.JSON {
			return reportFormatJSON(
				stdout,
				stderr,
				formatInvocationMode(invocation),
				ExitCanceled,
				0,
				0,
				nil,
				err,
			)
		}
		return report(stderr, ExitCanceled, "glippy: %v\n", err)
	}
	if len(invocation.paths) > 0 {
		if invocation.fragmentKind != 0 || invocation.stdinFilepath != "" {
			return reportInvalidFormatInvocation(invocation, stdout, stderr)
		}
		if invocation.write {
			return runFormatWriteReported(
				ctx,
				invocation,
				stdout,
				stderr,
				replaceFormatSnapshot,
			)
		}
		if invocation.diff {
			if invocation.reporter == glippyreport.JSON {
				return reportInvalidFormatInvocation(invocation, stdout, stderr)
			}
			return runFormatDiff(ctx, invocation, stdout, stderr)
		}
		if invocation.check {
			return runFormatCheck(ctx, invocation, stdout, stderr)
		}
		if len(invocation.paths) != 1 {
			return reportInvalidFormatInvocation(invocation, stdout, stderr)
		}
		if invocation.reporter == glippyreport.JSON {
			return reportInvalidFormatInvocation(invocation, stdout, stderr)
		}
		return runFormatFile(ctx, invocation, stdout, stderr)
	}
	if invocation.check || invocation.diff || invocation.write {
		return reportInvalidFormatInvocation(invocation, stdout, stderr)
	}
	if invocation.reporter == glippyreport.JSON {
		return reportInvalidFormatInvocation(invocation, stdout, stderr)
	}
	formatOptions, exitCode, err := resolveFormatOptions(invocation)
	if err != nil {
		return report(stderr, exitCode, "glippy fmt: %v\n", err)
	}
	if err := ctx.Err(); err != nil {
		return report(stderr, ExitCanceled, "glippy fmt: %v\n", err)
	}
	input, err := source.ReadAll(stdin)
	if err != nil {
		return report(
			stderr,
			exitCodeForError(ExitFilesystemError, err),
			"glippy fmt: read standard input: %v\n",
			err,
		)
	}
	if err := ctx.Err(); err != nil {
		return report(stderr, ExitCanceled, "glippy fmt: %v\n", err)
	}
	sourcePath := invocation.stdinFilepath
	if sourcePath == "" {
		sourcePath = "stdin.go"
	}
	formatted, exitCode, err := formatStandardInput(
		input,
		sourcePath,
		invocation.fragmentKind,
		formatOptions,
	)
	if err != nil {
		return report(stderr, exitCode, "glippy fmt: %v\n", err)
	}
	if err := ctx.Err(); err != nil {
		return report(stderr, ExitCanceled, "glippy fmt: %v\n", err)
	}
	if err := write(stdout, formatted); err != nil {
		return report(
			stderr,
			ExitFilesystemError,
			"glippy fmt: write standard output: %v\n",
			err,
		)
	}
	return ExitSuccess
}

func runCompletion(
	ctx context.Context,
	arguments []string,
	stdout, stderr io.Writer,
	registry *rules.Registry,
) int {
	if len(arguments) != 2 {
		return report(stderr, ExitInvalidInvocation, completionUsage)
	}
	var shell completion.Shell
	switch arguments[1] {
	case string(completion.Bash):
		shell = completion.Bash
	case string(completion.Zsh):
		shell = completion.Zsh
	case string(completion.Fish):
		shell = completion.Fish
	default:
		return report(stderr, ExitInvalidInvocation, completionUsage)
	}
	if ctx == nil {
		return report(stderr, ExitInternalError, "glippy completion: context is required\n")
	}
	if registry == nil {
		return report(
			stderr,
			ExitInternalError,
			"glippy completion: rule registry is required\n",
		)
	}
	if err := ctx.Err(); err != nil {
		return report(stderr, ExitCanceled, "glippy completion: %v\n", err)
	}
	output, err := completion.Render(shell, registry.IDs())
	if err != nil {
		return report(stderr, ExitInternalError, "glippy completion: render: %v\n", err)
	}
	if err := ctx.Err(); err != nil {
		return report(stderr, ExitCanceled, "glippy completion: %v\n", err)
	}
	if err := write(stdout, output); err != nil {
		return report(
			stderr,
			ExitFilesystemError,
			"glippy completion: write standard output: %v\n",
			err,
		)
	}
	return ExitSuccess
}

func runExplain(
	ctx context.Context,
	arguments []string,
	stdout, stderr io.Writer,
	registry *rules.Registry,
) int {
	ruleID, jsonOutput, valid := parseExplainInvocation(arguments)
	if !valid {
		return report(stderr, ExitInvalidInvocation, explainUsage)
	}
	if ctx == nil {
		return report(stderr, ExitInternalError, "glippy explain: context is required\n")
	}
	if registry == nil {
		return report(
			stderr,
			ExitInternalError,
			"glippy explain: rule registry is required\n",
		)
	}
	if err := ctx.Err(); err != nil {
		return report(stderr, ExitCanceled, "glippy explain: %v\n", err)
	}
	var output []byte
	var found bool
	var err error
	if jsonOutput {
		output, found, err = glippyreport.RenderRuleJSON(registry, ruleID)
	} else {
		output, found = glippyreport.RenderRuleText(registry, ruleID)
	}
	if err != nil {
		return report(stderr, ExitInternalError, "glippy explain: render: %v\n", err)
	}
	if !found {
		return report(
			stderr,
			ExitInvalidInvocation,
			"glippy explain: unknown rule %q\n",
			ruleID,
		)
	}
	if err := ctx.Err(); err != nil {
		return report(stderr, ExitCanceled, "glippy explain: %v\n", err)
	}
	if err := write(stdout, output); err != nil {
		return report(
			stderr,
			ExitFilesystemError,
			"glippy explain: write standard output: %v\n",
			err,
		)
	}
	return ExitSuccess
}

func parseExplainInvocation(arguments []string) (string, bool, bool) {
	if len(arguments) < 2 || len(arguments) > 3 || arguments[0] != "explain" {
		return "", false, false
	}
	ruleID := ""
	jsonOutput := false
	for _, argument := range arguments[1:] {
		if argument == "--json" && !jsonOutput {
			jsonOutput = true
			continue
		}
		if strings.HasPrefix(argument, "-") || ruleID != "" {
			return "", false, false
		}
		ruleID = argument
	}
	return ruleID, jsonOutput, ruleID != ""
}

func runRules(
	ctx context.Context,
	arguments []string,
	stdout, stderr io.Writer,
	registry *rules.Registry,
) int {
	options, valid := parseRulesInvocation(arguments)
	if !valid {
		return report(stderr, ExitInvalidInvocation, rulesUsage)
	}
	if ctx == nil {
		return report(stderr, ExitInternalError, "glippy rules: context is required\n")
	}
	if registry == nil {
		return report(
			stderr,
			ExitInternalError,
			"glippy rules: rule registry is required\n",
		)
	}
	if err := ctx.Err(); err != nil {
		return report(stderr, ExitCanceled, "glippy rules: %v\n", err)
	}
	output, err := glippyreport.RenderRuleListText(registry, options)
	if err != nil {
		return report(stderr, ExitInternalError, "glippy rules: render: %v\n", err)
	}
	if err := ctx.Err(); err != nil {
		return report(stderr, ExitCanceled, "glippy rules: %v\n", err)
	}
	if err := write(stdout, output); err != nil {
		return report(
			stderr,
			ExitFilesystemError,
			"glippy rules: write standard output: %v\n",
			err,
		)
	}
	return ExitSuccess
}

func parseRulesInvocation(arguments []string) (glippyreport.RuleListOptions, bool) {
	if len(arguments) == 0 || arguments[0] != "rules" {
		return glippyreport.RuleListOptions{}, false
	}
	var result glippyreport.RuleListOptions
	presetSet := false
	tierSet := false
	for index := 1; index < len(arguments); index++ {
		argument := arguments[index]
		switch {
		case argument == "--fixable" && !result.Fixable:
			result.Fixable = true
		case strings.HasPrefix(argument, "--preset=") && !presetSet:
			preset, valid := parseRulePreset(strings.TrimPrefix(argument, "--preset="))
			if !valid {
				return glippyreport.RuleListOptions{}, false
			}
			result.Preset = &preset
			presetSet = true
		case argument == "--preset" && !presetSet && index + 1 < len(arguments):
			index++
			preset, valid := parseRulePreset(arguments[index])
			if !valid {
				return glippyreport.RuleListOptions{}, false
			}
			result.Preset = &preset
			presetSet = true
		case strings.HasPrefix(argument, "--tier=") && !tierSet:
			requirement, valid := parseRuleTier(strings.TrimPrefix(argument, "--tier="))
			if !valid {
				return glippyreport.RuleListOptions{}, false
			}
			result.Requirement = &requirement
			tierSet = true
		case argument == "--tier" && !tierSet && index + 1 < len(arguments):
			index++
			requirement, valid := parseRuleTier(arguments[index])
			if !valid {
				return glippyreport.RuleListOptions{}, false
			}
			result.Requirement = &requirement
			tierSet = true
		default:
			return glippyreport.RuleListOptions{}, false
		}
	}
	return result, true
}

func parseRulePreset(value string) (rules.Preset, bool) {
	preset := rules.Preset(value)
	switch preset {
	case rules.PresetCorrectness,
		rules.PresetSuspicious,
		rules.PresetPerformance,
		rules.PresetComplexity,
		rules.PresetStyle,
		rules.PresetPedantic,
		rules.PresetNursery,
		rules.PresetRestriction,
		rules.PresetMigration,
		rules.PresetPolicy:
		return preset, true
	default:
		return "", false
	}
}

func parseRuleTier(value string) (rules.Requirement, bool) {
	switch value {
	case "lexical":
		return rules.RequireLexical, true
	case "syntax":
		return rules.RequireSyntax, true
	case "types":
		return rules.RequireTypes, true
	case "cfg":
		return rules.RequireControlFlow, true
	case "ssa":
		return rules.RequireSSA, true
	default:
		return 0, false
	}
}

func runVersion(ctx context.Context, arguments []string, stdout, stderr io.Writer) int {
	if len(arguments) != 1 {
		return report(stderr, ExitInvalidInvocation, versionUsage)
	}
	if ctx == nil {
		return report(stderr, ExitInternalError, "glippy version: context is required\n")
	}
	if err := ctx.Err(); err != nil {
		return report(stderr, ExitCanceled, "glippy version: %v\n", err)
	}
	if err := write(stdout, []byte("glippy " + glippyversion.Current() + "\n")); err != nil {
		return report(
			stderr,
			ExitFilesystemError,
			"glippy version: write standard output: %v\n",
			err,
		)
	}
	return ExitSuccess
}

func reportInvalidFormatInvocation(invocation formatInvocation, stdout, stderr io.Writer) int {
	if invocation.reporter == glippyreport.JSON {
		return reportFormatJSON(
			stdout,
			stderr,
			formatInvocationMode(invocation),
			ExitInvalidInvocation,
			0,
			0,
			nil,
			errors.New(strings.TrimSpace(formatUsage)),
		)
	}
	return report(stderr, ExitInvalidInvocation, formatUsage)
}

func formatInvocationMode(invocation formatInvocation) string {
	switch {
	case invocation.check:
		return "check"
	case invocation.diff:
		return "diff"
	case invocation.write:
		return "write"
	default:
		return "stdout"
	}
}

func requestsJSONReporter(arguments []string) bool {
	if len(arguments) == 0 || arguments[0] != "fmt" {
		return false
	}
	for index, argument := range arguments {
		if argument == "--reporter=json" ||
			(argument == "--reporter" &&
				index + 1 < len(arguments) &&
				arguments[index + 1] == "json") {
			return true
		}
	}
	return false
}

func invalidFormatInvocationMode(arguments []string) string {
	check, diff, write := false, false, false
	for _, argument := range arguments[1:] {
		switch argument {
		case "--check":
			check = true
		case "--write":
			write = true
		case "--diff":
			diff = true
		}
	}
	if boolCount(check, diff, write) != 1 {
		return "invalid"
	}
	if check {
		return "check"
	}
	if diff {
		return "diff"
	}
	return "write"
}

func boolCount(values ...bool) int {
	count := 0
	for _, value := range values {
		if value {
			count++
		}
	}
	return count
}

type formatTask struct {
	file discovery.File
	root string
	options glippyformat.Options
}

type formatTaskError struct {
	exitCode int
	err error
}

func (e *formatTaskError) Error() string {
	return e.err.Error()
}

func (e *formatTaskError) Unwrap() error {
	return e.err
}

func newFormatTaskError(exitCode int, format string, arguments ...any) error {
	return &formatTaskError{exitCode: exitCode, err: fmt.Errorf(format, arguments...)}
}

func reportFormatTaskError(stderr io.Writer, err error) int {
	exitCode := formatTaskErrorExitCode(err)
	return report(stderr, exitCode, "glippy fmt: %v\n", err)
}

func formatTaskErrorExitCode(err error) int {
	exitCode := exitCodeForError(ExitInternalError, err)
	var taskError *formatTaskError
	if exitCode == ExitInternalError && errors.As(err, &taskError) {
		exitCode = taskError.exitCode
	}
	return exitCode
}

func exitCodeForError(fallback int, err error) int {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return ExitCanceled
	}
	if errors.Is(err, source.ErrTooLarge) || errors.Is(err, config.ErrWorkspace) {
		return ExitSourceError
	}
	return fallback
}

func formatWorkerLimit(taskCount int) int {
	return boundedFormatWorkerLimit(runtime.GOMAXPROCS(0), taskCount)
}

func boundedFormatWorkerLimit(resourceLimit, taskCount int) int {
	workers := min(resourceLimit, maximumFormatWorkers, taskCount)
	return max(workers, 1)
}

func mapFormatTasks[T any](
	ctx context.Context,
	tasks []formatTask,
	workerCount int,
	work func(context.Context, formatTask) (T, error),
) ([]T, error) {
	results := make([]T, len(tasks))
	if len(tasks) == 0 {
		return results, ctx.Err()
	}
	workerCount = max(1, min(workerCount, len(tasks)))
	errorsByTask := make([]error, len(tasks))
	jobs := make(chan int)
	var workers sync.WaitGroup
	workers.Add(workerCount)
	for range workerCount {
		go func() {
			defer workers.Done()
			for index := range jobs {
				if err := ctx.Err(); err != nil {
					errorsByTask[index] = err
					continue
				}
				results[index], errorsByTask[index] = work(ctx, tasks[index])
			}
		}()
	}
	dispatchErr := error(nil)
dispatch:
	for index := range tasks {
		select {
		case jobs <- index:
		case <-ctx.Done():
			dispatchErr = ctx.Err()
			break dispatch
		}
	}
	close(jobs)
	workers.Wait()
	if dispatchErr != nil {
		return nil, dispatchErr
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := selectFormatTaskError(errorsByTask); err != nil {
		return nil, err
	}
	return results, nil
}

func selectFormatTaskError(errorsByTask []error) error {
	var selected error
	selectedSeverity := -1
	for _, err := range errorsByTask {
		if err == nil {
			continue
		}
		severity := formatTaskErrorSeverity(err)
		if severity > selectedSeverity {
			selected = err
			selectedSeverity = severity
		}
	}
	return selected
}

func formatTaskErrorSeverity(err error) int {
	var taskError *formatTaskError
	if errors.As(err, &taskError) {
		return taskError.exitCode
	}
	return ExitInternalError
}

type preparedFormatCheck struct {
	path string
	changed bool
}

func runFormatCheck(
	ctx context.Context,
	invocation formatInvocation,
	stdout, stderr io.Writer,
) int {
	tasks, exitCode, err := prepareFormatTasks(ctx, invocation)
	if err != nil {
		if invocation.reporter == glippyreport.JSON {
			return reportFormatJSON(stdout, stderr, "check", exitCode, 0, 0, nil, err)
		}
		return report(stderr, exitCode, "glippy fmt: %v\n", err)
	}
	prepared, err := mapFormatTasks(
		ctx,
		tasks,
		formatWorkerLimit(len(tasks)),
		func(ctx context.Context, task formatTask) (preparedFormatCheck, error) {
			input, err := source.ReadFile(task.file.Path)
			if err != nil {
				return preparedFormatCheck{}, newFormatTaskError(
					exitCodeForError(ExitFilesystemError, err),
					"read %q: %w",
					task.file.Path,
					err,
				)
			}
			if err := ctx.Err(); err != nil {
				return preparedFormatCheck{}, err
			}
			formatted, exitCode, err := formatStandardInput(
				input,
				task.file.Path,
				0,
				task.options,
			)
			if err != nil {
				return preparedFormatCheck{}, &formatTaskError{
					exitCode: exitCode,
					err: err,
				}
			}
			if err := ctx.Err(); err != nil {
				return preparedFormatCheck{}, err
			}
			return preparedFormatCheck{
				path: task.file.Path,
				changed: !bytes.Equal(input, formatted),
			}, nil
		},
	)
	if err != nil {
		if invocation.reporter == glippyreport.JSON {
			exitCode := formatTaskErrorExitCode(err)
			return reportFormatJSON(
				stdout,
				stderr,
				"check",
				exitCode,
				len(tasks),
				0,
				nil,
				err,
			)
		}
		return reportFormatTaskError(stderr, err)
	}
	findings := make([]string, 0)
	files := make([]glippyreport.File, 0, len(prepared))
	for _, item := range prepared {
		if item.changed {
			findings = append(findings, item.path)
			files = append(
				files,
				glippyreport.File{
					Path: item.path,
					Status: glippyreport.FileDifferent,
				},
			)
		} else {
			files = append(
				files,
				glippyreport.File{
					Path: item.path,
					Status: glippyreport.FileUnchanged,
				},
			)
		}
	}
	if err := ctx.Err(); err != nil {
		if invocation.reporter == glippyreport.JSON {
			return reportFormatJSON(
				stdout,
				stderr,
				"check",
				ExitCanceled,
				len(tasks),
				len(findings),
				files,
				err,
			)
		}
		return report(stderr, ExitCanceled, "glippy fmt: %v\n", err)
	}
	if invocation.reporter == glippyreport.JSON {
		exitCode := ExitSuccess
		if len(findings) > 0 {
			exitCode = ExitFindings
		}
		return reportFormatJSON(
			stdout,
			stderr,
			"check",
			exitCode,
			len(tasks),
			len(findings),
			files,
			nil,
		)
	}
	if len(findings) == 0 {
		return ExitSuccess
	}
	if err := ctx.Err(); err != nil {
		return report(stderr, ExitCanceled, "glippy fmt: %v\n", err)
	}
	if err := write(stdout, []byte(strings.Join(findings, "\n") + "\n")); err != nil {
		return report(
			stderr,
			ExitFilesystemError,
			"glippy fmt: write standard output: %v\n",
			err,
		)
	}
	return ExitFindings
}

type preparedFormatDiff struct {
	path string
	input []byte
	formatted []byte
}

func runFormatDiff(ctx context.Context, invocation formatInvocation, stdout, stderr io.Writer) int {
	tasks, exitCode, err := prepareFormatTasks(ctx, invocation)
	if err != nil {
		return report(stderr, exitCode, "glippy fmt: %v\n", err)
	}
	prepared, err := mapFormatTasks(
		ctx,
		tasks,
		formatWorkerLimit(len(tasks)),
		func(ctx context.Context, task formatTask) (preparedFormatDiff, error) {
			input, err := source.ReadFile(task.file.Path)
			if err != nil {
				return preparedFormatDiff{}, newFormatTaskError(
					exitCodeForError(ExitFilesystemError, err),
					"read %q: %w",
					task.file.Path,
					err,
				)
			}
			if err := ctx.Err(); err != nil {
				return preparedFormatDiff{}, err
			}
			formatted, exitCode, err := formatStandardInput(
				input,
				task.file.Path,
				0,
				task.options,
			)
			if err != nil {
				return preparedFormatDiff{}, &formatTaskError{
					exitCode: exitCode,
					err: err,
				}
			}
			return preparedFormatDiff{
				path: task.file.Path,
				input: input,
				formatted: formatted,
			}, nil
		},
	)
	if err != nil {
		return reportFormatTaskError(stderr, err)
	}
	var output strings.Builder
	changed := false
	for _, item := range prepared {
		if err := ctx.Err(); err != nil {
			return report(stderr, ExitCanceled, "glippy fmt: %v\n", err)
		}
		difference := glippydiff.Unified(
			item.path + ".orig",
			item.path,
			item.input,
			item.formatted,
		)
		if difference != "" {
			changed = true
			output.WriteString(difference)
		}
	}
	if err := ctx.Err(); err != nil {
		return report(stderr, ExitCanceled, "glippy fmt: %v\n", err)
	}
	if output.Len() > 0 {
		if err := write(stdout, []byte(output.String())); err != nil {
			return report(
				stderr,
				ExitFilesystemError,
				"glippy fmt: write standard output: %v\n",
				err,
			)
		}
	}
	if changed {
		return ExitFindings
	}
	return ExitSuccess
}

func prepareFormatTasks(
	ctx context.Context,
	invocation formatInvocation,
) ([]formatTask, int, error) {
	selected := make(map[string]discovery.File)
	optionsByConfiguration := make(map[string]glippyformat.Options)
	for _, input := range invocation.paths {
		if err := ctx.Err(); err != nil {
			return nil, ExitCanceled, err
		}
		selection, err := config.Discover(input, invocation.configPath)
		if err != nil {
			return nil, exitCodeForError(ExitFilesystemError, err), err
		}
		if _, err := goversion.Resolve(input, selection.Root); err != nil {
			return nil, sourceVersionErrorExitCode(err), err
		}
		options, exitCode, err := formatOptionsForSelection(selection)
		if err != nil {
			return nil, exitCode, err
		}
		optionsByConfiguration[selection.Path] = options
		files, err := discovery.GoFiles(
			ctx,
			[]string{input},
			discovery.Options{Root: selection.Root},
		)
		if err != nil {
			return nil, exitCodeForError(ExitFilesystemError, err), err
		}
		for _, file := range files {
			current, exists := selected[file.Path]
			if !exists || file.Explicit || !current.Explicit {
				selected[file.Path] = file
			}
		}
	}
	paths := make([]string, 0, len(selected))
	for path := range selected {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	tasks := make([]formatTask, 0, len(paths))
	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return nil, ExitCanceled, err
		}
		selection, err := config.Discover(path, invocation.configPath)
		if err != nil {
			return nil, exitCodeForError(ExitFilesystemError, err), err
		}
		if _, err := goversion.Resolve(path, selection.Root); err != nil {
			return nil, sourceVersionErrorExitCode(err), err
		}
		options, exists := optionsByConfiguration[selection.Path]
		if !exists {
			var exitCode int
			options, exitCode, err = formatOptionsForSelection(selection)
			if err != nil {
				return nil, exitCode, err
			}
			optionsByConfiguration[selection.Path] = options
		}
		tasks = append(
			tasks,
			formatTask{file: selected[path], root: selection.Root, options: options},
		)
	}
	return tasks, ExitSuccess, nil
}

type preparedFormatWrite struct {
	snapshot *filesystem.Snapshot
	path string
	output []byte
	changed bool
}

type formatSnapshotReplacer func(*filesystem.Snapshot, []byte) error

func replaceFormatSnapshot(snapshot *filesystem.Snapshot, output []byte) error {
	return snapshot.Replace(output)
}

func runFormatWrite(
	ctx context.Context,
	invocation formatInvocation,
	stderr io.Writer,
	replace formatSnapshotReplacer,
) int {
	return runFormatWriteReported(ctx, invocation, io.Discard, stderr, replace)
}

func runFormatWriteReported(
	ctx context.Context,
	invocation formatInvocation,
	stdout, stderr io.Writer,
	replace formatSnapshotReplacer,
) int {
	tasks, exitCode, err := prepareFormatTasks(ctx, invocation)
	if err != nil {
		if invocation.reporter == glippyreport.JSON {
			return reportFormatJSON(stdout, stderr, "write", exitCode, 0, 0, nil, err)
		}
		return report(stderr, exitCode, "glippy fmt: %v\n", err)
	}
	prepared, err := mapFormatTasks(
		ctx,
		tasks,
		formatWorkerLimit(len(tasks)),
		func(ctx context.Context, task formatTask) (preparedFormatWrite, error) {
			if task.file.TraversesSymlink {
				return preparedFormatWrite{}, newFormatTaskError(
					ExitFilesystemError,
					"refusing to write symlink %q",
					task.file.Path,
				)
			}
			snapshot, err := filesystem.ReadWithin(task.root, task.file.Path)
			if err != nil {
				return preparedFormatWrite{}, newFormatTaskError(
					ExitFilesystemError,
					"%w",
					err,
				)
			}
			if err := ctx.Err(); err != nil {
				return preparedFormatWrite{}, err
			}
			input := snapshot.Bytes()
			file, err := source.Load(task.file.Path, input)
			if err != nil {
				return preparedFormatWrite{}, &formatTaskError{
					exitCode: ExitSourceError,
					err: err,
				}
			}
			if file.Metadata().Generated {
				return preparedFormatWrite{}, newFormatTaskError(
					ExitFilesystemError,
					"refusing to write generated file %q",
					task.file.Path,
				)
			}
			formatted, err := glippyformat.File(file, task.options)
			if err != nil {
				return preparedFormatWrite{}, &formatTaskError{
					exitCode: ExitInternalError,
					err: err,
				}
			}
			if err := ctx.Err(); err != nil {
				return preparedFormatWrite{}, err
			}
			return preparedFormatWrite{
				snapshot: snapshot,
				path: task.file.Path,
				output: formatted,
				changed: !bytes.Equal(input, formatted),
			}, nil
		},
	)
	if err != nil {
		if invocation.reporter == glippyreport.JSON {
			exitCode := formatTaskErrorExitCode(err)
			return reportFormatJSON(
				stdout,
				stderr,
				"write",
				exitCode,
				len(tasks),
				0,
				nil,
				err,
			)
		}
		return reportFormatTaskError(stderr, err)
	}
	files := make([]glippyreport.File, len(prepared))
	changedCount := 0
	for index, item := range prepared {
		files[index] = glippyreport.File{Path: item.path, Status: glippyreport.FilePending}
		if item.changed {
			changedCount++
		}
	}
	replaced := make([]string, 0, len(prepared))
	for index, item := range prepared {
		if err := ctx.Err(); err != nil {
			if invocation.reporter == glippyreport.JSON {
				return reportFormatJSON(
					stdout,
					stderr,
					"write",
					ExitCanceled,
					len(tasks),
					changedCount,
					files,
					err,
				)
			}
			return reportFormatWriteFailure(stderr, ExitCanceled, err, replaced, "")
		}
		if err := replace(item.snapshot, item.output); err != nil {
			if errors.Is(err, filesystem.ErrStale) {
				files[index].Status = glippyreport.FileConflict
				if invocation.reporter == glippyreport.JSON {
					return reportFormatJSON(
						stdout,
						stderr,
						"write",
						ExitConflict,
						len(tasks),
						changedCount,
						files,
						err,
					)
				}
				return reportFormatWriteFailure(
					stderr,
					ExitConflict,
					err,
					replaced,
					"",
				)
			}
			files[index].Status = glippyreport.FileFailed
			possiblyReplaced := ""
			if item.changed {
				possiblyReplaced = item.path
				files[index].Status = glippyreport.FilePossiblyFormatted
			}
			if invocation.reporter == glippyreport.JSON {
				return reportFormatJSON(
					stdout,
					stderr,
					"write",
					ExitFilesystemError,
					len(tasks),
					changedCount,
					files,
					err,
				)
			}
			return reportFormatWriteFailure(
				stderr,
				ExitFilesystemError,
				err,
				replaced,
				possiblyReplaced,
			)
		}
		if item.changed {
			replaced = append(replaced, item.path)
			files[index].Status = glippyreport.FileFormatted
		} else {
			files[index].Status = glippyreport.FileUnchanged
		}
	}
	if err := ctx.Err(); err != nil {
		if invocation.reporter == glippyreport.JSON {
			return reportFormatJSON(
				stdout,
				stderr,
				"write",
				ExitCanceled,
				len(tasks),
				changedCount,
				files,
				err,
			)
		}
		return reportFormatWriteFailure(stderr, ExitCanceled, err, replaced, "")
	}
	if invocation.reporter == glippyreport.JSON {
		return reportFormatJSON(
			stdout,
			stderr,
			"write",
			ExitSuccess,
			len(tasks),
			changedCount,
			files,
			nil,
		)
	}
	return ExitSuccess
}

func reportFormatWriteFailure(
	stderr io.Writer,
	exitCode int,
	err error,
	replaced []string,
	possiblyReplaced string,
) int {
	if len(replaced) == 0 && possiblyReplaced == "" {
		return report(stderr, exitCode, "glippy fmt: %v\n", err)
	}
	paths := append([]string(nil), replaced...)
	heading := "files replaced before failure"
	if possiblyReplaced != "" {
		paths = append(paths, possiblyReplaced)
		heading = "files replaced or possibly replaced before failure"
	}
	return report(
		stderr,
		exitCode,
		"glippy fmt: %v\nglippy fmt: %s:\n%s\n",
		err,
		heading,
		strings.Join(paths, "\n"),
	)
}

func reportFormatJSON(
	stdout, stderr io.Writer,
	mode string,
	exitCode, selected, changed int,
	files []glippyreport.File,
	err error,
) int {
	errs := []glippyreport.Error{}
	if err != nil {
		errs = append(errs, glippyreport.Error{Message: err.Error()})
	}
	result := glippyreport.NewFormatResult(
		mode,
		exitCategory(exitCode),
		exitCode,
		selected,
		changed,
		err == nil,
		files,
		errs,
	)
	encoded, err := glippyreport.MarshalJSON(result)
	if err != nil {
		return report(
			stderr,
			moreSevereExitCode(exitCode, ExitInternalError),
			"glippy fmt: encode JSON report: %v\n",
			err,
		)
	}
	if err := write(stdout, encoded); err != nil {
		outputExitCode := moreSevereExitCode(exitCode, ExitFilesystemError)
		if mode == "write" {
			completed := make([]string, 0)
			possiblyCompleted := false
			for _, file := range files {
				switch file.Status {
				case glippyreport.FileFormatted:
					completed = append(completed, file.Path)
				case glippyreport.FilePossiblyFormatted:
					completed = append(completed, file.Path)
					possiblyCompleted = true
				}
			}
			if len(completed) > 0 {
				heading := "files replaced before reporting failure"
				if possiblyCompleted {
					heading = "files replaced or possibly replaced before reporting failure"
				}
				return report(
					stderr,
					outputExitCode,
					"glippy fmt: write JSON report: %v\nglippy fmt: %s:\n%s\n",
					err,
					heading,
					strings.Join(completed, "\n"),
				)
			}
		}
		return report(stderr, outputExitCode, "glippy fmt: write JSON report: %v\n", err)
	}
	return exitCode
}

func exitCategory(exitCode int) string {
	switch exitCode {
	case ExitSuccess:
		return "success"
	case ExitFindings:
		return "findings"
	case ExitSourceError:
		return "source_error"
	case ExitInvalidInvocation:
		return "invalid_invocation"
	case ExitConflict:
		return "conflict"
	case ExitFilesystemError:
		return "filesystem_error"
	case ExitCanceled:
		return "canceled"
	default:
		return "internal_error"
	}
}

func moreSevereExitCode(left, right int) int {
	if left == ExitCanceled || right == ExitCanceled {
		return ExitCanceled
	}
	return max(left, right)
}

func runFormatFile(ctx context.Context, invocation formatInvocation, stdout, stderr io.Writer) int {
	if err := ctx.Err(); err != nil {
		return report(stderr, ExitCanceled, "glippy fmt: %v\n", err)
	}
	info, err := os.Lstat(invocation.paths[0])
	if err != nil {
		return report(
			stderr,
			ExitFilesystemError,
			"glippy fmt: inspect %q: %v\n",
			invocation.paths[0],
			err,
		)
	}
	if info.IsDir() {
		return report(stderr, ExitInvalidInvocation, formatUsage)
	}
	selection, err := config.Discover(invocation.paths[0], invocation.configPath)
	if err != nil {
		return report(
			stderr,
			exitCodeForError(ExitFilesystemError, err),
			"glippy fmt: %v\n",
			err,
		)
	}
	if _, err := goversion.Resolve(invocation.paths[0], selection.Root); err != nil {
		return report(stderr, sourceVersionErrorExitCode(err), "glippy fmt: %v\n", err)
	}
	files, err := discovery.GoFiles(
		ctx,
		invocation.paths,
		discovery.Options{Root: selection.Root},
	)
	if err != nil {
		return report(
			stderr,
			exitCodeForError(ExitFilesystemError, err),
			"glippy fmt: %v\n",
			err,
		)
	}
	if len(files) != 1 {
		return report(
			stderr,
			ExitInternalError,
			"glippy fmt: expected one discovered file\n",
		)
	}
	path := files[0].Path
	options, exitCode, err := formatOptionsForSelection(selection)
	if err != nil {
		return report(stderr, exitCode, "glippy fmt: %v\n", err)
	}
	input, err := source.ReadFile(path)
	if err != nil {
		return report(
			stderr,
			exitCodeForError(ExitFilesystemError, err),
			"glippy fmt: read %q: %v\n",
			path,
			err,
		)
	}
	if err := ctx.Err(); err != nil {
		return report(stderr, ExitCanceled, "glippy fmt: %v\n", err)
	}
	formatted, exitCode, err := formatStandardInput(input, path, 0, options)
	if err != nil {
		return report(stderr, exitCode, "glippy fmt: %v\n", err)
	}
	if err := ctx.Err(); err != nil {
		return report(stderr, ExitCanceled, "glippy fmt: %v\n", err)
	}
	if err := write(stdout, formatted); err != nil {
		return report(
			stderr,
			ExitFilesystemError,
			"glippy fmt: write standard output: %v\n",
			err,
		)
	}
	return ExitSuccess
}

func resolveFormatOptions(invocation formatInvocation) (glippyformat.Options, int, error) {
	selection := config.Selection{}
	var err error
	if invocation.stdinFilepath != "" {
		selection, err = config.DiscoverFileContext(
			invocation.stdinFilepath,
			invocation.configPath,
		)
	} else if invocation.configPath != "" {
		selection = config.Selection{Path: invocation.configPath, Explicit: true}
	}
	if err != nil {
		return glippyformat.Options{}, configurationErrorExitCode(err), err
	}
	if invocation.stdinFilepath != "" {
		if _, err := goversion.Resolve(invocation.stdinFilepath, selection.Root);
			err != nil {
			return glippyformat.Options{}, sourceVersionErrorExitCode(err), err
		}
	}
	return formatOptionsForSelection(selection)
}

func sourceVersionErrorExitCode(err error) int {
	if goversion.IsFilesystemError(err) {
		return ExitFilesystemError
	}
	return ExitSourceError
}

func formatOptionsForSelection(selection config.Selection) (glippyformat.Options, int, error) {
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		return glippyformat.Options{}, ExitInternalError, fmt.Errorf(
			"initialize rule registry: %w",
			err,
		)
	}
	loaded, err := config.Load(selection, configParseOptions(registry))
	if err != nil {
		return glippyformat.Options{}, configurationErrorExitCode(err), err
	}
	return glippyformat.Options{
		Width: loaded.Format.LineWidth,
		TabWidth: loaded.Format.TabWidth,
		FitBudget: defaultFormatOptions.FitBudget,
	}, ExitSuccess, nil
}

// configParseOptions validates configuration against the registry: rule IDs,
// rule options, and the [lint.policy] fields every policy rule owns.
func configParseOptions(registry *rules.Registry) config.ParseOptions {
	return config.ParseOptions{
		KnownRules: registry.IDs(),
		RuleOptions: registry.OptionSchemas(),
		ValidatePolicy: analysis.PolicyValidator(registry),
	}
}

func configurationErrorExitCode(err error) int {
	if errors.Is(err, config.ErrWorkspace) {
		return ExitSourceError
	}
	var pathError *os.PathError
	if errors.As(err, &pathError) {
		return ExitFilesystemError
	}
	return ExitInvalidInvocation
}

func formatStandardInput(
	input []byte,
	sourcePath string,
	fragmentKind source.FragmentKind,
	options glippyformat.Options,
) ([]byte, int, error) {
	if fragmentKind != 0 {
		fragment, err := source.LoadFragment(sourcePath, fragmentKind, input)
		if err != nil {
			return nil, ExitSourceError, err
		}
		formatted, err := glippyformat.Fragment(fragment, options)
		if err != nil {
			return nil, ExitInternalError, fmt.Errorf("format %q: %w", sourcePath, err)
		}
		return formatted, ExitSuccess, nil
	}
	file, err := source.Load(sourcePath, input)
	if err != nil {
		return nil, ExitSourceError, err
	}
	formatted, err := glippyformat.File(file, options)
	if err != nil {
		return nil, ExitInternalError, fmt.Errorf("format %q: %w", sourcePath, err)
	}
	return formatted, ExitSuccess, nil
}

func parseFormatInvocation(arguments []string) (formatInvocation, bool) {
	if len(arguments) == 0 || arguments[0] != "fmt" {
		return formatInvocation{}, false
	}
	result := formatInvocation{reporter: glippyreport.Text}
	reporterSet := false
	for index := 1; index < len(arguments); index++ {
		argument := arguments[index]
		switch {
		case strings.HasPrefix(argument, "--reporter=") && !reporterSet:
			reporter, valid := parseReporter(
				strings.TrimPrefix(argument, "--reporter="),
			)
			if !valid {
				return formatInvocation{}, false
			}
			result.reporter = reporter
			reporterSet = true
		case argument == "--reporter" &&
			!reporterSet &&
			index + 1 < len(arguments) &&
			!strings.HasPrefix(arguments[index + 1], "--"):
			index++
			reporter, valid := parseReporter(arguments[index])
			if !valid {
				return formatInvocation{}, false
			}
			result.reporter = reporter
			reporterSet = true
		case strings.HasPrefix(argument, "--fragment=") && result.fragmentKind == 0:
			switch strings.TrimPrefix(argument, "--fragment=") {
			case "declaration":
				result.fragmentKind = source.FragmentDeclaration
			case "statement":
				result.fragmentKind = source.FragmentStatement
			case "expression":
				result.fragmentKind = source.FragmentExpression
			default:
				return formatInvocation{}, false
			}
		case strings.HasPrefix(argument, "--stdin-filepath=") && result.stdinFilepath == "":
			result.stdinFilepath = strings.TrimPrefix(argument, "--stdin-filepath=")
			if result.stdinFilepath == "" {
				return formatInvocation{}, false
			}
		case argument == "--stdin-filepath" &&
			result.stdinFilepath == "" &&
			index + 1 < len(arguments) &&
			!strings.HasPrefix(arguments[index + 1], "--"):
			index++
			result.stdinFilepath = arguments[index]
			if result.stdinFilepath == "" {
				return formatInvocation{}, false
			}
		case strings.HasPrefix(argument, "--config=") && result.configPath == "":
			result.configPath = strings.TrimPrefix(argument, "--config=")
			if result.configPath == "" {
				return formatInvocation{}, false
			}
		case argument == "--check" && !result.check:
			result.check = true
		case argument == "--diff" && !result.diff:
			result.diff = true
		case argument == "--write" && !result.write:
			result.write = true
		case argument == "--config" &&
			result.configPath == "" &&
			index + 1 < len(arguments) &&
			!strings.HasPrefix(arguments[index + 1], "--"):
			index++
			result.configPath = arguments[index]
			if result.configPath == "" {
				return formatInvocation{}, false
			}
		case !strings.HasPrefix(argument, "-"):
			result.paths = append(result.paths, argument)
		default:
			return formatInvocation{}, false
		}
	}
	if boolCount(result.check, result.diff, result.write) > 1 {
		return formatInvocation{}, false
	}
	return result, true
}

func parseReporter(value string) (glippyreport.Format, bool) {
	switch value {
	case "text":
		return glippyreport.Text, true
	case "json":
		return glippyreport.JSON, true
	default:
		return "", false
	}
}

func parseDiagnosticReporter(value string) (glippyreport.Format, bool) {
	if reporter, valid := parseReporter(value); valid {
		return reporter, true
	}
	switch value {
	case string(glippyreport.Short):
		return glippyreport.Short, true
	case string(glippyreport.GitHub):
		return glippyreport.GitHub, true
	case string(glippyreport.SARIF):
		return glippyreport.SARIF, true
	default:
		return "", false
	}
}

func requestedDiagnosticReporter(arguments []string, command string) (glippyreport.Format, bool) {
	if len(arguments) == 0 || arguments[0] != command {
		return "", false
	}
	for index, argument := range arguments {
		var value string
		switch {
		case strings.HasPrefix(argument, "--reporter="):
			value = strings.TrimPrefix(argument, "--reporter=")
		case argument == "--reporter" && index + 1 < len(arguments):
			value = arguments[index + 1]
		default:
			continue
		}
		reporter, valid := parseDiagnosticReporter(value)
		if valid {
			return reporter, true
		}
	}
	return "", false
}

func report(stderr io.Writer, exitCode int, format string, arguments ...any) int {
	if err := write(stderr, []byte(fmt.Sprintf(format, arguments...)));
		err != nil && exitCode < ExitFilesystemError {
		return ExitFilesystemError
	}
	return exitCode
}

func write(destination io.Writer, value []byte) error {
	written, err := destination.Write(value)
	if err != nil {
		return err
	}
	if written != len(value) {
		return io.ErrShortWrite
	}
	return nil
}
