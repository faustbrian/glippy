package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/types"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/baseline"
	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/changed"
	"github.com/faustbrian/glippy/internal/config"
	"github.com/faustbrian/glippy/internal/filesystem"
	"github.com/faustbrian/glippy/internal/gittest"
	fixengine "github.com/faustbrian/glippy/internal/fix"
	glippyreport "github.com/faustbrian/glippy/internal/report"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
	"github.com/faustbrian/glippy/internal/suppressions"
)

type cliSyntaxRule struct {
	metadata rules.Metadata
	optionName string
}

type cliTypesRule struct {
	metadata rules.Metadata
	runs *atomic.Int64
	cancel context.CancelFunc
	run func() error
}

type incompleteMatrixSuppressionRule struct {
	runs atomic.Int64
}

type cliTypesFixRule struct {
	metadata rules.Metadata
	target string
	replacement string
	runs *atomic.Int64
}

type cliPackageStateFixRule struct {
	metadata rules.Metadata
}

type cliPackageEnablingFixRule struct {
	metadata rules.Metadata
}

type cliControlFlowRule struct {
	metadata rules.Metadata
}

type cliSSARule struct {
	metadata rules.Metadata
}

type cliFixRule struct {
	metadata rules.Metadata
	target string
	replacement string
}

type cliPostFixFailureRule struct {
	cliFixRule
}

type cliAlternativeFixRule struct {
	cliFixRule
	secondSafety rules.FixSafety
}

type lintMutationContext struct {
	context.Context
	calls int
	mutateAt int
	mutate func()
}

type lintDiskChangeContext struct {
	context.Context
	cancel context.CancelFunc
	path string
	needle string
}

func (c *lintMutationContext) Err() error {
	c.calls++
	if c.calls == c.mutateAt {
		c.mutate()
	}
	return c.Context.Err()
}

func (c *lintDiskChangeContext) Err() error {
	input, err := os.ReadFile(c.path)
	if err == nil && bytes.Contains(input, []byte(c.needle)) {
		c.cancel()
	}
	return c.Context.Err()
}

func TestRunExposesBuiltInNilnessThroughLintAndExplain(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/nilness\n\ngo 1.26.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "sample.go")
	input := []byte(
		`package sample
func inspect(pointer *int) {
	if pointer == nil {
		_ = *pointer
	}
}
`,
	)
	if err := os.WriteFile(path, input, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(root, ".glippy.toml"),
		[]byte("version = 1\n[lint]\npreset = \"suspicious\"\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := Run(
		[]string{"lint", "--reporter=short", path},
		strings.NewReader(""),
		&stdout,
		&stderr,
	)
	want := path +
		":4:7: warn[nilness]: nil dereference in load\n" +
		"  help: run `glippy explain nilness` for the rule contract and limitations\n" +
		whyNote(t, "nilness") +
		levelLines(
			"nilness",
			"warn",
			"`lint.preset` through group `suspicious`",
			filepath.Join(root, ".glippy.toml"),
		)
	if exitCode != ExitFindings || stdout.String() != want || stderr.Len() != 0 {
		t.Fatalf(
			"Run(lint nilness) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, input) {
		t.Fatalf("Run(lint nilness) mutated source: %q", got)
	}

	stdout.Reset()
	stderr.Reset()
	exitCode = Run([]string{"explain", "nilness"}, strings.NewReader(""), &stdout, &stderr)
	for _, contract := range
		[]string{
			"nilness\n",
			"analysis tier: SSA\n",
			"generated files: excluded\n",
			"type-error packages: excluded\n",
			"fixes:\n  none\n",
		} {
		if !strings.Contains(stdout.String(), contract) {
			t.Fatalf(
				"Run(explain nilness) output does not contain %q:\n%s",
				contract,
				stdout.String(),
			)
		}
	}
	if exitCode != ExitSuccess || stderr.Len() != 0 {
		t.Fatalf("Run(explain nilness) = exit %d, stderr %q", exitCode, stderr.String())
	}
}

func TestRunExposesBuiltInContextKeyThroughLintAndExplain(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/contextkey\n\ngo 1.26.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "sample.go")
	input := []byte(
		`package sample
import "context"
func attach(ctx context.Context) context.Context {
	return context.WithValue(ctx, "request-id", 1)
}
`,
	)
	if err := os.WriteFile(path, input, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(root, ".glippy.toml"),
		[]byte("version = 1\n[lint]\npreset = \"suspicious\"\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := Run(
		[]string{"lint", "--reporter=short", path},
		strings.NewReader(""),
		&stdout,
		&stderr,
	)
	want := path +
		":4:32: warn[context-key]: context.WithValue key has built-in type string and may collide across packages\n" +
		"  help: use a comparable package-specific defined key type\n" +
		whyLines(t, "context-key", false, 0) +
		levelLines(
			"context-key",
			"warn",
			"`lint.preset` through group `suspicious`",
			filepath.Join(root, ".glippy.toml"),
		)
	if exitCode != ExitFindings || stdout.String() != want || stderr.Len() != 0 {
		t.Fatalf(
			"Run(lint context-key) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, input) {
		t.Fatalf("Run(lint context-key) mutated source: %q", got)
	}

	stdout.Reset()
	stderr.Reset()
	exitCode = Run([]string{"explain", "context-key"}, strings.NewReader(""), &stdout, &stderr)
	for _, contract := range
		[]string{
			"context-key\n",
			"analysis tier: types\n",
			"generated files: excluded\n",
			"type-error packages: excluded\n",
			"fixes:\n  none\n",
		} {
		if !strings.Contains(stdout.String(), contract) {
			t.Fatalf(
				"Run(explain context-key) output does not contain %q:\n%s",
				contract,
				stdout.String(),
			)
		}
	}
	if exitCode != ExitSuccess || stderr.Len() != 0 {
		t.Fatalf("Run(explain context-key) = exit %d, stderr %q", exitCode, stderr.String())
	}
}

func TestRunExposesBuiltInErrorsIsArgumentsThroughLintAndExplain(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/errorsisarguments\n\ngo 1.26.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "sample.go")
	input := []byte(
		`package sample

import (
	"errors"
	"io"
)

func match(err error) bool {
	return errors.Is(io.EOF, err)
}
`,
	)
	if err := os.WriteFile(path, input, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(root, ".glippy.toml"),
		[]byte(
			"version = 1\n[lint]\npreset = \"suspicious\"\n[lint.rules]\ncontext-key = \"off\"\ndefer-in-infinite-loop = \"off\"\nnilness = \"off\"\n",
		),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := Run(
		[]string{"lint", "--reporter=short", path},
		strings.NewReader(""),
		&stdout,
		&stderr,
	)
	want := path +
		":9:19: warn[errors-is-arguments]: errors.Is arguments appear to be reversed\n" +
		"  help: pass the error value first and the package sentinel second\n" +
		whyLines(t, "errors-is-arguments", false, 0) +
		levelLines(
			"errors-is-arguments",
			"warn",
			"`lint.preset` through group `suspicious`",
			filepath.Join(root, ".glippy.toml"),
		)
	if exitCode != ExitFindings || stdout.String() != want || stderr.Len() != 0 {
		t.Fatalf(
			"Run(lint errors-is-arguments) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, input) {
		t.Fatalf("Run(lint errors-is-arguments) mutated source: %q", got)
	}

	stdout.Reset()
	stderr.Reset()
	exitCode = Run(
		[]string{"explain", "errors-is-arguments"},
		strings.NewReader(""),
		&stdout,
		&stderr,
	)
	for _, contract := range
		[]string{
			"errors-is-arguments\n",
			"analysis tier: types\n",
			"generated files: excluded\n",
			"type-error packages: excluded\n",
			"fixes:\n  none\n",
		} {
		if !strings.Contains(stdout.String(), contract) {
			t.Fatalf(
				"Run(explain errors-is-arguments) output does not contain %q:\n%s",
				contract,
				stdout.String(),
			)
		}
	}
	if exitCode != ExitSuccess || stderr.Len() != 0 {
		t.Fatalf(
			"Run(explain errors-is-arguments) = exit %d, stderr %q",
			exitCode,
			stderr.String(),
		)
	}
}

func TestRunExposesBuiltInDeferInInfiniteLoopThroughLintAndExplain(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/deferloop\n\ngo 1.26.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "sample.go")
	input := []byte(
		`package sample
func cleanup() {}
func run() {
	for {
		defer cleanup()
	}
}
`,
	)
	if err := os.WriteFile(path, input, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(root, ".glippy.toml"),
		[]byte(
			"version = 1\n[lint]\npreset = \"suspicious\"\n[lint.rules]\nnilness = \"off\"\n",
		),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := Run(
		[]string{"lint", "--reporter=short", path},
		strings.NewReader(""),
		&stdout,
		&stderr,
	)
	want := path +
		":5:3: warn[defer-in-infinite-loop]: defer in this infinite loop cannot reach function exit and will never run\n" +
		"  help: invoke the cleanup explicitly in each iteration or make a function exit reachable\n" +
		whyLines(t, "defer-in-infinite-loop", false, 0) +
		levelLines(
			"defer-in-infinite-loop",
			"warn",
			"`lint.preset` through group `suspicious`",
			filepath.Join(root, ".glippy.toml"),
		)
	if exitCode != ExitFindings || stdout.String() != want || stderr.Len() != 0 {
		t.Fatalf(
			"Run(lint defer-in-infinite-loop) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, input) {
		t.Fatalf("Run(lint defer-in-infinite-loop) mutated source: %q", got)
	}

	stdout.Reset()
	stderr.Reset()
	exitCode = Run(
		[]string{"explain", "defer-in-infinite-loop"},
		strings.NewReader(""),
		&stdout,
		&stderr,
	)
	for _, contract := range
		[]string{
			"defer-in-infinite-loop\n",
			"analysis tier: control flow\n",
			"generated files: excluded\n",
			"type-error packages: excluded\n",
			"fixes:\n  none\n",
		} {
		if !strings.Contains(stdout.String(), contract) {
			t.Fatalf(
				"Run(explain defer-in-infinite-loop) output does not contain %q:\n%s",
				contract,
				stdout.String(),
			)
		}
	}
	if exitCode != ExitSuccess || stderr.Len() != 0 {
		t.Fatalf(
			"Run(explain defer-in-infinite-loop) = exit %d, stderr %q",
			exitCode,
			stderr.String(),
		)
	}
}

func TestRunAppliesConfiguredSuppressionReasonPolicyAcrossSyntaxCommands(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/reasons\n\ngo 1.26.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(root, ".glippy.toml"),
		[]byte("version = 1\n[lint.suppressions]\nrequire-reason = true\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "sample.go")
	input := []byte(
		`//glippy:ignore-file duplicate-condition
package sample

func run(ready bool) {
	if ready {
	} else if ready {
	}
}
`,
	)
	if err := os.WriteFile(path, input, 0o640); err != nil {
		t.Fatal(err)
	}

	for _, arguments := range
		[][]string{{"lint", path}, {"check", path}, {"lint", "--fix", path}} {
		var stdout bytes.Buffer
		var stderr bytes.Buffer
		exitCode := Run(arguments, strings.NewReader(""), &stdout, &stderr)
		if exitCode != ExitFindings ||
			stderr.Len() != 0 ||
			!strings.Contains(
				stdout.String(),
				"suppression[missing-reason]: suppression requires a non-empty reason",
			) {
			t.Fatalf(
				"Run(%q) = exit %d, stdout %q, stderr %q",
				arguments,
				exitCode,
				stdout.String(),
				stderr.String(),
			)
		}
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, input) {
			t.Fatalf("Run(%q) mutated source: %q", arguments, got)
		}
	}
}

func TestRunAppliesConfiguredSuppressionReasonPolicyToPackageAnalysis(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/typedreasons\n\ngo 1.26.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(root, ".glippy.toml"),
		[]byte(
			"version = 1\n[lint]\npreset = \"suspicious\"\n[lint.suppressions]\nrequire-reason = true\nexpiry-cutoff = \"2026-08-11\"\n",
		),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "sample.go")
	input := []byte(
		`//glippy:ignore-file nilness
//glippy:ignore-file nilness -- expires=2026-08-11 temporary compatibility
package sample

func inspect(pointer *int) {
	if pointer == nil {
		_ = *pointer
	}
}
`,
	)
	if err := os.WriteFile(path, input, 0o600); err != nil {
		t.Fatal(err)
	}

	for _, command := range []string{"lint", "check"} {
		var stdout bytes.Buffer
		var stderr bytes.Buffer
		exitCode := Run(
			[]string{command, "--reporter=json", path},
			strings.NewReader(""),
			&stdout,
			&stderr,
		)
		if exitCode != ExitFindings || stderr.Len() != 0 {
			t.Fatalf(
				"Run(%s typed reasons) = exit %d, stdout %q, stderr %q",
				command,
				exitCode,
				stdout.String(),
				stderr.String(),
			)
		}
		if command == "lint" {
			var result glippyreport.LintResult
			if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
				t.Fatalf(
					"decode typed lint JSON: %v; output = %q",
					err,
					stdout.String(),
				)
			}
			if len(result.Diagnostics) != 1 ||
				result.Diagnostics[0].RuleID != "nilness" ||
				len(result.SuppressionProblems) != 2 ||
				string(result.SuppressionProblems[0].Kind) != "missing-reason" ||
				string(result.SuppressionProblems[1].Kind) != "expired" {
				t.Fatalf("Run(typed lint reasons) result = %#v", result)
			}
		} else {
			var result glippyreport.CheckResult
			if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
				t.Fatalf(
					"decode typed check JSON: %v; output = %q",
					err,
					stdout.String(),
				)
			}
			if len(result.Diagnostics) != 1 ||
				result.Diagnostics[0].RuleID != "nilness" ||
				len(result.SuppressionProblems) != 2 ||
				string(result.SuppressionProblems[0].Kind) != "missing-reason" ||
				string(result.SuppressionProblems[1].Kind) != "expired" {
				t.Fatalf("Run(typed check reasons) result = %#v", result)
			}
		}
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, input) {
			t.Fatalf("Run(%s typed reasons) mutated source: %q", command, got)
		}
	}
}

func TestRunAppliesConfiguredSuppressionExpiryCutoff(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/expiry\n\ngo 1.26.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(root, ".glippy.toml"),
		[]byte("version = 1\n[lint.suppressions]\nexpiry-cutoff = \"2026-08-11\"\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "sample.go")
	input := []byte(
		`//glippy:ignore-file duplicate-condition -- expires=2026-08-11 temporary compatibility
package sample

func run(ready bool) {
	if ready {
	} else if ready {
	}
}
`,
	)
	if err := os.WriteFile(path, input, 0o600); err != nil {
		t.Fatal(err)
	}

	for _, arguments := range
		[][]string{{"lint", path}, {"check", path}, {"lint", "--fix", path}} {
		var stdout bytes.Buffer
		var stderr bytes.Buffer
		exitCode := Run(arguments, strings.NewReader(""), &stdout, &stderr)
		if exitCode != ExitFindings ||
			stderr.Len() != 0 ||
			!strings.Contains(
				stdout.String(),
				"suppression[expired]: suppression expired on 2026-08-11",
			) ||
			!strings.Contains(stdout.String(), "duplicate-condition") {
			t.Fatalf(
				"Run(%q expiry) = exit %d, stdout %q, stderr %q",
				arguments,
				exitCode,
				stdout.String(),
				stderr.String(),
			)
		}
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, input) {
			t.Fatalf("Run(%q expiry) mutated source: %q", arguments, got)
		}
	}
}

func (r cliSyntaxRule) Metadata() rules.Metadata {
	return r.metadata
}

func (r cliSyntaxRule) RunSyntax(ctx *rules.Context, node ast.Node) ([]rules.Finding, error) {
	if r.optionName != "" {
		enabled, found := ctx.BooleanOption(r.optionName)
		if !found {
			return nil, errors.New("configured CLI rule did not receive its option")
		}
		if !enabled {
			return nil, nil
		}
	}
	sourceRange, err := ctx.Range(node)
	if err != nil {
		return nil, err
	}
	return []rules.Finding{
		{MessageKey: "call", Message: "call requires review", Range: sourceRange},
	}, nil
}

func TestRunLintCheckAppliesTypedRuleOptionsFromConfiguration(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/configured\n\ngo 1.26.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "configured.go")
	if err := os.WriteFile(path, []byte("package sample\nfunc run(){target()}\n"), 0o600);
		err != nil {
		t.Fatal(err)
	}
	configurationPath := filepath.Join(root, ".glippy.toml")
	if err := os.WriteFile(
		configurationPath,
		[]byte(
			`version = 1

[lint.rule-options."configured-rule"]
enabled = true
`,
		),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	metadata := rules.Metadata{
		ID: "configured-rule",
		Summary: "reports configured calls",
		Documentation: "Reports calls when configured.",
		DefaultSeverity: rules.SeverityWarn,
		Presets: []rules.Preset{rules.PresetCorrectness},
		MinimumGoVersion: "1.22",
		Requirement: rules.RequireSyntax,
		NodeInterests: []rules.NodeKind{rules.NodeCallExpr},
		Categories: []rules.Category{rules.CategoryCorrectness},
		Options: []rules.OptionMetadata{
			{
				Name: "enabled",
				Summary: "enable reporting",
				Kind: rules.OptionBoolean,
				Required: true,
			},
		},
		Examples: []rules.Example{{Incorrect: "target()", Correct: "reviewed()"}},
	}
	registry, err := rules.NewRegistry(cliSyntaxRule{metadata: metadata, optionName: "enabled"})
	if err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := runLintCheck(
		context.Background(),
		lintInvocation{configPath: configurationPath, paths: []string{path}},
		&stdout,
		&stderr,
		registry,
	)
	if exitCode != ExitFindings ||
		stderr.Len() != 0 ||
		!strings.Contains(stdout.String(), "configured-rule") {
		t.Fatalf(
			"runLintCheck() = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	if err := os.WriteFile(configurationPath, []byte("version = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	exitCode = runLintCheck(
		context.Background(),
		lintInvocation{configPath: configurationPath, paths: []string{path}},
		&stdout,
		&stderr,
		registry,
	)
	if exitCode != ExitInvalidInvocation ||
		stdout.Len() != 0 ||
		!strings.Contains(stderr.String(), "missing required option \"enabled\"") {
		t.Fatalf(
			"runLintCheck() missing option = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
}

func (r cliTypesRule) Metadata() rules.Metadata {
	return r.metadata
}

func (r cliTypesRule) RunTypes(ctx *rules.TypesContext, node ast.Node) ([]rules.Finding, error) {
	if r.runs != nil {
		r.runs.Add(1)
	}
	if r.cancel != nil {
		r.cancel()
	}
	if r.run != nil {
		if err := r.run(); err != nil {
			return nil, err
		}
	}
	sourceRange, err := ctx.Range(node)
	if err != nil {
		return nil, err
	}
	return []rules.Finding{
		{
			MessageKey: "typed-call",
			Message: "typed call requires review",
			Range: sourceRange,
		},
	}, nil
}

func (*incompleteMatrixSuppressionRule) Metadata() rules.Metadata {
	return rules.Metadata{
		ID: "matrix-suppression",
		Summary: "exercises incomplete target suppression handling",
		Documentation: "Exercises incomplete target suppression handling.",
		DefaultSeverity: rules.SeverityWarn,
		Presets: []rules.Preset{rules.PresetCorrectness},
		MinimumGoVersion: "1.22",
		Requirement: rules.RequireTypes,
		NodeInterests: []rules.NodeKind{rules.NodeCallExpr},
		Categories: []rules.Category{rules.CategoryCorrectness},
		Examples: []rules.Example{{Incorrect: "target()", Correct: "reviewed()"}},
	}
}

func (r *incompleteMatrixSuppressionRule) RunTypes(
	*rules.TypesContext,
	ast.Node,
) ([]rules.Finding, error) {
	if r.runs.Add(1) == 2 {
		return nil, newPackageAnalysisError(ExitSourceError, "fixture source failure")
	}
	return nil, nil
}

func (r cliTypesFixRule) Metadata() rules.Metadata {
	return r.metadata
}

func (r cliTypesFixRule) RunTypes(ctx *rules.TypesContext, node ast.Node) ([]rules.Finding, error) {
	if r.runs != nil {
		r.runs.Add(1)
	}
	call, ok := node.(*ast.CallExpr)
	if !ok {
		return nil, nil
	}
	identifier, ok := call.Fun.(*ast.Ident)
	if !ok || identifier.Name != r.target {
		return nil, nil
	}
	sourceRange, err := ctx.Range(call)
	if err != nil {
		return nil, err
	}
	fix := r.metadata.Fixes[0]
	return []rules.Finding{
		{
			MessageKey: "typed-target-call",
			Message: "typed target call requires replacement",
			Range: sourceRange,
			Fixes: []rules.Fix{
				{
					Name: fix.Name,
					Safety: fix.Safety,
					Edits: []rules.Edit{
						{Range: sourceRange, NewText: r.replacement + "()"},
					},
				},
			},
		},
	}, nil
}

func (r cliPackageStateFixRule) Metadata() rules.Metadata {
	return r.metadata
}

func (r cliPackageStateFixRule) RunTypes(
	ctx *rules.TypesContext,
	node ast.Node,
) ([]rules.Finding, error) {
	gate, ok := ctx.Package().Scope().Lookup("Gate").(*types.Const)
	if !ok || gate.Val().ExactString() != "true" {
		return nil, nil
	}
	var replacement string
	switch current := node.(type) {
	case *ast.Ident:
		if current.Name != "true" {
			return nil, nil
		}
		replacement = "false"
	case *ast.CallExpr:
		identifier, ok := current.Fun.(*ast.Ident)
		if !ok || identifier.Name != "target" {
			return nil, nil
		}
		replacement = "primary()"
	default:
		return nil, nil
	}
	sourceRange, err := ctx.Range(node)
	if err != nil {
		return nil, err
	}
	fix := r.metadata.Fixes[0]
	return []rules.Finding{
		{
			MessageKey: "package-state",
			Message: "package state permits a rewrite",
			Range: sourceRange,
			Fixes: []rules.Fix{
				{
					Name: fix.Name,
					Safety: fix.Safety,
					Edits: []rules.Edit{
						{Range: sourceRange, NewText: replacement},
					},
				},
			},
		},
	}, nil
}

func (r cliPackageEnablingFixRule) Metadata() rules.Metadata {
	return r.metadata
}

func (r cliPackageEnablingFixRule) RunTypes(
	ctx *rules.TypesContext,
	node ast.Node,
) ([]rules.Finding, error) {
	gate, ok := ctx.Package().Scope().Lookup("Gate").(*types.Const)
	if !ok {
		return nil, nil
	}
	gateEnabled := gate.Val().ExactString() == "true"
	var replacement string
	switch current := node.(type) {
	case *ast.Ident:
		if gateEnabled || current.Name != "false" {
			return nil, nil
		}
		replacement = "true"
	case *ast.CallExpr:
		identifier, ok := current.Fun.(*ast.Ident)
		if !gateEnabled || !ok || identifier.Name != "target" {
			return nil, nil
		}
	default:
		return nil, nil
	}
	sourceRange, err := ctx.Range(node)
	if err != nil {
		return nil, err
	}
	finding := rules.Finding{
		MessageKey: "package-enabled",
		Message: "enabled package state requires review",
		Range: sourceRange,
	}
	if replacement != "" {
		fix := r.metadata.Fixes[0]
		finding.Fixes = []rules.Fix{
			{
				Name: fix.Name,
				Safety: fix.Safety,
				Edits: []rules.Edit{{Range: sourceRange, NewText: replacement}},
			},
		}
	}
	return []rules.Finding{finding}, nil
}

func (r cliControlFlowRule) Metadata() rules.Metadata {
	return r.metadata
}

func (r cliControlFlowRule) RunControlFlow(ctx *rules.ControlFlowContext) ([]rules.Finding, error) {
	sourceRange, err := ctx.Range(ctx.Function())
	if err != nil {
		return nil, err
	}
	return []rules.Finding{
		{
			MessageKey: "cfg-function",
			Message: "function requires control-flow review",
			Range: sourceRange,
		},
	}, nil
}

func (r cliSSARule) Metadata() rules.Metadata {
	return r.metadata
}

func (r cliSSARule) RunSSA(ctx *rules.SSAContext) ([]rules.Finding, error) {
	sourceRange, err := ctx.Range(ctx.Syntax())
	if err != nil {
		return nil, err
	}
	return []rules.Finding{
		{
			MessageKey: "ssa-function",
			Message: "function requires SSA review",
			Range: sourceRange,
		},
	}, nil
}

func (r cliFixRule) Metadata() rules.Metadata {
	return r.metadata
}

func (r cliFixRule) RunSyntax(ctx *rules.Context, node ast.Node) ([]rules.Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok {
		return nil, nil
	}
	identifier, ok := call.Fun.(*ast.Ident)
	if !ok || identifier.Name != r.target {
		return nil, nil
	}
	sourceRange, err := ctx.Range(call)
	if err != nil {
		return nil, err
	}
	fix := r.metadata.Fixes[0]
	return []rules.Finding{
		{
			MessageKey: "target-call",
			Message: "target call requires replacement",
			Range: sourceRange,
			Fixes: []rules.Fix{
				{
					Name: fix.Name,
					Safety: fix.Safety,
					Edits: []rules.Edit{
						{Range: sourceRange, NewText: r.replacement + "()"},
					},
				},
			},
		},
	}, nil
}

func (r cliPostFixFailureRule) RunSyntax(
	ctx *rules.Context,
	node ast.Node,
) ([]rules.Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if ok {
		identifier, isIdentifier := call.Fun.(*ast.Ident)
		if isIdentifier && identifier.Name == r.replacement {
			return nil, errors.New("post-fix analysis failed")
		}
	}
	return r.cliFixRule.RunSyntax(ctx, node)
}

func (r cliAlternativeFixRule) RunSyntax(
	ctx *rules.Context,
	node ast.Node,
) ([]rules.Finding, error) {
	findings, err := r.cliFixRule.RunSyntax(ctx, node)
	if err != nil || len(findings) == 0 {
		return findings, err
	}
	alternative := findings[0].Fixes[0]
	alternative.Name = "alternative"
	alternative.Safety = r.secondSafety
	findings[0].Fixes = append(findings[0].Fixes, alternative)
	return findings, nil
}

func TestRunLintCheckAnalyzesConfiguredSyntaxRulesWithoutMutation(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	path := filepath.Join(root, "source.go")
	input := []byte("package sample\nfunc run(){target()}\n")
	if err := os.WriteFile(path, input, 0o600); err != nil {
		t.Fatal(err)
	}
	configurationPath := filepath.Join(root, ".glippy.toml")
	if err := os.WriteFile(
		configurationPath,
		[]byte("version = 1\n[lint.rules]\ncall-rule = \"error\"\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	registry := newCLISyntaxRegistry(t)
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := runLintCheck(
		context.Background(),
		lintInvocation{
			configPath: configurationPath,
			paths: []string{path},
			reporter: glippyreport.Short,
		},
		&stdout,
		&stderr,
		registry,
	)

	if exitCode != ExitFindings {
		t.Fatalf(
			"runLintCheck() exit = %d, want %d; stderr = %q",
			exitCode,
			ExitFindings,
			stderr.String(),
		)
	}
	want := path +
		":2:12: error[call-rule]: call requires review\n" +
		levelLines(
			"call-rule",
			"error",
			"`[lint.rules]`",
			filepath.Join(root, ".glippy.toml"),
		)
	if stdout.String() != want || stderr.Len() != 0 {
		t.Fatalf(
			"runLintCheck() stdout = %q, stderr = %q",
			stdout.String(),
			stderr.String(),
		)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, input) {
		t.Fatalf("runLintCheck() mutated source: %q", got)
	}
}

func TestRunLintGenerateBaselineWritesVisibleDiagnostics(t *testing.T) {
	t.Parallel()

	invocation, valid := parseLintInvocation(
		[]string{"lint", "--generate-baseline=.glippy-baseline.json", "source.go"},
	)
	if !valid ||
		invocation.generateBaseline != ".glippy-baseline.json" ||
		len(invocation.paths) != 1 {
		t.Fatalf("parseLintInvocation() = %#v, %t", invocation, valid)
	}
	if _, valid := parseLintInvocation(
		[]string{"lint", "--generate-baseline=.glippy-baseline.json", "--fix", "source.go"},
	);
		valid {
		t.Fatal("parseLintInvocation() accepted baseline generation with fixes")
	}
	if _, valid := parseLintInvocation(
		[]string{
			"lint",
			"--generate-baseline=.glippy-baseline.json",
			"--reporter=json",
			"source.go",
		},
	);
		valid {
		t.Fatal("parseLintInvocation() accepted JSON baseline generation")
	}

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/sample\n\ngo 1.25\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "source.go")
	if err := os.WriteFile(path, []byte("package sample\nfunc run(){target()}\n"), 0o600);
		err != nil {
		t.Fatal(err)
	}
	configurationPath := filepath.Join(root, ".glippy.toml")
	if err := os.WriteFile(
		configurationPath,
		[]byte("version = 1\n[lint.rules]\ncall-rule = \"error\"\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	invocation.configPath = configurationPath
	invocation.paths = []string{path}
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := runLintGenerateBaseline(
		context.Background(),
		invocation,
		&stdout,
		&stderr,
		newCLISyntaxRegistry(t),
	)

	baselinePath := filepath.Join(root, ".glippy-baseline.json")
	encoded, err := os.ReadFile(baselinePath)
	if err != nil {
		t.Fatal(err)
	}
	if exitCode != ExitSuccess ||
		stderr.Len() != 0 ||
		!strings.Contains(stdout.String(), "wrote baseline") ||
		!bytes.Contains(encoded, []byte(`"rule_id": "call-rule"`)) ||
		bytes.Contains(encoded, []byte("target()")) {
		t.Fatalf(
			"runLintGenerateBaseline() = exit %d, stdout %q, stderr %q, baseline %q",
			exitCode,
			stdout.String(),
			stderr.String(),
			encoded,
		)
	}
}

func TestRunLintCheckAppliesConfiguredBaselineAndReportsStaleEntries(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/sample\n\ngo 1.25\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "source.go")
	input := []byte("package sample\nfunc run(){target()}\n")
	if err := os.WriteFile(path, input, 0o600); err != nil {
		t.Fatal(err)
	}
	configurationPath := filepath.Join(root, ".glippy.toml")
	if err := os.WriteFile(
		configurationPath,
		[]byte("version = 1\n[lint.rules]\ncall-rule = \"error\"\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	registry := newCLISyntaxRegistry(t)
	invocation := lintInvocation{
		configPath: configurationPath,
		generateBaseline: ".glippy-baseline.json",
		paths: []string{path},
		reporter: glippyreport.Text,
	}
	if exitCode := runLintGenerateBaseline(
		context.Background(),
		invocation,
		io.Discard,
		io.Discard,
		registry,
	);
		exitCode != ExitSuccess {
		t.Fatalf("runLintGenerateBaseline() exit = %d", exitCode)
	}
	if err := os.WriteFile(
		configurationPath,
		[]byte(
			"version = 1\n" +
				"[lint.rules]\ncall-rule = \"error\"\n" +
				"[lint.baseline]\npath = \".glippy-baseline.json\"\nreport-stale = true\n",
		),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	invocation.generateBaseline = ""
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	if exitCode := runLintCheck(context.Background(), invocation, &stdout, &stderr, registry);
		exitCode != ExitSuccess || stdout.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf(
			"runLintCheck(baselined) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	stdout.Reset()
	stderr.Reset()
	if exitCode := runCombinedCheck(
		context.Background(),
		checkInvocation{
			configPath: configurationPath,
			paths: []string{path},
			reporter: glippyreport.Text,
		},
		&stdout,
		&stderr,
		registry,
	);
		exitCode != ExitFindings ||
			strings.Contains(stdout.String(), "call-rule") ||
			!strings.Contains(stdout.String(), "format differs") ||
			stderr.Len() != 0 {
		t.Fatalf(
			"runCombinedCheck(baselined) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}

	if err := os.WriteFile(path, []byte("package sample\nfunc run() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	if exitCode := runLintCheck(context.Background(), invocation, &stdout, &stderr, registry);
		exitCode != ExitFindings ||
			!strings.Contains(stdout.String(), "baseline[stale]") ||
			stderr.Len() != 0 {
		t.Fatalf(
			"runLintCheck(stale baseline) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
}

func TestRunLintFixDoesNotApplyBaselinedFixes(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/sample\n\ngo 1.25\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "source.go")
	input := []byte("package sample\nfunc run(){target()}\n")
	if err := os.WriteFile(path, input, 0o600); err != nil {
		t.Fatal(err)
	}
	configurationPath := filepath.Join(root, ".glippy.toml")
	writeConfig := func(baselined bool) {
		t.Helper()
		contents := "version = 1\n[lint.rules]\nfix-rule = \"error\"\n"
		if baselined {
			contents += "[lint.baseline]\npath = \".glippy-baseline.json\"\n"
		}
		if err := os.WriteFile(configurationPath, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeConfig(false)
	registry := newCLIFixRegistry(t, rules.FixSafe)
	invocation := lintInvocation{
		configPath: configurationPath,
		generateBaseline: ".glippy-baseline.json",
		paths: []string{path},
		reporter: glippyreport.Text,
	}
	if exitCode := runLintGenerateBaseline(
		context.Background(),
		invocation,
		io.Discard,
		io.Discard,
		registry,
	);
		exitCode != ExitSuccess {
		t.Fatalf("runLintGenerateBaseline() exit = %d", exitCode)
	}
	writeConfig(true)
	invocation.generateBaseline = ""
	invocation.fix = true
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	if exitCode := runLintFix(context.Background(), invocation, &stdout, &stderr, registry);
		exitCode != ExitSuccess || stdout.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf(
			"runLintFix() = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, input) {
		t.Fatalf("runLintFix() applied baselined fix: %q", got)
	}
}

func TestRunLintCheckReportsMissingBaselineAsFilesystemFailure(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/sample\n\ngo 1.25\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "source.go")
	if err := os.WriteFile(path, []byte("package sample\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	configurationPath := filepath.Join(root, ".glippy.toml")
	if err := os.WriteFile(
		configurationPath,
		[]byte("version = 1\n" + "[lint.baseline]\npath = \".glippy-baseline.json\"\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := runLintCheck(
		context.Background(),
		lintInvocation{
			configPath: configurationPath,
			paths: []string{path},
			reporter: glippyreport.Text,
		},
		&stdout,
		&stderr,
		newCLISyntaxRegistry(t),
	)
	if exitCode != ExitFilesystemError ||
		stdout.Len() != 0 ||
		!strings.Contains(stderr.String(), "read lint baseline") {
		t.Fatalf(
			"runLintCheck() = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
}

func TestRunLintCheckComposesPresetsAndEscalatesWarnings(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	path := filepath.Join(root, "source.go")
	if err := os.WriteFile(path, []byte("package sample\nfunc run(){target()}\n"), 0o600);
		err != nil {
		t.Fatal(err)
	}
	configurationPath := filepath.Join(root, ".glippy.toml")
	if err := os.WriteFile(
		configurationPath,
		[]byte(
			"version = 1\n[lint]\npresets = [\"style\", \"pedantic\"]\nwarnings-as-errors = true\n",
		),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	style, found := newCLISyntaxRegistry(t).Lookup("call-rule")
	if !found {
		t.Fatal("call-rule is not registered")
	}
	metadata := style.Metadata()
	metadata.Presets = []rules.Preset{rules.PresetStyle}
	registry, err := rules.NewRegistry(cliSyntaxRule{metadata: metadata})
	if err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := runLintCheck(
		context.Background(),
		lintInvocation{configPath: configurationPath, paths: []string{path}},
		&stdout,
		&stderr,
		registry,
	)
	if exitCode != ExitFindings ||
		stderr.Len() != 0 ||
		!strings.Contains(stdout.String(), "error[call-rule]") {
		t.Fatalf(
			"runLintCheck() = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
}

func TestRunLintRejectsUnsupportedSourceVersion(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/project\n\ngo 1.24\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(root, "source.go"),
		[]byte("package project\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := Run([]string{"lint", root}, failingReader{}, &stdout, &stderr)

	if exitCode != ExitSourceError {
		t.Fatalf("Run() exit code = %d, want %d", exitCode, ExitSourceError)
	}
	if stdout.Len() != 0 ||
		!strings.Contains(stderr.String(), "supports Go 1.25 through Go 1.27") {
		t.Fatalf("Run() stdout = %q, stderr = %q", stdout.String(), stderr.String())
	}
}

func TestPrepareLintInputPlansBindsResolvedSourceVersion(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/project\n\ngo 1.25.4\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(root, "source.go"),
		[]byte("package project\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(root, ".glippy.toml"),
		[]byte("version = 1\n[lint]\npreset = \"suspicious\"\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewDefaultRegistry()
	if err != nil {
		t.Fatal(err)
	}

	plans, exitCode, err := prepareLintInputPlans(
		context.Background(),
		lintInvocation{paths: []string{root}},
		registry,
	)
	if err != nil || exitCode != ExitSuccess || len(plans) != 1 {
		t.Fatalf("prepareLintInputPlans() = %#v, exit %d, error %v", plans, exitCode, err)
	}
	if plans[0].options.sourceGoVersion != "go1.25" ||
		plans[0].options.analysis.SourceGoVersion != "go1.25" ||
		plans[0].requirement != rules.RequireSSA {
		t.Fatalf(
			"source versions = %q and %q, requirement = %s; want go1.25 and SSA",
			plans[0].options.sourceGoVersion,
			plans[0].options.analysis.SourceGoVersion,
			plans[0].requirement,
		)
	}
}

func TestRunLintCheckUsesOneConfigurationSnapshotForTierAndExecution(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	path := filepath.Join(root, "source.go")
	if err := os.WriteFile(path, []byte("package sample\nfunc run(){target()}\n"), 0o600);
		err != nil {
		t.Fatal(err)
	}
	configurationPath := filepath.Join(root, ".glippy.toml")
	if err := os.WriteFile(
		configurationPath,
		[]byte("version = 1\n[lint.rules]\ncall-rule = \"error\"\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	ctx := &lintMutationContext{
		Context: context.Background(),
		mutateAt: 3,
		mutate: func() {
			if err := os.WriteFile(
				configurationPath,
				[]byte("version = 1\n[lint.rules]\ncall-rule = \"off\"\n"),
				0o600,
			);
				err != nil {
				t.Error(err)
			}
		},
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := runLintCheck(
		ctx,
		lintInvocation{
			configPath: configurationPath,
			paths: []string{path},
			reporter: glippyreport.Short,
		},
		&stdout,
		&stderr,
		newCLISyntaxRegistry(t),
	)

	want := path +
		":2:12: error[call-rule]: call requires review\n" +
		levelLines(
			"call-rule",
			"error",
			"`[lint.rules]`",
			filepath.Join(root, ".glippy.toml"),
		)
	if exitCode != ExitFindings || stdout.String() != want || stderr.Len() != 0 {
		t.Fatalf(
			"runLintCheck(config snapshot) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
}

func TestRunLintCheckEmitsVersionedJSON(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	path := filepath.Join(root, "source.go")
	if err := os.WriteFile(path, []byte("package sample\nfunc run(){target()}\n"), 0o600);
		err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := runLintCheck(
		context.Background(),
		lintInvocation{paths: []string{path}, reporter: glippyreport.JSON},
		&stdout,
		&stderr,
		newCLISyntaxRegistry(t),
	)
	if exitCode != ExitFindings || stderr.Len() != 0 {
		t.Fatalf("runLintCheck() exit = %d, stderr = %q", exitCode, stderr.String())
	}
	var result glippyreport.LintResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("decode lint JSON: %v; output = %q", err, stdout.String())
	}
	if result.SchemaVersion != 1 ||
		result.Command != "lint" ||
		result.Mode != "check" ||
		result.Outcome.ExitCode != ExitFindings ||
		len(result.Diagnostics) != 1 ||
		result.Diagnostics[0].RuleID != "call-rule" {
		t.Fatalf("lint JSON = %#v", result)
	}
}

func TestRunLintUsesDefaultRegistryForCleanAndSuppressionOutcomes(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeSyntaxOnlyProductConfig(t, root)
	cleanPath := filepath.Join(root, "clean.go")
	if err := os.WriteFile(cleanPath, []byte("package sample\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	if exitCode := Run([]string{"lint", cleanPath}, failingReader{}, &stdout, &stderr);
		exitCode != ExitSuccess || stdout.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf(
			"Run(lint clean) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	stdout.Reset()
	stderr.Reset()
	if exitCode := Run([]string{"lint", "--fix", cleanPath}, failingReader{}, &stdout, &stderr);
		exitCode != ExitSuccess || stdout.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf(
			"Run(lint --fix clean) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}

	suppressedPath := filepath.Join(root, "suppressed.go")
	if err := os.WriteFile(
		suppressedPath,
		[]byte("package sample\n//glippy:ignore unknown-rule\nfunc run(){}\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	exitCode := Run(
		[]string{"lint", "--reporter=short", suppressedPath},
		failingReader{},
		&stdout,
		&stderr,
	)
	if exitCode != ExitFindings ||
		stderr.Len() != 0 ||
		!strings.Contains(stdout.String(), ":2:1: suppression[unknown-rule]:") {
		t.Fatalf(
			"Run(lint suppression) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
}

func TestRunLintReportsLegacyGoxSuppressionMigrationInTextAndJSON(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeSyntaxOnlyProductConfig(t, root)
	path := filepath.Join(root, "legacy.go")
	if err := os.WriteFile(
		path,
		[]byte(
			"package sample\n//gox:ignore duplicate-condition -- migrate alias\nfunc run() {}\n",
		),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	if exitCode := Run([]string{"lint", path}, failingReader{}, &stdout, &stderr);
		exitCode != ExitFindings ||
			stderr.Len() != 0 ||
			!strings.Contains(
				stdout.String(),
				"suppression[legacy-directive]: legacy //gox: suppression; migrate to //glippy:",
			) {
		t.Fatalf(
			"Run(lint legacy text) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}

	stdout.Reset()
	stderr.Reset()
	exitCode := Run(
		[]string{"lint", "--reporter=json", path},
		failingReader{},
		&stdout,
		&stderr,
	)
	if exitCode != ExitFindings || stderr.Len() != 0 {
		t.Fatalf("Run(lint legacy JSON) = exit %d, stderr %q", exitCode, stderr.String())
	}
	var result glippyreport.LintResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("decode legacy JSON: %v; output = %q", err, stdout.String())
	}
	if len(result.SuppressionProblems) != 1 ||
		result.SuppressionProblems[0].Kind != suppressions.ProblemLegacyDirective {
		t.Fatalf("legacy JSON suppression problems = %#v", result.SuppressionProblems)
	}
}

func TestRunLintInvalidJSONInvocationReturnsJSON(t *testing.T) {
	t.Parallel()

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := Run(
		[]string{"lint", "--unsafe-fix", "--reporter=json", "source.go"},
		failingReader{},
		&stdout,
		&stderr,
	)
	if exitCode != ExitInvalidInvocation || stderr.Len() != 0 {
		t.Fatalf("Run(invalid lint JSON) = exit %d, stderr %q", exitCode, stderr.String())
	}
	var result glippyreport.LintResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("decode lint JSON: %v; output = %q", err, stdout.String())
	}
	if result.Command != "lint" ||
		result.Mode != "invalid" ||
		result.Outcome.ExitCode != ExitInvalidInvocation ||
		result.Summary.Complete {
		t.Fatalf("invalid lint JSON = %#v", result)
	}
}

func TestRunLintPackagePatternKeepsSyntaxOnlyRulesOffPackageLoading(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeSyntaxOnlyProductConfig(t, root)
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/project\n\ngo 1.26.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "source.go")
	input := []byte(
		"package project\nimport _ \"example.invalid/missing\"\nfunc run(ready bool) { if ready {} else if ready {} }\n",
	)
	if err := os.WriteFile(path, input, 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := Run(
		[]string{"lint", filepath.Join(root, "...")},
		failingReader{},
		&stdout,
		&stderr,
	)

	if exitCode != ExitFindings ||
		stderr.Len() != 0 ||
		!strings.Contains(stdout.String(), "warn[duplicate-condition]") ||
		strings.Contains(stdout.String(), "package[") {
		t.Fatalf(
			"Run(lint package pattern) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
}

func TestRunLintCheckRoutesTypedPackagePatternsToPackageAnalysis(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/project\n\ngo 1.26.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "source.go")
	input := []byte("package project\nfunc run() { target() }\nfunc target() {}\n")
	if err := os.WriteFile(path, input, 0o600); err != nil {
		t.Fatal(err)
	}
	want := path +
		":2:14: warn[typed-call]: typed call requires review\n" +
		defaultLevelLines("typed-call", "")
	for _, input := range []string{path, root, filepath.Join(root, "...")} {
		var stdout bytes.Buffer
		var stderr bytes.Buffer
		exitCode := runLintCheck(
			context.Background(),
			lintInvocation{paths: []string{input}, reporter: glippyreport.Short},
			&stdout,
			&stderr,
			newCLITypesRegistry(t),
		)
		if exitCode != ExitFindings || stdout.String() != want || stderr.Len() != 0 {
			t.Fatalf(
				"runLintCheck(typed input %q) = exit %d, stdout %q, stderr %q",
				input,
				exitCode,
				stdout.String(),
				stderr.String(),
			)
		}
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, input) {
		t.Fatalf("runLintCheck(typed inputs) mutated source: %q", got)
	}
}

func TestRunLintCheckUsesVendoredDependencyOffline(t *testing.T) {
	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/project\n\n" +
			"go 1.26.0\n\n" +
			"require example.com/dependency v1.0.0\n",
	)
	if err := os.MkdirAll(filepath.Join(root, "vendor", "example.com", "dependency"), 0o700);
		err != nil {
		t.Fatal(err)
	}
	writeChangedCLIFile(
		t,
		filepath.Join(root, "vendor", "modules.txt"),
		"# example.com/dependency v1.0.0\n" +
			"## explicit; go 1.25.0\n" +
			"example.com/dependency\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, "vendor", "example.com", "dependency", "dependency.go"),
		"package dependency\n\nfunc Call() {}\n",
	)
	path := filepath.Join(root, "source.go")
	writeChangedCLIFile(
		t,
		path,
		"package project\n\n" +
			"import \"example.com/dependency\"\n\n" +
			"func run() { dependency.Call() }\n",
	)
	t.Setenv("GOMODCACHE", filepath.Join(t.TempDir(), "modcache"))
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOSUMDB", "off")
	t.Setenv("GOWORK", "off")

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := runLintCheck(
		context.Background(),
		lintInvocation{paths: []string{path}, reporter: glippyreport.Short},
		&stdout,
		&stderr,
		newCLITypesRegistry(t),
	)

	want := path +
		":5:14: warn[typed-call]: typed call requires review\n" +
		defaultLevelLines("typed-call", "")
	if exitCode != ExitFindings || stdout.String() != want || stderr.Len() != 0 {
		t.Fatalf(
			"runLintCheck(vendored dependency) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
}

func TestRunLintCheckUsesWorkspaceVendoredDependencyOffline(t *testing.T) {
	root := t.TempDir()
	module := filepath.Join(root, "module")
	workspace := filepath.Join(root, "go.work")
	writePackageModuleModeFile(t, workspace, "go 1.26.0\n\nuse ./module\n")
	writePackageModuleModeFile(
		t,
		filepath.Join(module, "go.mod"),
		"module example.com/project\n\n" +
			"go 1.26.0\n\n" +
			"require example.com/dependency v1.0.0\n",
	)
	writePackageModuleModeFile(
		t,
		filepath.Join(root, "vendor", "modules.txt"),
		"## workspace\n" +
			"# example.com/dependency v1.0.0\n" +
			"## explicit; go 1.25.0\n" +
			"example.com/dependency\n",
	)
	writePackageModuleModeFile(
		t,
		filepath.Join(root, "vendor", "example.com", "dependency", "dependency.go"),
		"package dependency\n\nfunc Call() {}\n",
	)
	path := filepath.Join(module, "source.go")
	writePackageModuleModeFile(
		t,
		path,
		"package project\n\n" +
			"import \"example.com/dependency\"\n\n" +
			"func run() { dependency.Call() }\n",
	)
	t.Setenv("GOMODCACHE", filepath.Join(t.TempDir(), "modcache"))
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOSUMDB", "off")
	t.Setenv("GOWORK", workspace)

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := runLintCheck(
		context.Background(),
		lintInvocation{paths: []string{path}, reporter: glippyreport.Short},
		&stdout,
		&stderr,
		newCLITypesRegistry(t),
	)

	want := path +
		":5:14: warn[typed-call]: typed call requires review\n" +
		defaultLevelLines("typed-call", "")
	if exitCode != ExitFindings || stdout.String() != want || stderr.Len() != 0 {
		t.Fatalf(
			"runLintCheck(workspace vendor) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
}

func TestRunLintCheckReportsInconsistentVendorManifest(t *testing.T) {
	root := t.TempDir()
	writePackageModuleModeFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/project\n\n" +
			"go 1.26.0\n\n" +
			"require example.com/dependency v1.0.0\n",
	)
	writePackageModuleModeFile(
		t,
		filepath.Join(root, "vendor", "modules.txt"),
		"# example.com/dependency v2.0.0\n" +
			"## explicit; go 1.25.0\n" +
			"example.com/dependency\n",
	)
	writePackageModuleModeFile(
		t,
		filepath.Join(root, "vendor", "example.com", "dependency", "dependency.go"),
		"package dependency\n\nfunc Call() {}\n",
	)
	path := filepath.Join(root, "source.go")
	writePackageModuleModeFile(
		t,
		path,
		"package project\n\n" +
			"import \"example.com/dependency\"\n\n" +
			"func run() { dependency.Call() }\n",
	)
	t.Setenv("GOMODCACHE", filepath.Join(t.TempDir(), "modcache"))
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOSUMDB", "off")
	t.Setenv("GOWORK", "off")
	t.Setenv("GLIPPY_CACHE_DIR", filepath.Join(t.TempDir(), "analysis-cache"))

	// The same source error with the analysis cache off and on.
	for _, cached := range []bool{false, true} {
		if cached {
			writePackageModuleModeFile(
				t,
				filepath.Join(root, ".glippy.toml"),
				"version = 1\n\n[cache]\nenabled = true\n",
			)
		}
		var stdout bytes.Buffer
		var stderr bytes.Buffer
		exitCode := runLintCheck(
			context.Background(),
			lintInvocation{paths: []string{path}, reporter: glippyreport.Short},
			&stdout,
			&stderr,
			newCLITypesRegistry(t),
		)

		if exitCode != ExitSourceError ||
			stdout.Len() != 0 ||
			!strings.Contains(stderr.String(), "inconsistent vendoring") ||
			strings.Contains(stderr.String(), "missing go.sum") ||
			strings.Contains(stderr.String(), "module lookup disabled") {
			t.Fatalf(
				"runLintCheck(inconsistent vendor, cache %t) = exit %d, stdout %q, stderr %q",
				cached,
				exitCode,
				stdout.String(),
				stderr.String(),
			)
		}
	}
}

func TestRunPackageCommandsReuseConfiguredPersistentCache(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/cachedcli\n\ngo 1.26.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "source.go")
	input := []byte("package cachedcli\n\nfunc run() {\n\ttarget()\n}\n\nfunc target() {}\n")
	if err := os.WriteFile(path, input, 0o600); err != nil {
		t.Fatal(err)
	}
	configurationPath := filepath.Join(root, ".glippy.toml")
	if err := os.WriteFile(
		configurationPath,
		[]byte(
			`version = 1

[cache]
enabled = true
max-entries = 64
max-bytes = 1048576
`,
		),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	cacheRoot := filepath.Join(t.TempDir(), "analysis-cache")
	t.Setenv("GLIPPY_CACHE_DIR", cacheRoot)
	runs := new(atomic.Int64)
	registry := newCLITypesRegistryWithRuns(t, runs)

	var lintOutput bytes.Buffer
	var lintError bytes.Buffer
	if exitCode := runLintCheck(
		context.Background(),
		lintInvocation{configPath: configurationPath, paths: []string{path}},
		&lintOutput,
		&lintError,
		registry,
	);
		exitCode != ExitFindings || lintError.Len() != 0 {
		t.Fatalf(
			"runLintCheck(cold cache) = exit %d, stdout %q, stderr %q",
			exitCode,
			lintOutput.String(),
			lintError.String(),
		)
	}
	coldRuns := runs.Load()
	if coldRuns == 0 {
		t.Fatal("cold package command did not execute the typed rule")
	}

	var checkOutput bytes.Buffer
	var checkError bytes.Buffer
	if exitCode := runCombinedCheck(
		context.Background(),
		checkInvocation{configPath: configurationPath, paths: []string{path}},
		&checkOutput,
		&checkError,
		registry,
	);
		exitCode != ExitFindings || checkError.Len() != 0 {
		t.Fatalf(
			"runCombinedCheck(warm cache) = exit %d, stdout %q, stderr %q",
			exitCode,
			checkOutput.String(),
			checkError.String(),
		)
	}
	if runs.Load() != coldRuns {
		t.Fatalf("warm package command reran typed rule %d times", runs.Load() - coldRuns)
	}
	if lintOutput.String() != checkOutput.String() {
		t.Fatalf(
			"cached command outputs differ: lint %q, check %q",
			lintOutput.String(),
			checkOutput.String(),
		)
	}
	if _, err := os.Stat(cacheRoot); err != nil {
		t.Fatalf("inspect CLI-owned cache root: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, input) {
		t.Fatalf("cached package commands mutated source: %q", got)
	}
}

func TestRunPackageCommandsUseOneConfiguredBuildSelection(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/buildselection\n\ngo 1.26.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "selected.go")
	input := []byte(
		`//go:build selected && linux && cgo

package buildselection

func run() {
	target()
}

func target() {}
`,
	)
	if err := os.WriteFile(path, input, 0o600); err != nil {
		t.Fatal(err)
	}
	configurationPath := filepath.Join(root, ".glippy.toml")
	configuration := `version = 1

[analysis]
build-tags = ["selected"]
goos = "linux"
goarch = "amd64"
cgo-enabled = true
`
	if err := os.WriteFile(configurationPath, []byte(configuration), 0o600); err != nil {
		t.Fatal(err)
	}
	cacheRoot := filepath.Join(t.TempDir(), "analysis-cache")
	t.Setenv("GLIPPY_CACHE_DIR", cacheRoot)
	t.Setenv("GOOS", "darwin")
	t.Setenv("GOARCH", "arm64")
	t.Setenv("CGO_ENABLED", "0")
	runs := new(atomic.Int64)
	registry := newCLITypesRegistryWithRuns(t, runs)
	want := path +
		":6:2: warn[typed-call]: typed call requires review\n" +
		defaultLevelLines("typed-call", configurationPath)

	var uncachedOutput bytes.Buffer
	var uncachedError bytes.Buffer
	if exitCode := runLintCheck(
		context.Background(),
		lintInvocation{
			configPath: configurationPath,
			paths: []string{root},
			reporter: glippyreport.Short,
		},
		&uncachedOutput,
		&uncachedError,
		registry,
	);
		exitCode != ExitFindings ||
			uncachedOutput.String() != want ||
			uncachedError.Len() != 0 {
		t.Fatalf(
			"runLintCheck(configured build selection) = exit %d, stdout %q, stderr %q",
			exitCode,
			uncachedOutput.String(),
			uncachedError.String(),
		)
	}

	configuration += `
[cache]
enabled = true
max-entries = 64
max-bytes = 1048576
`
	if err := os.WriteFile(configurationPath, []byte(configuration), 0o600); err != nil {
		t.Fatal(err)
	}
	var coldOutput bytes.Buffer
	var coldError bytes.Buffer
	if exitCode := runLintCheck(
		context.Background(),
		lintInvocation{
			configPath: configurationPath,
			paths: []string{root},
			reporter: glippyreport.Short,
		},
		&coldOutput,
		&coldError,
		registry,
	);
		exitCode != ExitFindings || coldOutput.String() != want || coldError.Len() != 0 {
		t.Fatalf(
			"runLintCheck(cached build selection) = exit %d, stdout %q, stderr %q",
			exitCode,
			coldOutput.String(),
			coldError.String(),
		)
	}
	coldRuns := runs.Load()
	var warmOutput bytes.Buffer
	var warmError bytes.Buffer
	if exitCode := runCombinedCheck(
		context.Background(),
		checkInvocation{
			configPath: configurationPath,
			paths: []string{root},
			reporter: glippyreport.Short,
		},
		&warmOutput,
		&warmError,
		registry,
	);
		exitCode != ExitFindings || warmOutput.String() != want || warmError.Len() != 0 {
		t.Fatalf(
			"runCombinedCheck(cached build selection) = exit %d, stdout %q, stderr %q",
			exitCode,
			warmOutput.String(),
			warmError.String(),
		)
	}
	if runs.Load() != coldRuns {
		t.Fatalf(
			"warm configured build selection reran typed rule %d times",
			runs.Load() - coldRuns,
		)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, input) {
		t.Fatalf("configured package commands mutated source: %q", got)
	}
}

func TestResolvedCacheToolIdentityBindsDevelopmentBinary(t *testing.T) {
	first, err := resolvedCacheToolIdentity("devel", strings.NewReader("first binary"))
	if err != nil {
		t.Fatal(err)
	}
	second, err := resolvedCacheToolIdentity("devel", strings.NewReader("second binary"))
	if err != nil {
		t.Fatal(err)
	}
	if first == second ||
		!strings.HasPrefix(first, "devel-sha256:") ||
		!strings.HasPrefix(second, "devel-sha256:") {
		t.Fatalf("development cache identities = %q and %q", first, second)
	}
	release, err := resolvedCacheToolIdentity("v1.2.3", nil)
	if err != nil || release != "v1.2.3" {
		t.Fatalf("release cache identity = %q, %v", release, err)
	}
}

func TestRunPackageCommandPrunesConfiguredPersistentCache(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/prunedcli\n\ngo 1.26.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "source.go")
	if err := os.WriteFile(
		path,
		[]byte("package prunedcli\n\nfunc run() {\n\ttarget()\n}\n\nfunc target() {}\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	configurationPath := filepath.Join(root, ".glippy.toml")
	if err := os.WriteFile(
		configurationPath,
		[]byte(
			`version = 1

[cache]
enabled = true
max-entries = 1
max-bytes = 0
`,
		),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	cacheRoot := filepath.Join(t.TempDir(), "analysis-cache")
	store, err := cache.Open(cacheRoot)
	if err != nil {
		t.Fatal(err)
	}
	for index := byte(1); index <= 3; index++ {
		key := cache.Key{index}
		if err := store.Put(context.Background(), key, []byte{index}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GLIPPY_CACHE_DIR", cacheRoot)

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	if exitCode := runLintCheck(
		context.Background(),
		lintInvocation{configPath: configurationPath, paths: []string{path}},
		&stdout,
		&stderr,
		newCLITypesRegistry(t),
	);
		exitCode != ExitFindings || stderr.Len() != 0 {
		t.Fatalf(
			"runLintCheck(prune cache) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	store, err = cache.Open(cacheRoot)
	if err != nil {
		t.Fatal(err)
	}
	pruned, pruneErr := store.Prune(context.Background(), cache.PruneOptions{MaxEntries: 100})
	closeErr := store.Close()
	if pruneErr != nil {
		t.Fatal(pruneErr)
	}
	if closeErr != nil {
		t.Fatal(closeErr)
	}
	if pruned.EntriesBefore != 1 || pruned.EntriesRemoved != 0 {
		t.Fatalf("CLI cache prune result = %#v", pruned)
	}
}

func TestRunPackageCommandRemovesStaleCacheTemporaryEntries(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/staletemporary\n\ngo 1.26.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "source.go")
	if err := os.WriteFile(path, []byte("package staletemporary\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	configurationPath := filepath.Join(root, ".glippy.toml")
	if err := os.WriteFile(
		configurationPath,
		[]byte("version = 1\n[cache]\nenabled = true\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	cacheRoot := filepath.Join(t.TempDir(), "analysis-cache")
	key := cache.Key{1}
	temporary := filepath.Join(
		cacheRoot,
		"v1",
		key.String()[:2],
		"." + key.String() + ".0000000000000001.tmp",
	)
	if err := os.MkdirAll(filepath.Dir(temporary), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(temporary, []byte("abandoned"), 0o600); err != nil {
		t.Fatal(err)
	}
	stale := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(temporary, stale, stale); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GLIPPY_CACHE_DIR", cacheRoot)

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	if exitCode := runLintCheck(
		context.Background(),
		lintInvocation{configPath: configurationPath, paths: []string{path}},
		&stdout,
		&stderr,
		newCLITypesRegistry(t),
	);
		exitCode != ExitSuccess || stdout.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf(
			"runLintCheck(stale cache temporary) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	if _, err := os.Lstat(temporary); !os.IsNotExist(err) {
		t.Fatalf("stale cache temporary remains: %v", err)
	}
}

func TestRunPackageCommandSkipsCachePruningAfterCancellation(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/canceledcache\n\ngo 1.26.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "source.go")
	if err := os.WriteFile(
		path,
		[]byte("package canceledcache\n\nfunc run() { target() }\nfunc target() {}\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	configurationPath := filepath.Join(root, ".glippy.toml")
	if err := os.WriteFile(
		configurationPath,
		[]byte(
			`version = 1

[cache]
enabled = true
max-entries = 1
max-bytes = 0
`,
		),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	cacheRoot := filepath.Join(t.TempDir(), "analysis-cache")
	store, err := cache.Open(cacheRoot)
	if err != nil {
		t.Fatal(err)
	}
	for index := byte(1); index <= 3; index++ {
		if err := store.Put(context.Background(), cache.Key{index}, []byte{index});
			err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GLIPPY_CACHE_DIR", cacheRoot)
	ctx, cancel := context.WithCancel(context.Background())
	registry := newCLITypesRegistryWithHooks(t, nil, cancel)

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	if exitCode := runLintCheck(
		ctx,
		lintInvocation{configPath: configurationPath, paths: []string{path}},
		&stdout,
		&stderr,
		registry,
	);
		exitCode != ExitCanceled || stdout.Len() != 0 {
		t.Fatalf(
			"runLintCheck(canceled cache) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	store, err = cache.Open(cacheRoot)
	if err != nil {
		t.Fatal(err)
	}
	pruned, pruneErr := store.Prune(context.Background(), cache.PruneOptions{MaxEntries: 100})
	closeErr := store.Close()
	if pruneErr != nil {
		t.Fatal(pruneErr)
	}
	if closeErr != nil {
		t.Fatal(closeErr)
	}
	if pruned.EntriesBefore != 3 || pruned.EntriesRemoved != 0 {
		t.Fatalf("canceled CLI cache was pruned: %#v", pruned)
	}
}

func TestRunSyntaxCommandsRemainIndependentOfConfiguredPersistentCache(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "source.go")
	input := []byte("package syntaxcache\n\nfunc run() { target() }\n")
	if err := os.WriteFile(path, input, 0o600); err != nil {
		t.Fatal(err)
	}
	configurationPath := filepath.Join(root, ".glippy.toml")
	if err := os.WriteFile(
		configurationPath,
		[]byte(
			`version = 1

[analysis]
build-tags = ["syntax_only"]
goos = "plan9"
goarch = "amd64"
cgo-enabled = false

[cache]
enabled = true
`,
		),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	cacheRoot := filepath.Join(root, ".cache", "analysis")
	t.Setenv("GLIPPY_CACHE_DIR", cacheRoot)
	registry := newCLISyntaxRegistry(t)

	for _, command := range []string{"lint", "check", "fix"} {
		var stdout bytes.Buffer
		var stderr bytes.Buffer
		var exitCode int
		switch command {
		case "lint":
			exitCode = runLintCheck(
				context.Background(),
				lintInvocation{
					configPath: configurationPath,
					paths: []string{path},
				},
				&stdout,
				&stderr,
				registry,
			)
		case "check":
			exitCode = runCombinedCheck(
				context.Background(),
				checkInvocation{
					configPath: configurationPath,
					paths: []string{path},
				},
				&stdout,
				&stderr,
				registry,
			)
		case "fix":
			exitCode = runLintFix(
				context.Background(),
				lintInvocation{
					configPath: configurationPath,
					fix: true,
					paths: []string{path},
				},
				&stdout,
				&stderr,
				registry,
			)
		}
		if exitCode != ExitFindings || stderr.Len() != 0 {
			t.Fatalf(
				"run syntax %s with cache configured = exit %d, stdout %q, stderr %q",
				command,
				exitCode,
				stdout.String(),
				stderr.String(),
			)
		}
	}
	if _, err := os.Lstat(cacheRoot); !os.IsNotExist(err) {
		t.Fatalf("syntax command created cache root: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, input) {
		t.Fatalf("syntax commands with cache configured mutated source: %q", got)
	}
}

func TestRunPackageCommandRefusesCacheInsideProject(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/containedcache\n\ngo 1.26.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "source.go")
	if err := os.WriteFile(path, []byte("package containedcache\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	configurationPath := filepath.Join(root, ".glippy.toml")
	if err := os.WriteFile(
		configurationPath,
		[]byte("version = 1\n[cache]\nenabled = true\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	cacheRoot := filepath.Join(root, ".cache", "analysis")
	t.Setenv("GLIPPY_CACHE_DIR", cacheRoot)

	registry := newCLITypesRegistry(t)
	for _, command := range []string{"lint", "check"} {
		var stdout bytes.Buffer
		var stderr bytes.Buffer
		var exitCode int
		if command == "lint" {
			exitCode = runLintCheck(
				context.Background(),
				lintInvocation{
					configPath: configurationPath,
					paths: []string{path},
				},
				&stdout,
				&stderr,
				registry,
			)
		} else {
			exitCode = runCombinedCheck(
				context.Background(),
				checkInvocation{
					configPath: configurationPath,
					paths: []string{path},
				},
				&stdout,
				&stderr,
				registry,
			)
		}
		if exitCode != ExitInvalidInvocation ||
			stdout.Len() != 0 ||
			!strings.Contains(
				stderr.String(),
				"analysis cache root must remain outside project root",
			) {
			t.Fatalf(
				"run%sCheck(contained cache) = exit %d, stdout %q, stderr %q",
				command,
				exitCode,
				stdout.String(),
				stderr.String(),
			)
		}
	}
	if _, err := os.Lstat(cacheRoot); !os.IsNotExist(err) {
		t.Fatalf("contained cache root was created: %v", err)
	}
}

// TestRunPackageCommandSaysHowToFixAReadOnlyCache covers a cache directory
// that opens but cannot be written, as with a read-only mount: the run fails
// as a filesystem error that says how to move or turn off the cache.
func TestRunPackageCommandSaysHowToFixAReadOnlyCache(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes to read-only directories")
	}
	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/readonlycache\n\ngo 1.26.0\n",
	)
	path := filepath.Join(root, "source.go")
	writeChangedCLIFile(
		t,
		path,
		"package readonlycache\n\nfunc run() { target() }\nfunc target() {}\n",
	)
	cacheRoot := t.TempDir()
	t.Setenv("GLIPPY_CACHE_DIR", cacheRoot)
	registry := newCLITypesRegistry(t)
	run := func() (int, string) {
		t.Helper()
		var stdout bytes.Buffer
		var stderr bytes.Buffer
		exitCode := runLintCheck(
			context.Background(),
			lintInvocation{paths: []string{path}},
			&stdout,
			&stderr,
			registry,
		)
		return exitCode, stderr.String()
	}
	// A first run creates the cache's layout, as an earlier run would have.
	if exitCode, stderr := run(); exitCode == ExitFilesystemError {
		t.Fatalf("writable cache run = exit %d, stderr %q", exitCode, stderr)
	}
	if err := filepath.WalkDir(
		cacheRoot,
		func(entry string, info os.DirEntry, err error) error {
			if err != nil || !info.IsDir() {
				return err
			}
			return os.Chmod(entry, 0o555)
		},
	);
		err != nil {
		t.Fatal(err)
	}
	t.Cleanup(
		func() {
			_ = filepath.WalkDir(
				cacheRoot,
				func(entry string, info os.DirEntry, err error) error {
					if err == nil && info.IsDir() {
						_ = os.Chmod(entry, 0o755)
					}
					return nil
				},
			)
		},
	)
	writeChangedCLIFile(
		t,
		path,
		"package readonlycache\n\nfunc run() { target(); target() }\nfunc target() {}\n",
	)
	exitCode, stderr := run()
	if exitCode != ExitFilesystemError || !strings.Contains(stderr, cacheSettingHint) {
		t.Fatalf(
			"read-only cache run = exit %d, stderr %q, want a filesystem error with the cache hint",
			exitCode,
			stderr,
		)
	}
}

func TestRunPackageCommandReportsCacheOpenFailureAsFilesystemError(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/cacheopenfailure\n\ngo 1.26.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "source.go")
	if err := os.WriteFile(path, []byte("package cacheopenfailure\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	configurationPath := filepath.Join(root, ".glippy.toml")
	if err := os.WriteFile(
		configurationPath,
		[]byte("version = 1\n[cache]\nenabled = true\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	cacheRoot := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(cacheRoot, []byte("occupied"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GLIPPY_CACHE_DIR", cacheRoot)

	registry := newCLITypesRegistry(t)
	for _, command := range []string{"lint", "check"} {
		var stdout bytes.Buffer
		var stderr bytes.Buffer
		var exitCode int
		if command == "lint" {
			exitCode = runLintCheck(
				context.Background(),
				lintInvocation{
					configPath: configurationPath,
					paths: []string{path},
				},
				&stdout,
				&stderr,
				registry,
			)
		} else {
			exitCode = runCombinedCheck(
				context.Background(),
				checkInvocation{
					configPath: configurationPath,
					paths: []string{path},
				},
				&stdout,
				&stderr,
				registry,
			)
		}
		if exitCode != ExitFilesystemError ||
			stdout.Len() != 0 ||
			!strings.Contains(stderr.String(), "open analysis cache") ||
			!strings.Contains(stderr.String(), cacheSettingHint) {
			t.Fatalf(
				"run%sCheck(cache open failure) = exit %d, stdout %q, stderr %q",
				command,
				exitCode,
				stdout.String(),
				stderr.String(),
			)
		}
	}
}

func TestRunLintCheckRoutesControlFlowRulesThroughPackageAnalysis(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/project\n\ngo 1.26.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "source.go")
	input := []byte("package project\nfunc run() {}\n")
	if err := os.WriteFile(path, input, 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := runLintCheck(
		context.Background(),
		lintInvocation{paths: []string{path}, reporter: glippyreport.Short},
		&stdout,
		&stderr,
		newCLIControlFlowRegistry(t),
	)
	want := path +
		":2:1: warn[cfg-function]: function requires control-flow review\n" +
		defaultLevelLines("cfg-function", "")
	if exitCode != ExitFindings || stdout.String() != want || stderr.Len() != 0 {
		t.Fatalf(
			"runLintCheck(CFG) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, input) {
		t.Fatalf("runLintCheck(CFG) mutated source: %q", got)
	}
}

func TestRunLintCheckRoutesSSARulesThroughPackageAnalysis(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/project\n\ngo 1.26.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "source.go")
	input := []byte("package project\nfunc run() {}\n")
	if err := os.WriteFile(path, input, 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := runLintCheck(
		context.Background(),
		lintInvocation{paths: []string{path}, reporter: glippyreport.Short},
		&stdout,
		&stderr,
		newCLISSARegistry(t),
	)
	want := path +
		":2:1: warn[ssa-function]: function requires SSA review\n" +
		defaultLevelLines("ssa-function", "")
	if exitCode != ExitFindings || stdout.String() != want || stderr.Len() != 0 {
		t.Fatalf(
			"runLintCheck(SSA) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, input) {
		t.Fatalf("runLintCheck(SSA) mutated source: %q", got)
	}
}

func TestRunLintCheckReportsTypedPrerequisiteFailuresAsSourceErrors(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/project\n\ngo 1.26.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(root, "source.go"),
		[]byte("package project\nfunc run() { _ = missing; target() }\nfunc target() {}\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	registry := newCLITypesRegistry(t)
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := runLintCheck(
		context.Background(),
		lintInvocation{
			paths: []string{filepath.Join(root, "...")},
			reporter: glippyreport.JSON,
		},
		&stdout,
		&stderr,
		registry,
	)

	if exitCode != ExitSourceError || stderr.Len() != 0 {
		t.Fatalf(
			"runLintCheck(typed error) = exit %d, stderr %q",
			exitCode,
			stderr.String(),
		)
	}
	var result glippyreport.LintResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("decode typed lint JSON: %v; output = %q", err, stdout.String())
	}
	if result.Outcome.ExitCode != ExitSourceError ||
		result.Outcome.Category != "source_error" ||
		!result.Summary.Complete ||
		result.Summary.PackageDiagnostics == 0 ||
		len(result.PackageDiagnostics) == 0 ||
		len(result.Errors) != 0 {
		t.Fatalf("typed source-error JSON = %#v", result)
	}
}

func TestRunLintCheckReportsTypedSourceModelFailuresAsSourceErrors(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/project\n\ngo 1.26.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(root, "source.go"),
		[]byte("package project\nfunc broken( {\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	registry := newCLITypesRegistry(t)
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := runLintCheck(
		context.Background(),
		lintInvocation{
			paths: []string{filepath.Join(root, "...")},
			reporter: glippyreport.JSON,
		},
		&stdout,
		&stderr,
		registry,
	)

	if exitCode != ExitSourceError || stderr.Len() != 0 {
		t.Fatalf(
			"runLintCheck(typed source problem) = exit %d, stderr %q",
			exitCode,
			stderr.String(),
		)
	}
	var result glippyreport.LintResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("decode typed source-problem JSON: %v; output = %q", err, stdout.String())
	}
	if result.Outcome.ExitCode != ExitSourceError ||
		!result.Summary.Complete ||
		result.Summary.SourceProblems == 0 ||
		len(result.SourceProblems) == 0 ||
		result.SourceProblems[0].Path != filepath.Join(root, "source.go") {
		t.Fatalf("typed source-problem JSON = %#v", result)
	}
}

func TestRunLintCheckRejectsHeterogeneousTypedPackageRoots(t *testing.T) {
	t.Parallel()

	paths := make([]string, 0, 2)
	for _, module := range []string{"one", "two"} {
		root := t.TempDir()
		if err := os.WriteFile(
			filepath.Join(root, "go.mod"),
			[]byte("module example.com/" + module + "\n\ngo 1.26.0\n"),
			0o600,
		);
			err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(
			filepath.Join(root, "source.go"),
			[]byte("package " + module + "\n"),
			0o600,
		);
			err != nil {
			t.Fatal(err)
		}
		paths = append(paths, filepath.Join(root, "..."))
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := runLintCheck(
		context.Background(),
		lintInvocation{paths: paths, reporter: glippyreport.Text},
		&stdout,
		&stderr,
		newCLITypesRegistry(t),
	)

	if exitCode != ExitInvalidInvocation ||
		stdout.Len() != 0 ||
		!strings.Contains(stderr.String(), "one project root and configuration") {
		t.Fatalf(
			"runLintCheck(heterogeneous roots) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
}

func TestRunLintFixAppliesFormatsAndReanalyzesOneSafeTypedFix(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/project\n\ngo 1.26.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "source.go")
	input := []byte(
		"package project\nfunc run() { target() }\nfunc target() {}\nfunc primary() {}\n",
	)
	if err := os.WriteFile(path, input, 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := runLintFix(
		context.Background(),
		lintInvocation{
			fix: true,
			paths: []string{filepath.Join(root, "...")},
			reporter: glippyreport.Text,
		},
		&stdout,
		&stderr,
		newCLITypesFixRegistry(t, "primary"),
	)

	if exitCode != ExitSuccess || stdout.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf(
			"runLintFix(typed) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	want := "package project\n\nfunc run() {\n\tprimary()\n}\n\nfunc target() {}\n\nfunc primary() {}\n"
	if got, err := os.ReadFile(path); err != nil || string(got) != want {
		t.Fatalf("runLintFix(typed) source = %q, error = %v", got, err)
	}
}

func TestRunLintFixSkipsUnchangedGeneratedPackageFiles(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/project\n\ngo 1.26.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	generatedPath := filepath.Join(root, "a_generated.go")
	generatedInput := []byte(
		"// Code generated by fixture. DO NOT EDIT.\npackage project\nfunc generated() {}\n",
	)
	if err := os.WriteFile(generatedPath, generatedInput, 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "source.go")
	if err := os.WriteFile(
		path,
		[]byte(
			"package project\nfunc run() { target() }\nfunc target() {}\nfunc primary() {}\n",
		),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := runLintFix(
		context.Background(),
		lintInvocation{
			fix: true,
			paths: []string{filepath.Join(root, "...")},
			reporter: glippyreport.Text,
		},
		&stdout,
		&stderr,
		newCLITypesFixRegistry(t, "primary"),
	)

	if exitCode != ExitSuccess || stdout.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf(
			"runLintFix(typed generated package) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	want := "package project\n\nfunc run() {\n\tprimary()\n}\n\nfunc target() {}\n\nfunc primary() {}\n"
	if got, err := os.ReadFile(path); err != nil || string(got) != want {
		t.Fatalf("runLintFix(typed generated package) source = %q, error = %v", got, err)
	}
	if got, err := os.ReadFile(generatedPath); err != nil || !bytes.Equal(got, generatedInput) {
		t.Fatalf(
			"runLintFix(typed generated package) generated source = %q, error = %v",
			got,
			err,
		)
	}
}

func TestRunLintFixRefusesGeneratedTypedFixTarget(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/project\n\ngo 1.26.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	generatedPath := filepath.Join(root, "a_generated.go")
	generatedInput := []byte(
		"// Code generated by fixture. DO NOT EDIT.\npackage project\nfunc generated() { target() }\n",
	)
	if err := os.WriteFile(generatedPath, generatedInput, 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "source.go")
	input := []byte("package project\nfunc target() {}\nfunc primary() {}\n")
	if err := os.WriteFile(path, input, 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := runLintFix(
		context.Background(),
		lintInvocation{
			fix: true,
			paths: []string{filepath.Join(root, "...")},
			reporter: glippyreport.Text,
		},
		&stdout,
		&stderr,
		newCLITypesGeneratedFixRegistry(t, "primary"),
	)

	if exitCode != ExitFilesystemError ||
		stdout.Len() != 0 ||
		!strings.Contains(stderr.String(), "refusing to fix generated file") {
		t.Fatalf(
			"runLintFix(typed generated target) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	if got, err := os.ReadFile(generatedPath); err != nil || !bytes.Equal(got, generatedInput) {
		t.Fatalf("generated source = %q, error = %v", got, err)
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, input) {
		t.Fatalf("ordinary source = %q, error = %v", got, err)
	}
}

func TestRunLintFixDoesNotReloadUnchangedPackageForEveryFile(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	fixtures := map[string]string{
		"go.mod": "module example.com/project\n\ngo 1.26.0\n",
		"a.go": "package project\nfunc other() {}\n",
		"b.go": "package project\nfunc run() { target() }\nfunc target() {}\nfunc primary() {}\n",
		"c.go": "package project\nfunc c() { other() }\n",
		"d.go": "package project\nfunc d() { other() }\n",
		"e.go": "package project\nfunc e() { other() }\n",
		"z.go": "package project\nfunc z() { other() }\n",
	}
	for name, input := range fixtures {
		if err := os.WriteFile(filepath.Join(root, name), []byte(input), 0o600);
			err != nil {
			t.Fatal(err)
		}
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	runs := new(atomic.Int64)

	exitCode := runLintFix(
		context.Background(),
		lintInvocation{
			fix: true,
			paths: []string{filepath.Join(root, "...")},
			reporter: glippyreport.Text,
		},
		&stdout,
		&stderr,
		newCLITypesFixRegistryWithRuns(t, "primary", runs),
	)

	if exitCode != ExitSuccess || stdout.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf(
			"runLintFix(typed package reload) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	if got := runs.Load(); got > 20 {
		t.Fatalf("typed fix rule callbacks = %d, want at most 20", got)
	}
}

func TestRunLintAnalyzesConfiguredTargetMatrix(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/targets\n\ngo 1.26.0\n",
	)
	linuxPath := filepath.Join(root, "linux.go")
	darwinPath := filepath.Join(root, "darwin.go")
	writeChangedCLIFile(
		t,
		linuxPath,
		"//go:build linux\n\npackage targets\n\nfunc linux() { target() }\nfunc target() {}\n",
	)
	writeChangedCLIFile(
		t,
		darwinPath,
		"//go:build darwin\n\npackage targets\n\nfunc darwin() { target() }\nfunc target() {}\n",
	)
	configurationPath := filepath.Join(root, ".glippy.toml")
	writeChangedCLIFile(
		t,
		configurationPath,
		`version = 1

[[analysis.targets]]
goos = "linux"
goarch = "amd64"

[[analysis.targets]]
goos = "darwin"
goarch = "arm64"
`,
	)
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := runLintCheck(
		context.Background(),
		lintInvocation{
			configPath: configurationPath,
			paths: []string{filepath.Join(root, "...")},
			reporter: glippyreport.Short,
		},
		&stdout,
		&stderr,
		newCLITypesRegistry(t),
	)
	want := darwinPath +
		":5:17: warn[typed-call][darwin/arm64]: typed call requires review\n" +
		defaultLevelLines("typed-call", configurationPath) +
		linuxPath +
		":5:16: warn[typed-call][linux/amd64]: typed call requires review\n"
	if exitCode != ExitFindings || stdout.String() != want || stderr.Len() != 0 {
		t.Fatalf(
			"runLintCheck(target matrix) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	stdout.Reset()
	stderr.Reset()
	exitCode = runLintCheck(
		context.Background(),
		lintInvocation{
			configPath: configurationPath,
			paths: []string{filepath.Join(root, "...")},
			reporter: glippyreport.JSON,
		},
		&stdout,
		&stderr,
		newCLITypesRegistry(t),
	)
	var reported glippyreport.LintResult
	if err := json.Unmarshal(stdout.Bytes(), &reported); err != nil {
		t.Fatalf("decode target matrix JSON: %v; output = %q", err, stdout.String())
	}
	if exitCode != ExitFindings ||
		stderr.Len() != 0 ||
		len(reported.Diagnostics) != 2 ||
		!slices.Equal(reported.Diagnostics[0].Targets, []string{"darwin/arm64"}) ||
		!slices.Equal(reported.Diagnostics[1].Targets, []string{"linux/amd64"}) {
		t.Fatalf(
			"runLintCheck(target matrix JSON) = exit %d, result %#v, stderr %q",
			exitCode,
			reported,
			stderr.String(),
		)
	}
}

func TestRunLintDeduplicatesFindingAcrossConfiguredTargets(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/targets\n\ngo 1.26.0\n",
	)
	path := filepath.Join(root, "common.go")
	writeChangedCLIFile(
		t,
		path,
		"package targets\n\nfunc common() { target() }\nfunc target() {}\n",
	)
	configurationPath := filepath.Join(root, ".glippy.toml")
	writeChangedCLIFile(
		t,
		configurationPath,
		`version = 1

[[analysis.targets]]
goos = "linux"
goarch = "amd64"

[[analysis.targets]]
goos = "darwin"
goarch = "arm64"
`,
	)
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := runLintCheck(
		context.Background(),
		lintInvocation{
			configPath: configurationPath,
			paths: []string{filepath.Join(root, "...")},
			reporter: glippyreport.Short,
		},
		&stdout,
		&stderr,
		newCLITypesRegistry(t),
	)
	want := path +
		":3:17: warn[typed-call][darwin/arm64,linux/amd64]: typed call requires review\n" +
		defaultLevelLines("typed-call", configurationPath)
	if exitCode != ExitFindings || stdout.String() != want || stderr.Len() != 0 {
		t.Fatalf(
			"runLintCheck(shared target finding) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
}

func TestRunLintTargetMatrixUsesOneProjectContractSnapshot(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/contracts\n\ngo 1.26.0\n",
	)
	path := filepath.Join(root, "common.go")
	writeChangedCLIFile(
		t,
		path,
		"package contracts\n\nfunc stop() {}\nfunc run() {\n\tstop()\n\tprintln(\"unreachable\")\n}\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy-contracts.toml"),
		"version = 1\n[[functions]]\nsymbol = \"example.com/contracts.stop\"\nnoreturn = true\n",
	)
	configurationPath := filepath.Join(root, ".glippy.toml")
	writeChangedCLIFile(
		t,
		configurationPath,
		`version = 1
[analysis]
contract-files = [".glippy-contracts.toml"]

[[analysis.targets]]
goos = "linux"
goarch = "amd64"

[[analysis.targets]]
goos = "darwin"
goarch = "arm64"

[lint]
presets = []

[lint.rules]
unreachable-code = "warn"
`,
	)
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := Run(
		[]string{
			"lint",
			"--reporter=short",
			"--config=" + configurationPath,
			root + "/...",
		},
		strings.NewReader(""),
		&stdout,
		&stderr,
	)
	if exitCode != ExitFindings ||
		stderr.Len() != 0 ||
		strings.Count(stdout.String(), "warn[unreachable-code]") != 1 ||
		!strings.Contains(stdout.String(), "[darwin/arm64,linux/amd64]") {
		t.Fatalf(
			"Run(lint target contracts) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
}

func TestRunLintLabelsTargetSpecificPackageDiagnostics(t *testing.T) {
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
		"//go:build linux\n\npackage targets\n\nvar value = missing\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, "darwin.go"),
		"//go:build darwin\n\npackage targets\n\nvar value = 1\n",
	)
	configurationPath := filepath.Join(root, ".glippy.toml")
	writeChangedCLIFile(
		t,
		configurationPath,
		`version = 1

[[analysis.targets]]
goos = "linux"
goarch = "amd64"

[[analysis.targets]]
goos = "darwin"
goarch = "arm64"
`,
	)
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := runLintCheck(
		context.Background(),
		lintInvocation{
			configPath: configurationPath,
			paths: []string{filepath.Join(root, "...")},
			reporter: glippyreport.Short,
		},
		&stdout,
		&stderr,
		newCLITypesRegistry(t),
	)
	if exitCode != ExitSourceError ||
		stderr.Len() != 0 ||
		!strings.Contains(
			stdout.String(),
			"package[type][linux/amd64] example.com/targets: undefined: missing",
		) ||
		strings.Contains(stdout.String(), "package[type][darwin/arm64]") {
		t.Fatalf(
			"runLintCheck(target package diagnostic) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	stdout.Reset()
	stderr.Reset()
	exitCode = runLintCheck(
		context.Background(),
		lintInvocation{
			configPath: configurationPath,
			paths: []string{filepath.Join(root, "...")},
			reporter: glippyreport.JSON,
		},
		&stdout,
		&stderr,
		newCLITypesRegistry(t),
	)
	var reported glippyreport.LintResult
	if err := json.Unmarshal(stdout.Bytes(), &reported); err != nil {
		t.Fatalf(
			"decode target package diagnostic JSON: %v; output = %q",
			err,
			stdout.String(),
		)
	}
	if exitCode != ExitSourceError ||
		stderr.Len() != 0 ||
		len(reported.PackageDiagnostics) != 2 {
		t.Fatalf(
			"runLintCheck(target package diagnostic JSON) = exit %d, result %#v, stderr %q",
			exitCode,
			reported,
			stderr.String(),
		)
	}
	foundType := false
	for _, diagnostic := range reported.PackageDiagnostics {
		if !slices.Equal(diagnostic.Targets, []string{"linux/amd64"}) {
			t.Fatalf(
				"target package diagnostic JSON = %#v",
				reported.PackageDiagnostics,
			)
		}
		foundType = foundType || diagnostic.Kind == "type"
	}
	if !foundType {
		t.Fatalf(
			"target package diagnostic JSON has no type error: %#v",
			reported.PackageDiagnostics,
		)
	}
}

func TestRunLintTargetMatrixGeneratesAndAppliesOnePortableBaselineEntry(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/targetbaseline\n\ngo 1.26.0\n",
	)
	path := filepath.Join(root, "common.go")
	writeChangedCLIFile(
		t,
		path,
		"package targetbaseline\n\nfunc common() { target() }\nfunc target() {}\n",
	)
	configurationPath := filepath.Join(root, ".glippy.toml")
	configuration := `version = 1

[[analysis.targets]]
goos = "linux"
goarch = "amd64"

[[analysis.targets]]
goos = "darwin"
goarch = "arm64"
`
	writeChangedCLIFile(t, configurationPath, configuration)
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := runLintGenerateBaseline(
		context.Background(),
		lintInvocation{
			configPath: configurationPath,
			generateBaseline: "baseline.json",
			paths: []string{filepath.Join(root, "...")},
			reporter: glippyreport.Text,
		},
		&stdout,
		&stderr,
		newCLITypesRegistry(t),
	)
	baselinePath := filepath.Join(root, "baseline.json")
	encoded, err := os.ReadFile(baselinePath)
	if err != nil {
		t.Fatal(err)
	}
	document, err := baseline.Parse(
		baselinePath,
		encoded,
		baseline.ParseOptions{KnownRules: []string{"typed-call"}},
	)
	if err != nil {
		t.Fatal(err)
	}
	if exitCode != ExitSuccess ||
		stderr.Len() != 0 ||
		len(document.Entries) != 1 ||
		document.Entries[0].Count != 1 {
		t.Fatalf(
			"runLintGenerateBaseline(target matrix) = exit %d, stdout %q, stderr %q, baseline %#v",
			exitCode,
			stdout.String(),
			stderr.String(),
			document,
		)
	}
	writeChangedCLIFile(
		t,
		configurationPath,
		configuration + "\n[lint.baseline]\npath = \"baseline.json\"\n",
	)
	stdout.Reset()
	stderr.Reset()
	exitCode = runLintCheck(
		context.Background(),
		lintInvocation{
			configPath: configurationPath,
			paths: []string{filepath.Join(root, "...")},
			reporter: glippyreport.Short,
		},
		&stdout,
		&stderr,
		newCLITypesRegistry(t),
	)
	if exitCode != ExitSuccess || stdout.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf(
			"runLintCheck(target matrix baseline) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
}

func TestRunLintTargetMatrixSeparatesPersistentCacheEntries(t *testing.T) {
	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/targetcache\n\ngo 1.26.0\n",
	)
	path := filepath.Join(root, "common.go")
	writeChangedCLIFile(
		t,
		path,
		"package targetcache\n\nfunc common() { target() }\nfunc target() {}\n",
	)
	configurationPath := filepath.Join(root, ".glippy.toml")
	writeChangedCLIFile(
		t,
		configurationPath,
		`version = 1

[[analysis.targets]]
goos = "linux"
goarch = "amd64"

[[analysis.targets]]
goos = "darwin"
goarch = "arm64"

[cache]
enabled = true
`,
	)
	cacheRoot := filepath.Join(t.TempDir(), "analysis-cache")
	t.Setenv("GLIPPY_CACHE_DIR", cacheRoot)
	invocation := lintInvocation{
		configPath: configurationPath,
		paths: []string{filepath.Join(root, "...")},
		reporter: glippyreport.Short,
		statistics: lintStatisticsJSON,
	}
	for run := 0; run < 2; run++ {
		var stdout bytes.Buffer
		var stderr bytes.Buffer
		exitCode := runLintCheck(
			context.Background(),
			invocation,
			&stdout,
			&stderr,
			newCLITypesRegistry(t),
		)
		var statistics glippyreport.LintStatistics
		if err := json.Unmarshal(stderr.Bytes(), &statistics); err != nil {
			t.Fatalf(
				"decode target cache statistics on run %d: %v; output = %q",
				run,
				err,
				stderr.String(),
			)
		}
		if exitCode != ExitFindings ||
			!strings.Contains(stdout.String(), "[darwin/arm64,linux/amd64]") {
			t.Fatalf(
				"runLintCheck(target cache run %d) = exit %d, stdout %q, stderr %q",
				run,
				exitCode,
				stdout.String(),
				stderr.String(),
			)
		}
		if run == 0 && (statistics.Cache.Misses == 0 || statistics.Cache.Writes == 0) {
			t.Fatalf("cold target cache statistics = %#v", statistics.Cache)
		}
		if run == 1 && statistics.Cache.Hits < 2 {
			t.Fatalf("warm target cache statistics = %#v", statistics.Cache)
		}
	}
}

func TestRunLintTargetMatrixAggregatesStatisticsAndDeduplicatesFindings(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/targetstatistics\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, "common.go"),
		"package targetstatistics\n\nfunc common() { target() }\nfunc target() {}\n",
	)
	configurationPath := filepath.Join(root, ".glippy.toml")
	writeChangedCLIFile(
		t,
		configurationPath,
		`version = 1

[[analysis.targets]]
goos = "linux"
goarch = "amd64"

[[analysis.targets]]
goos = "darwin"
goarch = "arm64"

# The statistics below count an uncached load.
[cache]
enabled = false
`,
	)
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := runLintCheck(
		context.Background(),
		lintInvocation{
			configPath: configurationPath,
			paths: []string{filepath.Join(root, "...")},
			reporter: glippyreport.Short,
			statistics: lintStatisticsJSON,
		},
		&stdout,
		&stderr,
		newCLITypesRegistry(t),
	)
	var statistics glippyreport.LintStatistics
	if err := json.Unmarshal(stderr.Bytes(), &statistics); err != nil {
		t.Fatalf("decode target statistics: %v; output = %q", err, stderr.String())
	}
	if exitCode != ExitFindings ||
		len(statistics.Phases) != 2 ||
		statistics.Phases[0].Name != "package-loading" ||
		statistics.Phases[0].Metric.Calls != 2 ||
		len(statistics.Rules) != 1 ||
		statistics.Rules[0].ID != "typed-call" ||
		statistics.Rules[0].Calls != 2 ||
		statistics.Rules[0].Diagnostics != 1 ||
		statistics.Rules[0].Findings != 1 {
		t.Fatalf(
			"runLintCheck(target statistics) = exit %d, stdout %q, statistics %#v",
			exitCode,
			stdout.String(),
			statistics,
		)
	}
}

func TestRunCombinedCheckUsesConfiguredTargetMatrixWithoutMutation(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/targets\n\ngo 1.26.0\n",
	)
	linuxPath := filepath.Join(root, "linux.go")
	darwinPath := filepath.Join(root, "darwin.go")
	linuxInput := []byte(
		"//go:build linux\n\npackage targets\n\nfunc linux() {\n\ttarget()\n}\n\nfunc target() {}\n",
	)
	darwinInput := []byte(
		"//go:build darwin\n\npackage targets\n\nfunc darwin() {\n\ttarget()\n}\n\nfunc target() {}\n",
	)
	writeChangedCLIFile(t, linuxPath, string(linuxInput))
	writeChangedCLIFile(t, darwinPath, string(darwinInput))
	configurationPath := filepath.Join(root, ".glippy.toml")
	writeChangedCLIFile(
		t,
		configurationPath,
		`version = 1

[[analysis.targets]]
goos = "linux"
goarch = "amd64"

[[analysis.targets]]
goos = "darwin"
goarch = "arm64"
`,
	)
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := runCombinedCheck(
		context.Background(),
		checkInvocation{
			configPath: configurationPath,
			paths: []string{filepath.Join(root, "...")},
			reporter: glippyreport.Short,
		},
		&stdout,
		&stderr,
		newCLITypesRegistry(t),
	)
	if exitCode != ExitFindings ||
		stderr.Len() != 0 ||
		!strings.Contains(stdout.String(), "warn[typed-call][darwin/arm64]") ||
		!strings.Contains(stdout.String(), "warn[typed-call][linux/amd64]") ||
		strings.Contains(stdout.String(), "format differs") {
		t.Fatalf(
			"runCombinedCheck(target matrix) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	for path, want := range map[string][]byte{linuxPath: linuxInput, darwinPath: darwinInput} {
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("runCombinedCheck(target matrix) changed %q", path)
		}
	}
}

func TestMergeTargetPackageResultsRetainsCompletedTargetOnMergeFailure(t *testing.T) {
	t.Parallel()

	left := analysis.PackageResult{
		Files: []analysis.Result{
			{
				Path: "/project/first.go",
				Digest: source.Digest{1},
				Targets: []string{"linux/amd64"},
			},
			{Path: "/project/second.go", Digest: source.Digest{2}},
		},
		Requirement: rules.RequireTypes,
	}
	right := analysis.PackageResult{
		Files: []analysis.Result{
			{
				Path: "/project/first.go",
				Digest: source.Digest{1},
				Targets: []string{"darwin/arm64"},
			},
			{Path: "/project/second.go", Digest: source.Digest{3}},
		},
		Requirement: rules.RequireTypes,
	}
	want := left
	want.Files = slices.Clone(left.Files)
	merged, err := mergeTargetPackageResults(left, right)
	if err == nil {
		t.Fatal("mergeTargetPackageResults() accepted incompatible source versions")
	}
	if !reflect.DeepEqual(merged, want) {
		t.Fatalf("mergeTargetPackageResults() partial result = %#v, want %#v", merged, want)
	}
}

func TestMergeErroredTargetPackageResultRetainsCurrentPartial(t *testing.T) {
	t.Parallel()

	current := analysis.PackageResult{
		Files: []analysis.Result{
			{
				Path: "/project/source.go",
				Digest: source.Digest{1},
				Diagnostics: []rules.Diagnostic{
					{RuleID: "typed-call", MessageKey: "call"},
				},
			},
		},
	}
	result, err := mergeLintTargetResult(
		analysis.PackageResult{},
		current,
		"linux/amd64",
		errors.New("cache close failed"),
	)
	if err == nil || !strings.Contains(err.Error(), "cache close failed") {
		t.Fatalf("mergeLintTargetResult() error = %v", err)
	}
	if len(result.Files) != 1 ||
		!slices.Equal(result.Files[0].Targets, []string{"linux/amd64"}) ||
		len(result.Files[0].Diagnostics) != 1 ||
		!slices.Equal(result.Files[0].Diagnostics[0].Targets, []string{"linux/amd64"}) {
		t.Fatalf("mergeLintTargetResult() = %#v", result)
	}
}

func TestMergeErroredTargetPackageResultKeepsMostSevereClassification(t *testing.T) {
	t.Parallel()

	left := analysis.PackageResult{
		Files: []analysis.Result{{Path: "/project/source.go", Digest: source.Digest{1}}},
	}
	right := analysis.PackageResult{
		Files: []analysis.Result{{Path: "/project/source.go", Digest: source.Digest{2}}},
	}
	_, err := mergeLintTargetResult(
		left,
		right,
		"linux/amd64",
		newPackageAnalysisError(ExitSourceError, "source failed"),
	)
	if err == nil {
		t.Fatal("mergeLintTargetResult() accepted incompatible source versions")
	}
	if exitCode := packageAnalysisErrorExitCode(err); exitCode != ExitInternalError {
		t.Fatalf(
			"joined target error exit = %d, want %d; error = %v",
			exitCode,
			ExitInternalError,
			err,
		)
	}
}

func TestPackageAnalysisErrorExitCodePreservesSingleClassification(t *testing.T) {
	t.Parallel()

	for _, test := range
		[]struct {
			name string
			err error
			want int
		}{
			{
				name: "classified source",
				err: newPackageAnalysisError(ExitSourceError, "source failed"),
				want: ExitSourceError,
			},
			{
				name: "source limit",
				err: fmt.Errorf("load source: %w", source.ErrTooLarge),
				want: ExitSourceError,
			},
			{
				name: "filesystem",
				err: &os.PathError{
					Op: "read",
					Path: "/project/source.go",
					Err: os.ErrNotExist,
				},
				want: ExitFilesystemError,
			},
			{
				name: "internal",
				err: errors.New("invariant failed"),
				want: ExitInternalError,
			},
		} {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()
				if got := packageAnalysisErrorExitCode(test.err); got != test.want {
					t.Fatalf(
						"package analysis exit = %d, want %d",
						got,
						test.want,
					)
				}
			},
		)
	}
}

func TestFilterChangedPackageResultIsAtomicOnInvalidSource(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/atomicfilter\n\ngo 1.26.0\n",
	)
	path := filepath.Join(root, "source.go")
	writeChangedCLIFile(
		t,
		path,
		"package atomicfilter\n\nfunc target() {}\nfunc run() { target() }\n",
	)
	gittest.Run(t, root, "init", "-b", "main")
	gittest.Run(t, root, "add", "go.mod", "source.go")
	gittest.Run(t, root, "commit", "-m", "baseline")

	result, err := analysis.RunPackages(
		context.Background(),
		newCLITypesRegistry(t),
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{"typed-call": rules.SeverityWarn},
			SourceGoVersion: "go1.26",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 1 {
		t.Fatalf("fixture package result = %#v", result)
	}
	result.Files = append(
		result.Files,
		analysis.Result{
			Path: filepath.Join(root, "missing.go"),
			Digest: source.Digest{9},
			Diagnostics: []rules.Diagnostic{
				{RuleID: "typed-call", MessageKey: "missing"},
			},
		},
	)
	want := slices.Clone(result.Files)
	want[0].Diagnostics = slices.Clone(result.Files[0].Diagnostics)
	want[0].PreexistingDiagnostics = slices.Clone(result.Files[0].PreexistingDiagnostics)

	scope, err := changed.Resolve(context.Background(), root, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if err := filterChangedPackageResult(scope, &result); err == nil {
		t.Fatal("filterChangedPackageResult() accepted a missing source")
	}
	if !reflect.DeepEqual(result.Files, want) {
		t.Fatalf(
			"failed changed-code filter mutated result = %#v, want %#v",
			result.Files,
			want,
		)
	}
}

func TestCombinedPackageCheckJSONRetainsAnalyzedFilesWhenFormattingStops(t *testing.T) {
	t.Parallel()

	first, err := source.Load("/project/first.go", []byte("package sample\n"))
	if err != nil {
		t.Fatal(err)
	}
	second, err := source.Load("/project/second.go", []byte("package sample\n"))
	if err != nil {
		t.Fatal(err)
	}
	result := analysis.PackageResult{
		Files: []analysis.Result{
			{Path: first.Path(), Digest: first.Digest()},
			{Path: second.Path(), Digest: second.Digest()},
		},
	}
	for _, test := range
		[]struct {
			name string
			executions []checkExecution
			want []glippyreport.CheckFormatStatus
		}{
			{
				name: "before formatting",
				executions: []checkExecution{},
				want: []glippyreport.CheckFormatStatus{
					glippyreport.CheckFormatPending,
					glippyreport.CheckFormatPending,
				},
			},
			{
				name: "after one file",
				executions: []checkExecution{
					{file: first, analysis: result.Files[0]},
				},
				want: []glippyreport.CheckFormatStatus{
					glippyreport.CheckFormatUnchanged,
					glippyreport.CheckFormatPending,
				},
			},
		} {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()
				var stdout bytes.Buffer
				var stderr bytes.Buffer
				exitCode := reportCombinedPackageCheck(
					checkInvocation{reporter: glippyreport.JSON},
					nil,
					&stdout,
					&stderr,
					ExitCanceled,
					false,
					result,
					test.executions,
					context.Canceled,
				)
				var reported glippyreport.CheckResult
				if err := json.Unmarshal(stdout.Bytes(), &reported); err != nil {
					t.Fatalf(
						"decode incomplete check JSON: %v; output = %q",
						err,
						stdout.String(),
					)
				}
				if exitCode != ExitCanceled ||
					stderr.Len() != 0 ||
					reported.Summary.Complete ||
					len(reported.Files) != 2 ||
					reported.Files[0].FormatStatus != test.want[0] ||
					reported.Files[1].FormatStatus != test.want[1] ||
					len(reported.Errors) != 1 {
					t.Fatalf(
						"incomplete package check = exit %d, result %#v, stderr %q",
						exitCode,
						reported,
						stderr.String(),
					)
				}
			},
		)
	}
}

func TestRunCombinedCheckJSONRetainsCompletedTargetWhenLaterTargetFails(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/partialtargets\n\ngo 1.26.0\n",
	)
	darwinPath := filepath.Join(root, "source.go")
	writeChangedCLIFile(
		t,
		darwinPath,
		"package partialtargets\n\nfunc run() { target() }\nfunc target() {}\n",
	)
	configurationPath := filepath.Join(root, ".glippy.toml")
	writeChangedCLIFile(
		t,
		configurationPath,
		`version = 1

[[analysis.targets]]
goos = "darwin"
goarch = "arm64"

[[analysis.targets]]
goos = "linux"
goarch = "amd64"

# The failing registry counts rule runs, which a cached target skips.
[cache]
enabled = false
`,
	)
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	newFailingRegistry := func(t *testing.T) *rules.Registry {
		t.Helper()
		var runs atomic.Int64
		registry := newCLITypesRegistry(t)
		typedRule, found := registry.Lookup("typed-call")
		if !found {
			t.Fatal("typed-call rule is unavailable")
		}
		rule := typedRule.(cliTypesRule)
		rule.run = func() error {
			if runs.Add(1) == 2 {
				return newPackageAnalysisError(
					ExitSourceError,
					"fixture source failure",
				)
			}
			return nil
		}
		registry, err := rules.NewRegistry(rule)
		if err != nil {
			t.Fatal(err)
		}
		return registry
	}
	exitCode := runCombinedCheck(
		context.Background(),
		checkInvocation{
			configPath: configurationPath,
			paths: []string{filepath.Join(root, "...")},
			reporter: glippyreport.JSON,
		},
		&stdout,
		&stderr,
		newFailingRegistry(t),
	)
	var reported glippyreport.CheckResult
	if err := json.Unmarshal(stdout.Bytes(), &reported); err != nil {
		t.Fatalf("decode partial target check JSON: %v; output = %q", err, stdout.String())
	}
	if exitCode != ExitSourceError ||
		stderr.Len() != 0 ||
		reported.Summary.Complete ||
		len(reported.Files) != 1 ||
		reported.Files[0].Path != darwinPath ||
		reported.Files[0].FormatStatus != glippyreport.CheckFormatPending ||
		len(reported.Diagnostics) != 1 ||
		reported.Diagnostics[0].Path != darwinPath ||
		!slices.Equal(reported.Diagnostics[0].Targets, []string{"darwin/arm64"}) ||
		len(reported.Errors) == 0 {
		t.Fatalf(
			"runCombinedCheck(partial target JSON) = exit %d, result %#v, stderr %q",
			exitCode,
			reported,
			stderr.String(),
		)
	}
	stdout.Reset()
	stderr.Reset()
	if exitCode := runLintGenerateBaseline(
		context.Background(),
		lintInvocation{
			configPath: configurationPath,
			generateBaseline: "baseline.json",
			paths: []string{filepath.Join(root, "...")},
			reporter: glippyreport.Text,
		},
		&stdout,
		&stderr,
		newCLITypesRegistry(t),
	);
		exitCode != ExitSuccess {
		t.Fatalf(
			"generate partial-target baseline = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	baselinePath := filepath.Join(root, "baseline.json")
	baselineBytes, err := os.ReadFile(baselinePath)
	if err != nil {
		t.Fatal(err)
	}
	document, err := baseline.Parse(
		baselinePath,
		baselineBytes,
		baseline.ParseOptions{KnownRules: []string{"typed-call"}},
	)
	if err != nil {
		t.Fatal(err)
	}
	failedTargetEntry := document.Entries[0]
	failedTargetEntry.MessageKey = "failed-target-only"
	document.Entries = append(document.Entries, failedTargetEntry)
	baselineBytes, err = baseline.Encode(document)
	if err != nil {
		t.Fatal(err)
	}
	writeChangedCLIFile(t, baselinePath, string(baselineBytes))
	writeChangedCLIFile(
		t,
		configurationPath,
		`version = 1

[[analysis.targets]]
goos = "darwin"
goarch = "arm64"

[[analysis.targets]]
goos = "linux"
goarch = "amd64"

[lint.baseline]
path = "baseline.json"
report-stale = true

[cache]
enabled = false
`,
	)
	stdout.Reset()
	stderr.Reset()
	exitCode = runCombinedCheck(
		context.Background(),
		checkInvocation{
			configPath: configurationPath,
			paths: []string{filepath.Join(root, "...")},
			reporter: glippyreport.JSON,
		},
		&stdout,
		&stderr,
		newFailingRegistry(t),
	)
	reported = glippyreport.CheckResult{}
	if err := json.Unmarshal(stdout.Bytes(), &reported); err != nil {
		t.Fatalf(
			"decode baselined partial target JSON: %v; output = %q",
			err,
			stdout.String(),
		)
	}
	if exitCode != ExitSourceError ||
		stderr.Len() != 0 ||
		reported.Summary.Complete ||
		reported.Summary.Baselined != 1 ||
		len(reported.Diagnostics) != 0 ||
		len(reported.BaselineProblems) != 0 ||
		len(reported.Errors) == 0 {
		t.Fatalf(
			"baselined partial target JSON = exit %d, result %#v, stderr %q",
			exitCode,
			reported,
			stderr.String(),
		)
	}
	stdout.Reset()
	stderr.Reset()
	exitCode = runLintCheck(
		context.Background(),
		lintInvocation{
			configPath: configurationPath,
			paths: []string{filepath.Join(root, "...")},
			reporter: glippyreport.JSON,
		},
		&stdout,
		&stderr,
		newFailingRegistry(t),
	)
	var lintReported glippyreport.LintResult
	if err := json.Unmarshal(stdout.Bytes(), &lintReported); err != nil {
		t.Fatalf(
			"decode baselined partial target lint JSON: %v; output = %q",
			err,
			stdout.String(),
		)
	}
	if exitCode != ExitSourceError ||
		stderr.Len() != 0 ||
		lintReported.Summary.Complete ||
		lintReported.Summary.Baselined != 1 ||
		len(lintReported.Diagnostics) != 0 ||
		len(lintReported.BaselineProblems) != 0 ||
		len(lintReported.Errors) == 0 {
		t.Fatalf(
			"baselined partial target lint JSON = exit %d, result %#v, stderr %q",
			exitCode,
			lintReported,
			stderr.String(),
		)
	}
	writeChangedCLIFile(
		t,
		configurationPath,
		`version = 1

[[analysis.targets]]
goos = "darwin"
goarch = "arm64"

[[analysis.targets]]
goos = "linux"
goarch = "amd64"
`,
	)
	gittest.Run(t, root, "init", "-b", "main")
	gittest.Run(t, root, "add", "go.mod", ".glippy.toml", "source.go", "baseline.json")
	gittest.Run(t, root, "commit", "-m", "baseline")
	stdout.Reset()
	stderr.Reset()
	exitCode = runLintCheck(
		context.Background(),
		lintInvocation{
			configPath: configurationPath,
			newFrom: "HEAD",
			paths: []string{filepath.Join(root, "...")},
			reporter: glippyreport.JSON,
		},
		&stdout,
		&stderr,
		newFailingRegistry(t),
	)
	lintReported = glippyreport.LintResult{}
	if err := json.Unmarshal(stdout.Bytes(), &lintReported); err != nil {
		t.Fatalf(
			"decode changed partial target lint JSON: %v; output = %q",
			err,
			stdout.String(),
		)
	}
	if exitCode != ExitSourceError ||
		stderr.Len() != 0 ||
		lintReported.Summary.Complete ||
		lintReported.Summary.Diagnostics != 0 ||
		lintReported.Summary.PreexistingDiagnostics != 1 ||
		len(lintReported.Diagnostics) != 0 ||
		len(lintReported.Errors) == 0 {
		t.Fatalf(
			"changed partial target lint JSON = exit %d, result %#v, stderr %q",
			exitCode,
			lintReported,
			stderr.String(),
		)
	}
}

func TestRunLintCheckContinuesTargetMatrixAfterEarlierTargetFails(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/continuetargets\n\ngo 1.26.0\n",
	)
	path := filepath.Join(root, "source.go")
	writeChangedCLIFile(
		t,
		path,
		"package continuetargets\n\nfunc run() { target() }\nfunc target() {}\n",
	)
	configurationPath := filepath.Join(root, ".glippy.toml")
	writeChangedCLIFile(
		t,
		configurationPath,
		`version = 1

[[analysis.targets]]
goos = "darwin"
goarch = "arm64"

[[analysis.targets]]
goos = "linux"
goarch = "amd64"
`,
	)
	var runs atomic.Int64
	registry := newCLITypesRegistry(t)
	typedRule, found := registry.Lookup("typed-call")
	if !found {
		t.Fatal("typed-call rule is unavailable")
	}
	rule := typedRule.(cliTypesRule)
	rule.run = func() error {
		if runs.Add(1) == 1 {
			return newPackageAnalysisError(ExitSourceError, "fixture source failure")
		}
		return nil
	}
	registry, err := rules.NewRegistry(rule)
	if err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := runLintCheck(
		context.Background(),
		lintInvocation{
			configPath: configurationPath,
			paths: []string{filepath.Join(root, "...")},
			reporter: glippyreport.JSON,
		},
		&stdout,
		&stderr,
		registry,
	)
	var reported glippyreport.LintResult
	if err := json.Unmarshal(stdout.Bytes(), &reported); err != nil {
		t.Fatalf("decode continued target lint JSON: %v; output = %q", err, stdout.String())
	}
	if exitCode != ExitSourceError ||
		stderr.Len() != 0 ||
		reported.Summary.Complete ||
		len(reported.Files) != 1 ||
		reported.Files[0].Path != path ||
		len(reported.Diagnostics) != 1 ||
		!slices.Equal(reported.Diagnostics[0].Targets, []string{"linux/amd64"}) ||
		len(reported.Errors) == 0 ||
		runs.Load() != 2 {
		t.Fatalf(
			"runLintCheck(continued target JSON) = exit %d, runs %d, result %#v, stderr %q",
			exitCode,
			runs.Load(),
			reported,
			stderr.String(),
		)
	}
}

func TestRunLintCheckOmitsUnusedSuppressionsWhenTargetMatrixIsIncomplete(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/incompletesuppressions\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, "source.go"),
		`package incompletesuppressions

func run() {
	//glippy:ignore matrix-suppression -- target-specific use is unresolved
	target()
}

func target() {}
`,
	)
	configurationPath := filepath.Join(root, ".glippy.toml")
	writeChangedCLIFile(
		t,
		configurationPath,
		`version = 1

[[analysis.targets]]
goos = "darwin"
goarch = "arm64"

[[analysis.targets]]
goos = "linux"
goarch = "amd64"
`,
	)
	rule := &incompleteMatrixSuppressionRule{}
	registry, err := rules.NewRegistry(rule)
	if err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := runLintCheck(
		context.Background(),
		lintInvocation{
			configPath: configurationPath,
			paths: []string{filepath.Join(root, "...")},
			reporter: glippyreport.JSON,
		},
		&stdout,
		&stderr,
		registry,
	)
	var reported glippyreport.LintResult
	if err := json.Unmarshal(stdout.Bytes(), &reported); err != nil {
		t.Fatalf(
			"decode incomplete suppression JSON: %v; output = %q",
			err,
			stdout.String(),
		)
	}
	if exitCode != ExitSourceError ||
		stderr.Len() != 0 ||
		reported.Summary.Complete ||
		reported.Summary.UnusedSuppressions != 0 ||
		len(reported.UnusedSuppressions) != 0 ||
		len(reported.Errors) == 0 ||
		rule.runs.Load() != 2 {
		t.Fatalf(
			"runLintCheck(incomplete suppressions) = exit %d, runs %d, result %#v, stderr %q",
			exitCode,
			rule.runs.Load(),
			reported,
			stderr.String(),
		)
	}
}

func TestMergeTargetFileResultsRequiresSuppressionUnusedOnEveryTarget(t *testing.T) {
	t.Parallel()

	directive := suppressions.Directive{
		Scope: suppressions.ScopeNextLine,
		RuleID: "typed-call",
		Range: source.Range{Start: 10, End: 40},
		Target: source.Range{Start: 41, End: 60},
		Reason: "platform-specific call",
	}
	left := analysis.Result{
		Path: "/project/source.go",
		Digest: source.Digest{1},
		Targets: []string{"darwin/arm64"},
		UnusedSuppressions: []suppressions.Directive{directive},
	}
	right := analysis.Result{
		Path: "/project/source.go",
		Digest: source.Digest{1},
		Targets: []string{"linux/amd64"},
		Suppressed: []suppressions.SuppressedDiagnostic{{Directive: directive}},
	}
	merged, err := mergeTargetFileResults(left, right)
	if err != nil {
		t.Fatal(err)
	}
	if len(merged.UnusedSuppressions) != 0 {
		t.Fatalf("merged unused suppressions = %#v", merged.UnusedSuppressions)
	}

	right.UnusedSuppressions = []suppressions.Directive{directive}
	right.Suppressed = nil
	merged, err = mergeTargetFileResults(left, right)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(merged.UnusedSuppressions, []suppressions.Directive{directive}) {
		t.Fatalf("all-target unused suppressions = %#v", merged.UnusedSuppressions)
	}
}

func TestMergeTargetPackageResultsUnionsCanonicalPackageGraphPaths(t *testing.T) {
	t.Parallel()

	left := analysis.PackageResult{
		RootPackagePaths: []string{"example.com/alpha", "example.com/shared"},
		DependencyPackagePaths: []string{
			"example.com/dependency-b",
			"example.com/shared-dependency",
		},
		Files: []analysis.Result{{Path: "/project/alpha.go", Digest: source.Digest{1}}},
	}
	right := analysis.PackageResult{
		RootPackagePaths: []string{"example.com/beta", "example.com/shared"},
		DependencyPackagePaths: []string{
			"example.com/dependency-a",
			"example.com/shared-dependency",
		},
		Files: []analysis.Result{{Path: "/project/beta.go", Digest: source.Digest{2}}},
	}
	merged, err := mergeTargetPackageResults(left, right)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(
		merged.RootPackagePaths,
		[]string{"example.com/alpha", "example.com/beta", "example.com/shared"},
	) {
		t.Fatalf("root package paths = %q", merged.RootPackagePaths)
	}
	if !reflect.DeepEqual(
		merged.DependencyPackagePaths,
		[]string{
			"example.com/dependency-a",
			"example.com/dependency-b",
			"example.com/shared-dependency",
		},
	) {
		t.Fatalf("dependency package paths = %q", merged.DependencyPackagePaths)
	}
}

func TestRunLintKeepsSyntaxOnlyAnalysisFileOrientedWithTargetMatrix(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/targets\n\ngo 1.26.0\n",
	)
	linuxPath := filepath.Join(root, "linux.go")
	darwinPath := filepath.Join(root, "darwin.go")
	writeChangedCLIFile(
		t,
		linuxPath,
		"//go:build linux\n\npackage targets\n\nfunc linux() { target() }\n",
	)
	writeChangedCLIFile(
		t,
		darwinPath,
		"//go:build darwin\n\npackage targets\n\nfunc darwin() { target() }\n",
	)
	configurationPath := filepath.Join(root, ".glippy.toml")
	writeChangedCLIFile(
		t,
		configurationPath,
		`version = 1

[[analysis.targets]]
goos = "linux"
goarch = "amd64"

[[analysis.targets]]
goos = "darwin"
goarch = "arm64"
`,
	)
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := runLintCheck(
		context.Background(),
		lintInvocation{
			configPath: configurationPath,
			paths: []string{root},
			reporter: glippyreport.Short,
		},
		&stdout,
		&stderr,
		newCLIFixRegistry(t, rules.FixSafe),
	)
	want := darwinPath +
		":5:17: warn[fix-rule]: target call requires replacement\n" +
		"  fix[safe]: rewrite (apply with --fix)\n" +
		defaultLevelLines("fix-rule", configurationPath) +
		linuxPath +
		":5:16: warn[fix-rule]: target call requires replacement\n" +
		"  fix[safe]: rewrite (apply with --fix)\n"
	if exitCode != ExitFindings || stdout.String() != want || stderr.Len() != 0 {
		t.Fatalf(
			"runLintCheck(syntax target policy) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
}

func TestRunLintFixUsesConfiguredBuildSelectionForPlanningAndValidation(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/buildselectionfix\n\ngo 1.26.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "selected.go")
	input := []byte(
		`//go:build selected && linux && cgo

package buildselectionfix

func run() { target() }
func target() {}
func primary() {}
`,
	)
	if err := os.WriteFile(path, input, 0o600); err != nil {
		t.Fatal(err)
	}
	configurationPath := filepath.Join(root, ".glippy.toml")
	configuration := `version = 1

[analysis]
build-tags = ["selected"]
goos = "linux"
goarch = "amd64"
cgo-enabled = true
`
	if err := os.WriteFile(configurationPath, []byte(configuration), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := runLintFix(
		context.Background(),
		lintInvocation{
			configPath: configurationPath,
			fix: true,
			paths: []string{filepath.Join(root, "...")},
			reporter: glippyreport.Text,
		},
		&stdout,
		&stderr,
		newCLITypesFixRegistry(t, "primary"),
	)

	if exitCode != ExitSuccess || stdout.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf(
			"runLintFix(configured build selection) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	want := `//go:build selected && linux && cgo

package buildselectionfix

func run() {
	primary()
}

func target() {}

func primary() {}
`
	if got, err := os.ReadFile(path); err != nil || string(got) != want {
		t.Fatalf("runLintFix(configured build selection) source = %q, error = %v", got, err)
	}
}

func TestRunLintFixRejectsTypedFixThatFailsPackageValidation(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/project\n\ngo 1.26.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "source.go")
	input := []byte("package project\nfunc run() { target() }\nfunc target() {}\n")
	if err := os.WriteFile(path, input, 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := runLintFix(
		context.Background(),
		lintInvocation{
			fix: true,
			paths: []string{filepath.Join(root, "...")},
			reporter: glippyreport.Text,
		},
		&stdout,
		&stderr,
		newCLITypesFixRegistry(t, "missing"),
	)

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if exitCode != ExitFindings ||
		stderr.Len() != 0 ||
		!strings.Contains(stdout.String(), "rejected fix[typed-fix/rewrite/validation]") ||
		!strings.Contains(stdout.String(), "undefined: missing") ||
		!bytes.Equal(got, input) {
		t.Fatalf(
			"runLintFix(invalid typed fix) = exit %d, stdout %q, stderr %q, source %q",
			exitCode,
			stdout.String(),
			stderr.String(),
			got,
		)
	}
}

func TestRunLintFixDiffIgnoresUnrelatedCgoPackageBoundary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows is not a supported Glippy runtime")
	}

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/project\n\ngo 1.26.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	configurationPath := filepath.Join(root, ".glippy.toml")
	if err := os.WriteFile(
		configurationPath,
		[]byte("version = 1\n\n[analysis]\ncgo-enabled = true\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	cgoPath := filepath.Join(root, "native", "native.go")
	if err := os.MkdirAll(filepath.Dir(cgoPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		cgoPath,
		[]byte("package native\n\n/* int answer(void) { return 42; } */\nimport \"C\"\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	regularPath := filepath.Join(root, "regular", "source.go")
	if err := os.MkdirAll(filepath.Dir(regularPath), 0o755); err != nil {
		t.Fatal(err)
	}
	input := []byte(
		"package regular\n\nfunc run() { target() }\nfunc target() {}\nfunc primary() {}\n",
	)
	if err := os.WriteFile(regularPath, input, 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := runLintFix(
		context.Background(),
		lintInvocation{
			configPath: configurationPath,
			fix: true,
			diff: true,
			paths: []string{filepath.Join(root, "...")},
			reporter: glippyreport.Text,
		},
		&stdout,
		&stderr,
		newCLITypesFixRegistry(t, "primary"),
	)

	got, err := os.ReadFile(regularPath)
	if err != nil {
		t.Fatal(err)
	}
	if exitCode != ExitFindings ||
		stderr.Len() != 0 ||
		!strings.Contains(stdout.String(), "+++ " + regularPath + "\n") ||
		!strings.Contains(stdout.String(), "+\tprimary()\n") ||
		!bytes.Equal(got, input) {
		t.Fatalf(
			"runLintFix(unrelated cgo) = exit %d, stdout %q, stderr %q, source %q",
			exitCode,
			stdout.String(),
			stderr.String(),
			got,
		)
	}
}

func TestRunLintFixRejectsFixInCgoPackageWithoutTypedSource(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows is not a supported Glippy runtime")
	}

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/project\n\ngo 1.26.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	configurationPath := filepath.Join(root, ".glippy.toml")
	if err := os.WriteFile(
		configurationPath,
		[]byte("version = 1\n\n[analysis]\ncgo-enabled = true\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	packageRoot := filepath.Join(root, "native")
	if err := os.MkdirAll(packageRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	cgoPath := filepath.Join(packageRoot, "native.go")
	if err := os.WriteFile(
		cgoPath,
		[]byte("package native\n\n/* int answer(void) { return 42; } */\nimport \"C\"\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	regularPath := filepath.Join(packageRoot, "source.go")
	input := []byte(
		"package native\n\nfunc run() { target() }\nfunc target() {}\nfunc primary() {}\n",
	)
	if err := os.WriteFile(regularPath, input, 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := runLintFix(
		context.Background(),
		lintInvocation{
			configPath: configurationPath,
			fix: true,
			diff: true,
			paths: []string{filepath.Join(root, "...")},
			reporter: glippyreport.Text,
		},
		&stdout,
		&stderr,
		newCLITypesFixRegistry(t, "primary"),
	)

	got, err := os.ReadFile(regularPath)
	if err != nil {
		t.Fatal(err)
	}
	if exitCode != ExitSourceError ||
		stdout.Len() != 0 ||
		!strings.Contains(
			stderr.String(),
			"typed analysis is unavailable for cgo source",
		) ||
		!strings.Contains(stderr.String(), cgoPath) ||
		!bytes.Equal(got, input) {
		t.Fatalf(
			"runLintFix(cgo package) = exit %d, stdout %q, stderr %q, source %q",
			exitCode,
			stdout.String(),
			stderr.String(),
			got,
		)
	}
}

func TestRunLintFixDiffAllowsExternalTestPackageBesideCgoPackage(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows is not a supported Glippy runtime")
	}

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/project\n\ngo 1.26.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	configurationPath := filepath.Join(root, ".glippy.toml")
	if err := os.WriteFile(
		configurationPath,
		[]byte("version = 1\n\n[analysis]\ncgo-enabled = true\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	packageRoot := filepath.Join(root, "native")
	if err := os.MkdirAll(packageRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(packageRoot, "native.go"),
		[]byte("package native\n\n/* int answer(void) { return 42; } */\nimport \"C\"\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	testPath := filepath.Join(packageRoot, "external_test.go")
	input := []byte(
		"package native_test\n\nfunc run() { target() }\nfunc target() {}\nfunc primary() {}\n",
	)
	if err := os.WriteFile(testPath, input, 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := runLintFix(
		context.Background(),
		lintInvocation{
			configPath: configurationPath,
			fix: true,
			diff: true,
			paths: []string{filepath.Join(root, "...")},
			reporter: glippyreport.Text,
		},
		&stdout,
		&stderr,
		newCLITypesFixRegistry(t, "primary"),
	)

	got, err := os.ReadFile(testPath)
	if err != nil {
		t.Fatal(err)
	}
	if exitCode != ExitFindings ||
		stderr.Len() != 0 ||
		!strings.Contains(stdout.String(), "+++ " + testPath + "\n") ||
		!strings.Contains(stdout.String(), "+\tprimary()\n") ||
		!bytes.Equal(got, input) {
		t.Fatalf(
			"runLintFix(external cgo test) = exit %d, stdout %q, stderr %q, source %q",
			exitCode,
			stdout.String(),
			stderr.String(),
			got,
		)
	}
}

func TestValidateLintPackageFixPrerequisitesDoesNotTrustDiagnosticText(t *testing.T) {
	t.Parallel()

	err := validateLintPackageFixPrerequisites(
		analysis.PackageResult{
			LoadDiagnostics: []analysis.PackageDiagnostic{
				{
					PackageID: "example.com/project",
					Message: "typed analysis is unavailable for cgo source; syntax analysis remains available",
				},
			},
		},
	)
	if err == nil {
		t.Fatal(
			"validateLintPackageFixPrerequisites() accepted unstructured diagnostic text",
		)
	}
}

func TestRunLintFixReselectsTypedFixesAfterEachPackageWrite(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/project\n\ngo 1.26.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	firstPath := filepath.Join(root, "a.go")
	if err := os.WriteFile(
		firstPath,
		[]byte("package project\nconst Gate = true\nfunc target() {}\nfunc primary() {}\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	secondPath := filepath.Join(root, "b.go")
	secondInput := []byte("package project\nfunc run() { target() }\n")
	if err := os.WriteFile(secondPath, secondInput, 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := runLintFix(
		context.Background(),
		lintInvocation{
			fix: true,
			paths: []string{filepath.Join(root, "...")},
			reporter: glippyreport.Text,
		},
		&stdout,
		&stderr,
		newCLIPackageStateFixRegistry(t),
	)

	if exitCode != ExitSuccess || stdout.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf(
			"runLintFix(package state) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	first, err := os.ReadFile(firstPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(first, []byte("const Gate = false")) {
		t.Fatalf("runLintFix(package state) first source = %q", first)
	}
	second, err := os.ReadFile(secondPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(second, secondInput) {
		t.Fatalf("runLintFix(package state) applied stale second selection: %q", second)
	}
}

func TestRunLintFixDiffReselectsTypedFixesAgainstAccumulatedOverlay(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/project\n\ngo 1.26.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	firstPath := filepath.Join(root, "a.go")
	firstInput := []byte(
		"package project\nconst Gate = true\nfunc target() {}\nfunc primary() {}\n",
	)
	if err := os.WriteFile(firstPath, firstInput, 0o600); err != nil {
		t.Fatal(err)
	}
	secondPath := filepath.Join(root, "b.go")
	secondInput := []byte("package project\nfunc run() { target() }\n")
	if err := os.WriteFile(secondPath, secondInput, 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := runLintFix(
		context.Background(),
		lintInvocation{
			fix: true,
			diff: true,
			paths: []string{filepath.Join(root, "...")},
			reporter: glippyreport.Text,
		},
		&stdout,
		&stderr,
		newCLIPackageStateFixRegistry(t),
	)

	first, err := os.ReadFile(firstPath)
	if err != nil {
		t.Fatal(err)
	}
	second, err := os.ReadFile(secondPath)
	if err != nil {
		t.Fatal(err)
	}
	if exitCode != ExitFindings ||
		stderr.Len() != 0 ||
		strings.Count(stdout.String(), "--- ") != 1 ||
		!strings.Contains(stdout.String(), "--- " + firstPath + ".orig\n") ||
		!strings.Contains(stdout.String(), "+const Gate = false\n") ||
		strings.Contains(stdout.String(), secondPath) ||
		!bytes.Equal(first, firstInput) ||
		!bytes.Equal(second, secondInput) {
		t.Fatalf(
			"runLintFix(package overlay diff) exit = %d, stdout = %q, stderr = %q, first = %q, second = %q",
			exitCode,
			stdout.String(),
			stderr.String(),
			first,
			second,
		)
	}
}

func TestRunLintFixDiffReselectsChangedTypedFixesAgainstAccumulatedOverlay(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	gittest.Run(t, root, "init", "-b", "main")
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/changedtyped\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy.toml"),
		"version = 1\n[lint]\npresets = []\n[lint.rules]\npackage-state-fix = \"warn\"\ntyped-call = \"warn\"\n",
	)
	firstPath := filepath.Join(root, "a.go")
	secondPath := filepath.Join(root, "b.go")
	writeChangedCLIFile(
		t,
		firstPath,
		"package project\n\nconst Gate = false\n\nfunc retain() {\n\ttarget()\n}\n\nfunc target() {}\n\nfunc primary() {}\n",
	)
	writeChangedCLIFile(
		t,
		secondPath,
		"package project\n\nfunc run() {\n\tother()\n}\n\nfunc other() {}\n",
	)
	gittest.Run(t, root, "add", "go.mod", ".glippy.toml", "a.go", "b.go")
	gittest.Run(t, root, "commit", "-m", "baseline")
	firstInput := []byte(
		"package project\n\nconst Gate = true\n\nfunc retain() {\n\ttarget()\n}\n\nfunc target() {}\n\nfunc primary() {}\n",
	)
	secondInput := []byte("package project\n\nfunc run() {\n\ttarget()\n}\n\nfunc other() {}\n")
	if err := os.WriteFile(firstPath, firstInput, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secondPath, secondInput, 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	stateRule, found := newCLIPackageStateFixRegistry(t).Lookup("package-state-fix")
	if !found {
		t.Fatal("package-state-fix is not registered")
	}
	typedRule, found := newCLITypesRegistry(t).Lookup("typed-call")
	if !found {
		t.Fatal("typed-call is not registered")
	}
	registry, err := rules.NewRegistry(stateRule, typedRule)
	if err != nil {
		t.Fatal(err)
	}
	exitCode := runLintFix(
		context.Background(),
		lintInvocation{
			fix: true,
			diff: true,
			newFrom: "HEAD",
			paths: []string{filepath.Join(root, "...")},
			reporter: glippyreport.Text,
		},
		&stdout,
		&stderr,
		registry,
	)

	first, err := os.ReadFile(firstPath)
	if err != nil {
		t.Fatal(err)
	}
	second, err := os.ReadFile(secondPath)
	if err != nil {
		t.Fatal(err)
	}
	if exitCode != ExitFindings ||
		stderr.Len() != 0 ||
		strings.Count(stdout.String(), "--- ") != 1 ||
		!strings.Contains(stdout.String(), "--- " + firstPath + ".orig\n") ||
		!strings.Contains(stdout.String(), "+const Gate = false\n") ||
		strings.Contains(stdout.String(), secondPath) ||
		!bytes.Equal(first, firstInput) ||
		!bytes.Equal(second, secondInput) {
		t.Fatalf(
			"runLintFix(changed package overlay diff) exit = %d, stdout = %q, stderr = %q, first = %q, second = %q",
			exitCode,
			stdout.String(),
			stderr.String(),
			first,
			second,
		)
	}
}

func TestRunLintFixReportsFindingEnabledInEarlierFileByLaterWrite(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/project\n\ngo 1.26.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	firstPath := filepath.Join(root, "a.go")
	firstInput := []byte("package project\nfunc run() { target() }\nfunc target() {}\n")
	if err := os.WriteFile(firstPath, firstInput, 0o600); err != nil {
		t.Fatal(err)
	}
	secondPath := filepath.Join(root, "b.go")
	if err := os.WriteFile(secondPath, []byte("package project\nconst Gate = false\n"), 0o600);
		err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := runLintFix(
		context.Background(),
		lintInvocation{
			fix: true,
			paths: []string{filepath.Join(root, "...")},
			reporter: glippyreport.Text,
		},
		&stdout,
		&stderr,
		newCLIPackageEnablingFixRegistry(t),
	)

	if exitCode != ExitFindings ||
		stderr.Len() != 0 ||
		!strings.Contains(
			stdout.String(),
			"warn[package-enabling-fix]: enabled package state requires review",
		) {
		t.Fatalf(
			"runLintFix(enabled earlier finding) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	first, err := os.ReadFile(firstPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, firstInput) {
		t.Fatalf("runLintFix(enabled earlier finding) changed first source: %q", first)
	}
	second, err := os.ReadFile(secondPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(second, []byte("const Gate = true")) {
		t.Fatalf("runLintFix(enabled earlier finding) second source = %q", second)
	}
}

func TestRunLintFixRejectsTypedSourceThroughSymlinkedDirectory(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/project\n\ngo 1.26.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	realDirectory := filepath.Join(root, "real")
	if err := os.Mkdir(realDirectory, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(realDirectory, "source.go")
	input := []byte(
		"package real\nfunc run() { target() }\nfunc target() {}\nfunc primary() {}\n",
	)
	if err := os.WriteFile(path, input, 0o600); err != nil {
		t.Fatal(err)
	}
	linkedDirectory := filepath.Join(root, "linked")
	if err := os.Symlink(realDirectory, linkedDirectory); err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := runLintFix(
		context.Background(),
		lintInvocation{
			fix: true,
			paths: []string{filepath.Join(linkedDirectory, "source.go")},
			reporter: glippyreport.Text,
		},
		&stdout,
		&stderr,
		newCLITypesFixRegistry(t, "primary"),
	)

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if exitCode != ExitFilesystemError ||
		stdout.Len() != 0 ||
		!strings.Contains(stderr.String(), "symlink") ||
		!bytes.Equal(got, input) {
		t.Fatalf(
			"runLintFix(typed symlink) = exit %d, stdout %q, stderr %q, source %q",
			exitCode,
			stdout.String(),
			stderr.String(),
			got,
		)
	}
}

func TestPrepareLintPackageSnapshotRejectsBytesChangedAfterPackageAnalysis(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	path := filepath.Join(root, "source.go")
	input := []byte("package project\nfunc target() {}\n")
	file, err := source.Load(path, input)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("package project\nfunc changed() {}\n"), 0o600);
		err != nil {
		t.Fatal(err)
	}

	snapshot, exitCode, err := prepareLintPackageSnapshot(context.Background(), root, file)

	if snapshot != nil || exitCode != ExitConflict || !errors.Is(err, filesystem.ErrStale) {
		t.Fatalf(
			"prepareLintPackageSnapshot(stale) = snapshot %#v, exit %d, error %v",
			snapshot,
			exitCode,
			err,
		)
	}
}

func TestRunLintCheckRetainsCompletedResultsBeforeLaterSourceFailure(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	validPath := filepath.Join(root, "a-valid.go")
	invalidPath := filepath.Join(root, "z-invalid.go")
	if err := os.WriteFile(validPath, []byte("package sample\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(invalidPath, []byte("package sample\nfunc broken( {\n"), 0o600);
		err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := runLintCheck(
		context.Background(),
		lintInvocation{
			paths: []string{invalidPath, validPath},
			reporter: glippyreport.JSON,
		},
		&stdout,
		&stderr,
		registry,
	)

	if exitCode != ExitSourceError || stderr.Len() != 0 {
		t.Fatalf("runLintCheck() exit = %d, stderr = %q", exitCode, stderr.String())
	}
	var result glippyreport.LintResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("decode incomplete lint JSON: %v; output = %q", err, stdout.String())
	}
	if result.Outcome.ExitCode != ExitSourceError ||
		result.Summary.Complete ||
		result.Summary.Files != 1 ||
		len(result.Files) != 1 ||
		result.Files[0].Path != validPath ||
		len(result.Errors) != 1 {
		t.Fatalf("incomplete lint JSON = %#v", result)
	}
}

func TestRunLintCheckTreatsSuppressedOnlyDiagnosticsAsSuccess(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	path := filepath.Join(root, "suppressed.go")
	input := []byte(
		"package sample\n//glippy:ignore call-rule -- accepted here\nfunc run(){target()}\n",
	)
	if err := os.WriteFile(path, input, 0o600); err != nil {
		t.Fatal(err)
	}
	registry := newCLISyntaxRegistry(t)

	for _, reporter := range []glippyreport.Format{glippyreport.Text, glippyreport.JSON} {
		reporter := reporter
		t.Run(
			string(reporter),
			func(t *testing.T) {
				t.Parallel()
				var stdout bytes.Buffer
				var stderr bytes.Buffer

				exitCode := runLintCheck(
					context.Background(),
					lintInvocation{paths: []string{path}, reporter: reporter},
					&stdout,
					&stderr,
					registry,
				)

				if exitCode != ExitSuccess || stderr.Len() != 0 {
					t.Fatalf(
						"runLintCheck() exit = %d, stderr = %q",
						exitCode,
						stderr.String(),
					)
				}
				if reporter == glippyreport.Text {
					if stdout.Len() != 0 {
						t.Fatalf(
							"runLintCheck() stdout = %q, want empty",
							stdout.String(),
						)
					}
					return
				}
				var result glippyreport.LintResult
				if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
					t.Fatalf(
						"decode suppressed lint JSON: %v; output = %q",
						err,
						stdout.String(),
					)
				}
				if result.Outcome.ExitCode != ExitSuccess ||
					!result.Summary.Complete ||
					result.Summary.Suppressed != 1 ||
					result.Summary.Diagnostics != 0 {
					t.Fatalf("suppressed lint JSON = %#v", result)
				}
			},
		)
	}
}

func TestPrepareLintTasksBindsOneConfigurationSnapshotToEverySelectedFile(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	configurationPath := filepath.Join(root, ".glippy.toml")
	writeConfiguration := func(severity string) {
		t.Helper()
		if err := os.WriteFile(
			configurationPath,
			[]byte("version = 1\n[lint.rules]\ncall-rule = \"" + severity + "\"\n"),
			0o600,
		);
			err != nil {
			t.Fatal(err)
		}
	}
	writeConfiguration("warn")
	firstPath := filepath.Join(root, "a.go")
	secondPath := filepath.Join(root, "b.go")
	for _, path := range []string{firstPath, secondPath} {
		if err := os.WriteFile(path, []byte("package sample\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ctx := &lintMutationContext{
		Context: context.Background(),
		mutateAt: 6,
		mutate: func() {
			writeConfiguration("error")
		},
	}

	tasks, exitCode, err := prepareLintTasks(
		ctx,
		lintInvocation{
			configPath: configurationPath,
			paths: []string{firstPath, secondPath},
		},
		newCLISyntaxRegistry(t),
	)

	if err != nil || exitCode != ExitSuccess {
		t.Fatalf("prepareLintTasks() exit = %d, error = %v", exitCode, err)
	}
	if len(tasks) != 2 {
		t.Fatalf("prepareLintTasks() returned %d tasks, want 2", len(tasks))
	}
	for _, task := range tasks {
		if got := task.options.analysis.Overrides["call-rule"]; got != rules.SeverityWarn {
			t.Fatalf(
				"task %q severity = %q, want one bound warn snapshot",
				task.file.Path,
				got,
			)
		}
	}
}

func TestRunLintAppliesPathScopedRulesAcrossDiscoveredFiles(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/pathpolicy\n\ngo 1.26.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	productionPath := filepath.Join(root, "sample.go")
	testPath := filepath.Join(root, "sample_test.go")
	for _, path := range []string{productionPath, testPath} {
		if err := os.WriteFile(
			path,
			[]byte("package sample\nfunc run(){ target() }\n"),
			0o600,
		);
			err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(
		filepath.Join(root, config.Filename),
		[]byte(
			`version = 1
[lint]
presets = []

[[lint.overrides]]
paths = ["**/*_test.go"]

[lint.overrides.rules]
call-rule = "error"
`,
		),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := runLintCheck(
		context.Background(),
		lintInvocation{paths: []string{root}, reporter: glippyreport.JSON},
		&stdout,
		&stderr,
		newCLISyntaxRegistry(t),
	)
	if exitCode != ExitFindings || stderr.Len() != 0 {
		t.Fatalf(
			"runLintCheck(path policy) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	var result glippyreport.LintResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Diagnostics) != 1 ||
		result.Diagnostics[0].Path != testPath ||
		result.Diagnostics[0].RuleID != "call-rule" ||
		result.Diagnostics[0].Severity != rules.SeverityError {
		t.Fatalf("path-scoped diagnostics = %#v", result.Diagnostics)
	}
}

func TestPrepareLintTasksKeepsExplicitPathPolicyRootsIndependent(t *testing.T) {
	t.Parallel()

	parent := t.TempDir()
	configurationPath := filepath.Join(parent, "policy.toml")
	if err := os.WriteFile(
		configurationPath,
		[]byte(
			`version = 1
[[lint.overrides]]
paths = ["**/*_test.go"]
[lint.overrides.rules]
call-rule = "off"
`,
		),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	paths := make([]string, 0, 2)
	roots := make([]string, 0, 2)
	for _, name := range []string{"first", "second"} {
		root := filepath.Join(parent, name)
		if err := os.Mkdir(root, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(
			filepath.Join(root, "go.mod"),
			[]byte("module example.com/" + name + "\n\ngo 1.26.0\n"),
			0o600,
		);
			err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(root, "sample.go")
		if err := os.WriteFile(path, []byte("package sample\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
		roots = append(roots, root)
	}

	tasks, exitCode, err := prepareLintTasks(
		context.Background(),
		lintInvocation{configPath: configurationPath, paths: paths},
		newCLISyntaxRegistry(t),
	)
	if err != nil || exitCode != ExitSuccess || len(tasks) != 2 {
		t.Fatalf(
			"prepareLintTasks() = %d tasks, exit %d, error %v",
			len(tasks),
			exitCode,
			err,
		)
	}
	for index, task := range tasks {
		if task.options.analysis.PathRoot != roots[index] {
			t.Fatalf(
				"task %q path root = %q, want %q",
				task.file.Path,
				task.options.analysis.PathRoot,
				roots[index],
			)
		}
	}
}

func TestRunLintSchedulesRuleTierEnabledOnlyByPathPolicy(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/pathtier\n\ngo 1.26.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	productionPath := filepath.Join(root, "sample.go")
	if err := os.WriteFile(
		productionPath,
		[]byte("package sample\nfunc production() {}\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	testPath := filepath.Join(root, "sample_test.go")
	if err := os.WriteFile(
		testPath,
		[]byte("package sample\nfunc helper(){ value := 1; value = value }\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(root, config.Filename),
		[]byte(
			`version = 1
[lint]
presets = []

[[lint.overrides]]
paths = ["**/*_test.go"]

[lint.overrides.rules]
self-assignment = "error"
`,
		),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := Run(
		[]string{"lint", "--reporter=json", root},
		strings.NewReader(""),
		&stdout,
		&stderr,
	)
	if exitCode != ExitFindings || stderr.Len() != 0 {
		t.Fatalf(
			"Run(path-only typed rule) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	var result glippyreport.LintResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Diagnostics) != 1 ||
		result.Diagnostics[0].Path != testPath ||
		result.Diagnostics[0].RuleID != "self-assignment" ||
		result.Diagnostics[0].Severity != rules.SeverityError {
		t.Fatalf("path-only typed diagnostics = %#v", result.Diagnostics)
	}
}

func TestRunLintCheckReportsSourceFailureAndCancellationInJSON(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	path := filepath.Join(root, "invalid.go")
	input := []byte("package sample\nfunc broken( {\n")
	if err := os.WriteFile(path, input, 0o600); err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := runLintCheck(
		context.Background(),
		lintInvocation{
			paths: []string{path},
			reporter: glippyreport.JSON,
			statistics: lintStatisticsJSON,
		},
		&stdout,
		&stderr,
		registry,
	)
	if exitCode != ExitSourceError || stderr.Len() != 0 {
		t.Fatalf("runLintCheck(invalid) = exit %d, stderr %q", exitCode, stderr.String())
	}
	var result glippyreport.LintResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("decode source-error JSON: %v", err)
	}
	if result.Outcome.ExitCode != ExitSourceError ||
		result.Summary.Complete ||
		len(result.Errors) != 1 {
		t.Fatalf("source-error lint JSON = %#v", result)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, input) {
		t.Fatalf("runLintCheck(invalid) mutated source: %q", got)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	stdout.Reset()
	stderr.Reset()
	exitCode = runLintCheck(
		ctx,
		lintInvocation{
			paths: []string{path},
			reporter: glippyreport.JSON,
			statistics: lintStatisticsJSON,
		},
		&stdout,
		&stderr,
		registry,
	)
	if exitCode != ExitCanceled || stderr.Len() != 0 {
		t.Fatalf("runLintCheck(canceled) = exit %d, stderr %q", exitCode, stderr.String())
	}
	result = glippyreport.LintResult{}
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("decode canceled JSON: %v", err)
	}
	if result.Outcome.ExitCode != ExitCanceled ||
		result.Summary.Complete ||
		len(result.Errors) != 1 {
		t.Fatalf("canceled lint JSON = %#v", result)
	}
}

func TestRunLintCheckPreservesCancellationWhenJSONOutputFails(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	registry, err := rules.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer

	exitCode := runLintCheck(
		ctx,
		lintInvocation{paths: []string{"."}, reporter: glippyreport.JSON},
		failingWriter{},
		&stderr,
		registry,
	)

	if exitCode != ExitCanceled {
		t.Fatalf(
			"runLintCheck() exit = %d, want %d; stderr = %q",
			exitCode,
			ExitCanceled,
			stderr.String(),
		)
	}
	if !strings.Contains(stderr.String(), "write JSON report") {
		t.Fatalf("runLintCheck() stderr = %q, want JSON output failure", stderr.String())
	}
}

func TestRunLintFixAppliesAndFormatsOneSafeFix(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	path := filepath.Join(root, "source.go")
	if err := os.WriteFile(path, []byte("package sample\nfunc run(){target()}\n"), 0o640);
		err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := runLintFix(
		context.Background(),
		lintInvocation{fix: true, paths: []string{path}, reporter: glippyreport.Text},
		&stdout,
		&stderr,
		newCLIFixRegistry(t, rules.FixSafe),
	)

	if exitCode != ExitSuccess || stdout.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf(
			"runLintFix() exit = %d, stdout = %q, stderr = %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	want := "package sample\n\nfunc run() {\n\tprimary()\n}\n"
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Fatalf("runLintFix() source = %q, want %q", got, want)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o640 {
		t.Fatalf("runLintFix() permissions = %o, want 640", info.Mode().Perm())
	}
}

func TestRunLintFixRejectsConfiguredTargetMatrix(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	path := filepath.Join(root, "source.go")
	input := []byte("package sample\nfunc run(){target()}\n")
	writeChangedCLIFile(t, path, string(input))
	configurationPath := filepath.Join(root, ".glippy.toml")
	writeChangedCLIFile(
		t,
		configurationPath,
		`version = 1

[[analysis.targets]]
goos = "linux"
goarch = "amd64"

[[analysis.targets]]
goos = "darwin"
goarch = "arm64"
`,
	)
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := runLintFix(
		context.Background(),
		lintInvocation{
			configPath: configurationPath,
			fix: true,
			paths: []string{path},
			reporter: glippyreport.Text,
		},
		&stdout,
		&stderr,
		newCLIFixRegistry(t, rules.FixSafe),
	)
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	wantError := "glippy lint: analysis.targets cannot be combined with fix mode\n"
	if exitCode != ExitInvalidInvocation ||
		stdout.Len() != 0 ||
		stderr.String() != wantError ||
		!bytes.Equal(got, input) {
		t.Fatalf(
			"runLintFix(target matrix) = exit %d, stdout %q, stderr %q, source %q",
			exitCode,
			stdout.String(),
			stderr.String(),
			got,
		)
	}
}

func TestRunLintFixLeavesSuggestionDiagnosticsUnchanged(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	path := filepath.Join(root, "source.go")
	input := []byte("package sample\nfunc run(){target()}\n")
	if err := os.WriteFile(path, input, 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := runLintFix(
		context.Background(),
		lintInvocation{fix: true, paths: []string{path}, reporter: glippyreport.Text},
		&stdout,
		&stderr,
		newCLIFixRegistry(t, rules.FixSuggestion),
	)

	if exitCode != ExitFindings ||
		stderr.Len() != 0 ||
		!strings.Contains(
			stdout.String(),
			"warn[fix-rule]: target call requires replacement",
		) ||
		!strings.Contains(stdout.String(), "fix[suggestion]: rewrite") {
		t.Fatalf(
			"runLintFix() exit = %d, stdout = %q, stderr = %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, input) {
		t.Fatalf("runLintFix() changed suggestion-only source: %q", got)
	}
}

func TestRunLintFixAppliesOnlyExplicitSuggestionFixes(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	path := filepath.Join(root, "source.go")
	if err := os.WriteFile(path, []byte("package sample\nfunc run(){target()}\n"), 0o600);
		err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := runLintFix(
		context.Background(),
		lintInvocation{
			fixSuggestions: true,
			paths: []string{path},
			reporter: glippyreport.Text,
		},
		&stdout,
		&stderr,
		newCLIFixRegistry(t, rules.FixSuggestion),
	)

	if exitCode != ExitSuccess || stdout.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf(
			"runLintFix(suggestion) exit = %d, stdout = %q, stderr = %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	want := "package sample\n\nfunc run() {\n\tprimary()\n}\n"
	if got, err := os.ReadFile(path); err != nil || string(got) != want {
		t.Fatalf("runLintFix(suggestion) source = %q, error = %v", got, err)
	}
}

func TestRunLintFixLeavesBuiltInIneffectiveBreakSuggestionUnchanged(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	path := filepath.Join(root, "source.go")
	input := []byte("package sample\nfunc run(){for{select{default:break}}}\n")
	if err := os.WriteFile(path, input, 0o600); err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewDefaultRegistry()
	if err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := runLintFix(
		context.Background(),
		lintInvocation{fix: true, paths: []string{path}, reporter: glippyreport.Text},
		&stdout,
		&stderr,
		registry,
	)

	if exitCode != ExitFindings ||
		stderr.Len() != 0 ||
		!strings.Contains(stdout.String(), "warn[ineffective-break]") ||
		!strings.Contains(stdout.String(), "fix[suggestion]: remove-break") {
		t.Fatalf(
			"runLintFix() exit = %d, stdout = %q, stderr = %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, input) {
		t.Fatalf("runLintFix() changed suggestion-only source: %q", got)
	}
}

func TestRunLintFixAppliesBuiltInIneffectiveBreakSuggestion(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	path := filepath.Join(root, "source.go")
	input := []byte(
		`package sample
func run() {
	for {
		select {
		default:
			break // the select already ends here
		}
	}
}
`,
	)
	if err := os.WriteFile(path, input, 0o600); err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewDefaultRegistry()
	if err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := runLintFix(
		context.Background(),
		lintInvocation{
			fixSuggestions: true,
			paths: []string{path},
			reporter: glippyreport.Text,
		},
		&stdout,
		&stderr,
		registry,
	)

	if exitCode != ExitSuccess || stdout.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf(
			"runLintFix(suggestion) exit = %d, stdout = %q, stderr = %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	want := "package sample\n\nfunc run() {\n\tfor {\n\t\tselect {\n\t\tdefault:\n\t\t\t// the select already ends here\n\t\t}\n\t}\n}\n"
	if got, err := os.ReadFile(path); err != nil || string(got) != want {
		t.Fatalf("runLintFix(suggestion) source = %q, error = %v", got, err)
	}
}

func TestRunLintFixAppliesOnlyExplicitUnsafeFixes(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	path := filepath.Join(root, "source.go")
	if err := os.WriteFile(path, []byte("package sample\nfunc run(){target()}\n"), 0o600);
		err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := runLintFix(
		context.Background(),
		lintInvocation{fixUnsafe: true, paths: []string{path}, reporter: glippyreport.Text},
		&stdout,
		&stderr,
		newCLIFixRegistry(t, rules.FixUnsafe),
	)

	if exitCode != ExitSuccess || stdout.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf(
			"runLintFix(unsafe) exit = %d, stdout = %q, stderr = %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	want := "package sample\n\nfunc run() {\n\tprimary()\n}\n"
	if got, err := os.ReadFile(path); err != nil || string(got) != want {
		t.Fatalf("runLintFix(unsafe) source = %q, error = %v", got, err)
	}
}

func TestRunLintFixDiffPreviewsValidatedSafeFixWithoutMutation(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	path := filepath.Join(root, "source.go")
	input := []byte("package sample\nfunc run(){target()}\n")
	if err := os.WriteFile(path, input, 0o640); err != nil {
		t.Fatal(err)
	}
	modificationTime := time.Unix(1_700_000_000, 0)
	if err := os.Chtimes(path, modificationTime, modificationTime); err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := runLintFix(
		context.Background(),
		lintInvocation{
			fix: true,
			diff: true,
			paths: []string{path},
			reporter: glippyreport.Text,
		},
		&stdout,
		&stderr,
		newCLIFixRegistry(t, rules.FixSafe),
	)

	want := "--- " +
		path +
		".orig\n" +
		"+++ " +
		path +
		"\n" +
		"@@ -1,2 +1,5 @@\n" +
		" package sample\n" +
		"-func run(){target()}\n" +
		"+\n" +
		"+func run() {\n" +
		"+\tprimary()\n" +
		"+}\n"
	if exitCode != ExitFindings || stdout.String() != want || stderr.Len() != 0 {
		t.Fatalf(
			"runLintFix(diff) exit = %d, stdout = %q, stderr = %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, input) ||
		info.Mode().Perm() != 0o640 ||
		!info.ModTime().Equal(modificationTime) {
		t.Fatalf(
			"runLintFix(diff) mutated source = %q, mode = %o, mtime = %s",
			got,
			info.Mode().Perm(),
			info.ModTime(),
		)
	}
}

func TestRunLintFixDiffPreviewsExplicitSuggestionAndUnsafeFixes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		invocation lintInvocation
		safety rules.FixSafety
	}{
		{
			name: "suggestion",
			invocation: lintInvocation{fixSuggestions: true},
			safety: rules.FixSuggestion,
		},
		{
			name: "unsafe",
			invocation: lintInvocation{fixUnsafe: true},
			safety: rules.FixUnsafe,
		},
	}
	for _, test := range tests {
		test := test
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()

				path := filepath.Join(t.TempDir(), "source.go")
				input := []byte("package sample\nfunc run(){target()}\n")
				if err := os.WriteFile(path, input, 0o600); err != nil {
					t.Fatal(err)
				}
				invocation := test.invocation
				invocation.diff = true
				invocation.paths = []string{path}
				invocation.reporter = glippyreport.Text
				var stdout bytes.Buffer
				var stderr bytes.Buffer

				exitCode := runLintFix(
					context.Background(),
					invocation,
					&stdout,
					&stderr,
					newCLIFixRegistry(t, test.safety),
				)

				got, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if exitCode != ExitFindings ||
					stderr.Len() != 0 ||
					!strings.Contains(stdout.String(), "+++ " + path + "\n") ||
					!strings.Contains(stdout.String(), "+\tprimary()\n") ||
					!bytes.Equal(got, input) {
					t.Fatalf(
						"runLintFix(%s diff) exit = %d, stdout = %q, stderr = %q, source = %q",
						test.name,
						exitCode,
						stdout.String(),
						stderr.String(),
						got,
					)
				}
			},
		)
	}
}

func TestRunLintFixDiffOrdersChangedFilesByCanonicalPath(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	input := []byte("package sample\nfunc run(){target()}\n")
	firstPath := filepath.Join(root, "a.go")
	secondPath := filepath.Join(root, "z.go")
	for _, path := range []string{firstPath, secondPath} {
		if err := os.WriteFile(path, input, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := runLintFix(
		context.Background(),
		lintInvocation{
			fix: true,
			diff: true,
			paths: []string{secondPath, firstPath},
			reporter: glippyreport.Text,
		},
		&stdout,
		&stderr,
		newCLIFixRegistry(t, rules.FixSafe),
	)

	firstHeader := strings.Index(stdout.String(), "--- " + firstPath + ".orig\n")
	secondHeader := strings.Index(stdout.String(), "--- " + secondPath + ".orig\n")
	if exitCode != ExitFindings ||
		stderr.Len() != 0 ||
		firstHeader < 0 ||
		secondHeader <= firstHeader ||
		strings.Count(stdout.String(), "--- ") != 2 {
		t.Fatalf(
			"runLintFix(ordered diff) exit = %d, stdout = %q, stderr = %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	for _, path := range []string{firstPath, secondPath} {
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, input) {
			t.Fatalf("runLintFix(ordered diff) changed %q to %q", path, got)
		}
	}
}

func TestRunLintFixDiffReportsConflictsWithoutMutation(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "source.go")
	input := []byte("package sample\nfunc run(){target()}\n")
	if err := os.WriteFile(path, input, 0o600); err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(
		newCLIFixRule("first-fix", "first", rules.FixSafe),
		newCLIFixRule("second-fix", "second", rules.FixSafe),
	)
	if err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := runLintFix(
		context.Background(),
		lintInvocation{
			fix: true,
			diff: true,
			paths: []string{path},
			reporter: glippyreport.Text,
		},
		&stdout,
		&stderr,
		registry,
	)

	got, readErr := os.ReadFile(path)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if exitCode != ExitConflict ||
		stderr.Len() != 0 ||
		strings.Count(stdout.String(), "rejected fix[") != 2 ||
		!strings.Contains(stdout.String(), "/conflict]") ||
		!bytes.Equal(got, input) {
		t.Fatalf(
			"runLintFix(conflict diff) exit = %d, stdout = %q, stderr = %q, source = %q",
			exitCode,
			stdout.String(),
			stderr.String(),
			got,
		)
	}
}

func TestRunLintFixDiffReportsPostFixValidationFailureWithoutMutation(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "source.go")
	input := []byte("package sample\nfunc run(){target()}\n")
	if err := os.WriteFile(path, input, 0o600); err != nil {
		t.Fatal(err)
	}
	rule := cliPostFixFailureRule{
		cliFixRule: newCLIFixRule("fix-rule", "primary", rules.FixSafe),
	}
	registry, err := rules.NewRegistry(rule)
	if err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := runLintFix(
		context.Background(),
		lintInvocation{
			fix: true,
			diff: true,
			paths: []string{path},
			reporter: glippyreport.Text,
		},
		&stdout,
		&stderr,
		registry,
	)

	got, readErr := os.ReadFile(path)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if exitCode != ExitInternalError ||
		stdout.Len() != 0 ||
		!strings.Contains(stderr.String(), "post-fix analysis failed") ||
		!bytes.Equal(got, input) {
		t.Fatalf(
			"runLintFix(validation diff) exit = %d, stdout = %q, stderr = %q, source = %q",
			exitCode,
			stdout.String(),
			stderr.String(),
			got,
		)
	}
}

func TestCoordinateLintFixPreviewRetainsAppliedProvenanceForStaleSource(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "source.go")
	input := []byte("package sample\nfunc run(){target()}\n")
	if err := os.WriteFile(path, input, 0o600); err != nil {
		t.Fatal(err)
	}
	snapshot, err := filesystem.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	file, err := source.Load(path, input)
	if err != nil {
		t.Fatal(err)
	}
	registry := newCLIFixRegistry(t, rules.FixSafe)
	result, err := analysis.Run(
		context.Background(),
		file,
		registry,
		analysis.RunOptions{
			SourceGoVersion: "go1.26",
			Presets: []rules.Preset{rules.PresetCorrectness},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	selections, ambiguous := fixengine.Select(
		result.Diagnostics,
		fixengine.SelectionOptions{AllowSafe: true},
	)
	if len(ambiguous) != 0 {
		t.Fatalf("Select() ambiguous = %#v", ambiguous)
	}
	changed := []byte("package sample\nfunc run(){newer()}\n")
	if err := os.WriteFile(path, changed, 0o600); err != nil {
		t.Fatal(err)
	}

	transaction, err := coordinateLintFixPreview(
		snapshot,
		file,
		selections,
		fixengine.Options{Format: defaultFormatOptions},
	)

	if !errors.Is(err, filesystem.ErrStale) ||
		transaction.Status != fixengine.WriteNotPerformed ||
		len(transaction.Result.Applied) != 1 ||
		transaction.Result.Applied[0].RuleID != "fix-rule" {
		t.Fatalf("coordinateLintFixPreview() = %#v, %v", transaction, err)
	}
	got, readErr := os.ReadFile(path)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if !bytes.Equal(got, changed) {
		t.Fatalf("coordinateLintFixPreview() changed stale source to %q", got)
	}
}

func TestParseLintInvocationAcceptsIndependentFixModes(t *testing.T) {
	t.Parallel()

	invocation, valid := parseLintInvocation(
		[]string{"lint", "--fix", "--fix-suggestions", "--fix-unsafe", "source.go"},
	)

	if !valid ||
		!invocation.fix ||
		!invocation.fixSuggestions ||
		!invocation.fixUnsafe ||
		len(invocation.paths) != 1 ||
		invocation.paths[0] != "source.go" {
		t.Fatalf("parseLintInvocation() = %#v, %t", invocation, valid)
	}
}

func TestParseLintInvocationAcceptsFixDiffPreviewModes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		arguments []string
		wantSafe bool
		wantSuggestion bool
		wantUnsafe bool
	}{
		{
			name: "safe",
			arguments: []string{"lint", "--fix", "--diff", "source.go"},
			wantSafe: true,
		},
		{
			name: "suggestion",
			arguments: []string{"lint", "--fix-suggestions", "--diff", "source.go"},
			wantSuggestion: true,
		},
		{
			name: "unsafe",
			arguments: []string{"lint", "--fix-unsafe", "--diff", "source.go"},
			wantUnsafe: true,
		},
		{
			name: "composed",
			arguments: []string{
				"lint",
				"--fix",
				"--fix-suggestions",
				"--fix-unsafe",
				"--diff",
				"source.go",
			},
			wantSafe: true,
			wantSuggestion: true,
			wantUnsafe: true,
		},
	}
	for _, test := range tests {
		test := test
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()

				invocation, valid := parseLintInvocation(test.arguments)

				if !valid ||
					!invocation.diff ||
					invocation.fix != test.wantSafe ||
					invocation.fixSuggestions != test.wantSuggestion ||
					invocation.fixUnsafe != test.wantUnsafe ||
					len(invocation.paths) != 1 ||
					invocation.paths[0] != "source.go" {
					t.Fatalf(
						"parseLintInvocation() = %#v, %t",
						invocation,
						valid,
					)
				}
			},
		)
	}
}

func TestParseLintInvocationRejectsInvalidFixDiffPreviewModes(t *testing.T) {
	t.Parallel()

	tests := [][]string{
		{"lint", "--diff", "source.go"},
		{"lint", "--fix", "--diff", "--reporter=json", "source.go"},
		{"lint", "--fix", "--diff", "--reporter=github", "source.go"},
		{"lint", "--fix", "--diff", "--reporter=sarif", "source.go"},
		{"lint", "--fix", "--diff", "--generate-baseline=baseline.json", "source.go"},
	}
	for _, arguments := range tests {
		arguments := arguments
		t.Run(
			strings.Join(arguments[1:], "_"),
			func(t *testing.T) {
				t.Parallel()

				if invocation, valid := parseLintInvocation(arguments); valid {
					t.Fatalf(
						"parseLintInvocation(%q) = %#v, true",
						arguments,
						invocation,
					)
				}
			},
		)
	}
}

func TestRunLintExplicitFixModesUseFixReporter(t *testing.T) {
	t.Parallel()

	for _, flag := range []string{"--fix-suggestions", "--fix-unsafe"} {
		flag := flag
		t.Run(
			flag,
			func(t *testing.T) {
				t.Parallel()

				root := t.TempDir()
				writeSyntaxOnlyProductConfig(t, root)
				path := filepath.Join(root, "source.go")
				input := []byte("package sample\n")
				if err := os.WriteFile(path, input, 0o600); err != nil {
					t.Fatal(err)
				}
				var stdout bytes.Buffer
				var stderr bytes.Buffer

				exitCode := Run(
					[]string{"lint", flag, "--reporter=json", path},
					failingReader{},
					&stdout,
					&stderr,
				)

				if exitCode != ExitSuccess || stderr.Len() != 0 {
					t.Fatalf(
						"Run(lint %s) exit = %d, stderr = %q",
						flag,
						exitCode,
						stderr.String(),
					)
				}
				var result glippyreport.LintResult
				if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
					t.Fatalf(
						"decode lint %s JSON: %v; output = %q",
						flag,
						err,
						stdout.String(),
					)
				}
				if result.Mode != "fix" ||
					!result.Summary.Complete ||
					result.Outcome.ExitCode != ExitSuccess {
					t.Fatalf("Run(lint %s) result = %#v", flag, result)
				}
				if got, err := os.ReadFile(path);
					err != nil || !bytes.Equal(got, input) {
					t.Fatalf(
						"Run(lint %s) source = %q, error = %v",
						flag,
						got,
						err,
					)
				}
			},
		)
	}
}

func TestRunLintFixReportsAmbiguousEnabledAlternativesAndFixesTheRest(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	firstPath := filepath.Join(root, "a.go")
	firstInput := []byte("package sample\nfunc first(){firstTarget()}\n")
	if err := os.WriteFile(firstPath, firstInput, 0o600); err != nil {
		t.Fatal(err)
	}
	secondPath := filepath.Join(root, "z.go")
	secondInput := []byte("package sample\nfunc second(){secondTarget()}\n")
	if err := os.WriteFile(secondPath, secondInput, 0o600); err != nil {
		t.Fatal(err)
	}
	firstRule := newCLIFixRuleFor("first-fix", "firstTarget", "primary", rules.FixSafe)
	secondRule := cliAlternativeFixRule{
		cliFixRule: newCLIFixRuleFor(
			"second-fix",
			"secondTarget",
			"secondary",
			rules.FixSafe,
		),
		secondSafety: rules.FixSuggestion,
	}
	secondRule.metadata.Fixes = append(
		secondRule.metadata.Fixes,
		rules.FixMetadata{
			Name: "alternative",
			Description: "replace the target call with an alternative",
			Safety: rules.FixSuggestion,
		},
	)
	registry, err := rules.NewRegistry(firstRule, secondRule)
	if err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := runLintFix(
		context.Background(),
		lintInvocation{
			fix: true,
			fixSuggestions: true,
			paths: []string{firstPath, secondPath},
			reporter: glippyreport.Text,
		},
		&stdout,
		&stderr,
		registry,
	)

	wantRejections := []string{
		"rejected fix[second-fix/alternative/ambiguous]",
		"rejected fix[second-fix/rewrite/ambiguous]",
	}
	for _, want := range wantRejections {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("runLintFix(ambiguous) lacks %q", want)
		}
	}
	if exitCode != ExitFindings || stderr.Len() != 0 {
		t.Fatalf(
			"runLintFix(ambiguous) exit = %d, stdout = %q, stderr = %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	want := map[string]string{
		firstPath: "package sample\n\nfunc first() {\n\tprimary()\n}\n",
		secondPath: string(secondInput),
	}
	for path, input := range want {
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != input {
			t.Fatalf("runLintFix(ambiguous) %s = %q, want %q", path, got, input)
		}
	}
}

func TestRunLintFixReportsConflictsInJSONWithoutWriting(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	path := filepath.Join(root, "source.go")
	input := []byte("package sample\nfunc run(){target()}\n")
	if err := os.WriteFile(path, input, 0o600); err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(
		newCLIFixRule("first-fix", "first", rules.FixSafe),
		newCLIFixRule("second-fix", "second", rules.FixSafe),
	)
	if err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := runLintFix(
		context.Background(),
		lintInvocation{fix: true, paths: []string{path}, reporter: glippyreport.JSON},
		&stdout,
		&stderr,
		registry,
	)

	if exitCode != ExitConflict || stderr.Len() != 0 {
		t.Fatalf("runLintFix() exit = %d, stderr = %q", exitCode, stderr.String())
	}
	var result glippyreport.LintResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("decode lint fix JSON: %v; output = %q", err, stdout.String())
	}
	if result.Mode != "fix" ||
		result.Outcome.ExitCode != ExitConflict ||
		!result.Summary.Complete ||
		result.Summary.RejectedFixes != 2 ||
		len(result.Files) != 1 ||
		result.Files[0].Status != glippyreport.LintFileConflict ||
		len(result.RejectedFixes) != 2 {
		t.Fatalf("lint fix JSON = %#v", result)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, input) {
		t.Fatalf("runLintFix() changed conflicting source: %q", got)
	}
}

func TestRunLintFixReportsPostFormatAnalysisFailureAsInternalWithoutWriting(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	path := filepath.Join(root, "source.go")
	input := []byte("package sample\nfunc run(){target()}\n")
	if err := os.WriteFile(path, input, 0o600); err != nil {
		t.Fatal(err)
	}
	rule := cliPostFixFailureRule{
		cliFixRule: newCLIFixRule("fix-rule", "primary", rules.FixSafe),
	}
	registry, err := rules.NewRegistry(rule)
	if err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := runLintFix(
		context.Background(),
		lintInvocation{fix: true, paths: []string{path}, reporter: glippyreport.JSON},
		&stdout,
		&stderr,
		registry,
	)

	if exitCode != ExitInternalError || stderr.Len() != 0 {
		t.Fatalf("runLintFix() exit = %d, stderr = %q", exitCode, stderr.String())
	}
	var result glippyreport.LintResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("decode failed lint fix JSON: %v; output = %q", err, stdout.String())
	}
	if result.Summary.Complete ||
		result.Outcome.ExitCode != ExitInternalError ||
		len(result.Errors) != 1 ||
		!strings.Contains(result.Errors[0].Message, "post-fix analysis failed") {
		t.Fatalf("failed lint fix JSON = %#v", result)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, input) {
		t.Fatalf("runLintFix() changed source after analysis failure: %q", got)
	}
}

func TestRunLintFixDisclosesCompletedWritesWhenTextReportingFails(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	path := filepath.Join(root, "source.go")
	if err := os.WriteFile(
		path,
		[]byte("package sample\nfunc run(){target();other()}\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(
		newCLIFixRule("first-fix", "first", rules.FixSafe),
		newCLIFixRule("second-fix", "second", rules.FixSafe),
		newCLIFixRuleFor("independent-fix", "other", "independent", rules.FixSafe),
	)
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer

	exitCode := runLintFix(
		context.Background(),
		lintInvocation{fix: true, paths: []string{path}, reporter: glippyreport.Text},
		failingWriter{},
		&stderr,
		registry,
	)

	if exitCode != ExitFilesystemError ||
		!strings.Contains(stderr.String(), "files fixed before failure") ||
		!strings.Contains(stderr.String(), path) {
		t.Fatalf("runLintFix() exit = %d, stderr = %q", exitCode, stderr.String())
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), "independent()") {
		t.Fatalf("runLintFix() source = %q, want completed independent fix", got)
	}
}

func TestRunLintFixDisclosesCompletedWritesWhenJSONReportingFails(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	path := filepath.Join(root, "source.go")
	if err := os.WriteFile(path, []byte("package sample\nfunc run(){target()}\n"), 0o600);
		err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer

	exitCode := runLintFix(
		context.Background(),
		lintInvocation{fix: true, paths: []string{path}, reporter: glippyreport.JSON},
		failingWriter{},
		&stderr,
		newCLIFixRegistry(t, rules.FixSafe),
	)

	if exitCode != ExitFilesystemError ||
		!strings.Contains(stderr.String(), "write fix JSON report") ||
		!strings.Contains(stderr.String(), "files fixed before reporting failure") ||
		!strings.Contains(stderr.String(), path) {
		t.Fatalf("runLintFix() exit = %d, stderr = %q", exitCode, stderr.String())
	}
}

func TestRunLintFixJSONReportsConfirmedReplacement(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	path := filepath.Join(root, "source.go")
	if err := os.WriteFile(path, []byte("package sample\nfunc run(){target()}\n"), 0o600);
		err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := runLintFix(
		context.Background(),
		lintInvocation{fix: true, paths: []string{path}, reporter: glippyreport.JSON},
		&stdout,
		&stderr,
		newCLIFixRegistry(t, rules.FixSafe),
	)

	if exitCode != ExitSuccess || stderr.Len() != 0 {
		t.Fatalf("runLintFix() exit = %d, stderr = %q", exitCode, stderr.String())
	}
	var result glippyreport.LintResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("decode lint fix JSON: %v; output = %q", err, stdout.String())
	}
	if result.Mode != "fix" ||
		result.Outcome.ExitCode != ExitSuccess ||
		!result.Summary.Complete ||
		result.Summary.FixedFiles != 1 ||
		result.Summary.AppliedFixes != 1 ||
		len(result.Files) != 1 ||
		result.Files[0].Status != glippyreport.LintFileFixed ||
		result.Files[0].SourceDigest == result.Files[0].ResultDigest ||
		len(result.AppliedFixes) != 1 {
		t.Fatalf("lint fix JSON = %#v", result)
	}
}

func TestRunLintFixPrevalidatesEverySourceBeforeWriting(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/project\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	firstPath := filepath.Join(root, "a.go")
	firstInput := []byte("package sample\nfunc run(){target()}\n")
	if err := os.WriteFile(firstPath, firstInput, 0o600); err != nil {
		t.Fatal(err)
	}
	generatedPath := filepath.Join(root, "z.go")
	if err := os.WriteFile(
		generatedPath,
		[]byte(
			"// Code generated by fixture. DO NOT EDIT.\npackage sample\nfunc generated(){target()}\n",
		),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := runLintFix(
		context.Background(),
		lintInvocation{
			fix: true,
			paths: []string{generatedPath, firstPath},
			reporter: glippyreport.Text,
		},
		&stdout,
		&stderr,
		newCLIFixRegistry(t, rules.FixSafe),
	)

	if exitCode != ExitFilesystemError ||
		stdout.Len() != 0 ||
		!strings.Contains(stderr.String(), "refusing to fix generated file") {
		t.Fatalf(
			"runLintFix() exit = %d, stdout = %q, stderr = %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	got, err := os.ReadFile(firstPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, firstInput) {
		t.Fatalf("runLintFix() wrote earlier source before complete prevalidation: %q", got)
	}
}

func TestRunLintFixRefusesPathThroughSymlinkedDirectory(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/project\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	targetDirectory := t.TempDir()
	target := filepath.Join(targetDirectory, "source.go")
	input := []byte("package sample\nfunc run(){target()}\n")
	if err := os.WriteFile(target, input, 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "linked")
	if err := os.Symlink(targetDirectory, link); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(link, "source.go")
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := runLintFix(
		context.Background(),
		lintInvocation{fix: true, paths: []string{path}, reporter: glippyreport.Text},
		&stdout,
		&stderr,
		newCLIFixRegistry(t, rules.FixSafe),
	)

	if exitCode != ExitFilesystemError ||
		stdout.Len() != 0 ||
		!strings.Contains(stderr.String(), "refusing to fix symlink") {
		t.Fatalf(
			"runLintFix() exit = %d, stdout = %q, stderr = %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, input) {
		t.Fatalf("runLintFix() changed file through symlinked directory: %q", got)
	}
}

func TestRunLintFixCancellationReportsConfirmedWriteAndPendingFile(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/project\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	firstPath := filepath.Join(root, "a.go")
	secondPath := filepath.Join(root, "b.go")
	input := []byte("package sample\nfunc run(){target()}\n")
	for _, path := range []string{firstPath, secondPath} {
		if err := os.WriteFile(path, input, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	base, cancel := context.WithCancel(context.Background())
	ctx := &lintDiskChangeContext{
		Context: base,
		cancel: cancel,
		path: firstPath,
		needle: "primary()",
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := runLintFix(
		ctx,
		lintInvocation{fix: true, paths: []string{root}, reporter: glippyreport.JSON},
		&stdout,
		&stderr,
		newCLIFixRegistry(t, rules.FixSafe),
	)

	if exitCode != ExitCanceled || stderr.Len() != 0 {
		t.Fatalf("runLintFix() exit = %d, stderr = %q", exitCode, stderr.String())
	}
	var result glippyreport.LintResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("decode canceled lint fix JSON: %v; output = %q", err, stdout.String())
	}
	if result.Summary.Complete ||
		len(result.Files) != 2 ||
		result.Files[0].Status != glippyreport.LintFileFixed ||
		result.Files[1].Status != glippyreport.LintFilePending {
		t.Fatalf("canceled lint fix JSON = %#v", result)
	}
	first, err := os.ReadFile(firstPath)
	if err != nil {
		t.Fatal(err)
	}
	second, err := os.ReadFile(secondPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(first, []byte("primary()")) || !bytes.Equal(second, input) {
		t.Fatalf("canceled lint fix sources = first %q, second %q", first, second)
	}
}

func TestRecordLintFixTransactionKeepsOriginalResultAfterStaleWrite(t *testing.T) {
	t.Parallel()

	before, err := source.Load(
		"/project/source.go",
		[]byte("package sample\nfunc run(){target()}\n"),
	)
	if err != nil {
		t.Fatal(err)
	}
	after, err := source.Load(
		"/project/source.go",
		[]byte("package sample\n\nfunc run() {\n\tprimary()\n}\n"),
	)
	if err != nil {
		t.Fatal(err)
	}
	execution := lintFixExecution{
		file: before,
		resultFile: before,
		result: analysis.Result{Path: before.Path(), Digest: before.Digest()},
		outcome: glippyreport.LintFixOutcome{
			Path: before.Path(),
			SourceDigest: before.Digest(),
			Status: glippyreport.LintFilePending,
		},
	}
	transaction := fixengine.Transaction{
		Result: fixengine.Result{
			Applied: []fixengine.Applied{
				{
					RuleID: "fix-rule",
					FixName: "rewrite",
					Range: source.Range{Start: 26, End: 34},
				},
			},
			ImportChanges: []fixengine.ImportChange{
				{Action: fixengine.ImportRemove, Path: "fmt", Name: "fmt"},
			},
		},
		Status: fixengine.WriteNotPerformed,
	}

	recordLintFixTransaction(
		&execution,
		analysis.Result{Path: after.Path(), Digest: after.Digest()},
		after,
		transaction,
		filesystem.ErrStale,
	)

	if execution.result.Digest != before.Digest() ||
		execution.resultFile != before ||
		execution.outcome.Status != glippyreport.LintFileConflict ||
		len(execution.outcome.Applied) != 1 ||
		len(execution.outcome.Rejected) != 1 ||
		len(execution.outcome.ImportChanges) != 0 ||
		execution.outcome.Rejected[0].Reason != fixengine.RejectionStaleSource ||
		lintFixExitCode([]lintFixExecution{execution}) != ExitConflict {
		t.Fatalf("stale lint fix execution = %#v", execution)
	}
}

func TestLintFixFileStatusPreservesReplacementCertainty(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		transaction fixengine.Transaction
		want glippyreport.LintFileStatus
	}{
		{
			name: "completed",
			transaction: fixengine.Transaction{Status: fixengine.WriteCompleted},
			want: glippyreport.LintFileFixed,
		},
		{
			name: "possible",
			transaction: fixengine.Transaction{
				Status: fixengine.WritePossiblyCompleted,
			},
			want: glippyreport.LintFilePossiblyFixed,
		},
		{
			name: "conflict",
			transaction: fixengine.Transaction{
				Result: fixengine.Result{
					Rejected: []fixengine.Rejection{
						{Reason: fixengine.RejectionConflict},
					},
				},
			},
			want: glippyreport.LintFileConflict,
		},
		{
			name: "unchanged",
			transaction: fixengine.Transaction{Status: fixengine.WriteNotPerformed},
			want: glippyreport.LintFileUnchanged,
		},
	}
	for _, test := range tests {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()
				if got := lintFixFileStatus(test.transaction); got != test.want {
					t.Fatalf(
						"lintFixFileStatus() = %q, want %q",
						got,
						test.want,
					)
				}
			},
		)
	}
}

func TestReportLintFixJSONDisclosesCompletedWritesWhenResultConstructionFails(t *testing.T) {
	t.Parallel()

	file, err := source.Load("/project/source.go", []byte("package sample\n"))
	if err != nil {
		t.Fatal(err)
	}
	executions := []lintFixExecution{
		{
			file: file,
			resultFile: file,
			result: analysis.Result{Path: "/project/other.go", Digest: file.Digest()},
			outcome: glippyreport.LintFixOutcome{
				Path: file.Path(),
				SourceDigest: file.Digest(),
				Status: glippyreport.LintFileFixed,
			},
		},
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := reportLintFixJSON(&stdout, &stderr, ExitSuccess, true, executions, nil)

	if exitCode != ExitInternalError ||
		stdout.Len() != 0 ||
		!strings.Contains(stderr.String(), "files fixed before reporting failure") ||
		!strings.Contains(stderr.String(), file.Path()) {
		t.Fatalf(
			"reportLintFixJSON() exit = %d, stdout = %q, stderr = %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
}

func newCLISyntaxRegistry(t *testing.T) *rules.Registry {
	t.Helper()
	registry, err := rules.NewRegistry(
		cliSyntaxRule{
			metadata: rules.Metadata{
				ID: "call-rule",
				Summary: "reports calls",
				Documentation: "Reports calls that require review.",
				DefaultSeverity: rules.SeverityWarn,
				Presets: []rules.Preset{rules.PresetCorrectness},
				MinimumGoVersion: "1.22",
				Requirement: rules.RequireSyntax,
				NodeInterests: []rules.NodeKind{rules.NodeCallExpr},
				Categories: []rules.Category{rules.CategoryCorrectness},
				Examples: []rules.Example{
					{Incorrect: "target()", Correct: "reviewed()"},
				},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return registry
}

func newCLITypesRegistry(t *testing.T) *rules.Registry {
	return newCLITypesRegistryWithRuns(t, nil)
}

func newCLITypesFixRegistry(t *testing.T, replacement string) *rules.Registry {
	return newCLITypesFixRegistryWithRuns(t, replacement, nil)
}

func newCLITypesGeneratedFixRegistry(t *testing.T, replacement string) *rules.Registry {
	return newCLITypesFixRegistryWithOptions(t, replacement, nil, true)
}

func newCLITypesFixRegistryWithRuns(
	t *testing.T,
	replacement string,
	runs *atomic.Int64,
) *rules.Registry {
	return newCLITypesFixRegistryWithOptions(t, replacement, runs, false)
}

func newCLITypesFixRegistryWithOptions(
	t *testing.T,
	replacement string,
	runs *atomic.Int64,
	runOnGenerated bool,
) *rules.Registry {
	t.Helper()
	rule := cliTypesFixRule{
		target: "target",
		replacement: replacement,
		runs: runs,
		metadata: rules.Metadata{
			ID: "typed-fix",
			Summary: "replaces typed target calls",
			Documentation: "Replaces typed target calls with an admitted alternative.",
			DefaultSeverity: rules.SeverityWarn,
			Presets: []rules.Preset{rules.PresetCorrectness},
			MinimumGoVersion: "1.22",
			Requirement: rules.RequireTypes,
			RunOnGenerated: runOnGenerated,
			NodeInterests: []rules.NodeKind{rules.NodeCallExpr},
			Categories: []rules.Category{rules.CategoryCorrectness},
			Fixes: []rules.FixMetadata{
				{
					Name: "rewrite",
					Description: "replace the typed target call",
					Safety: rules.FixSafe,
				},
			},
			Examples: []rules.Example{
				{Incorrect: "target()", Correct: replacement + "()"},
			},
		},
	}
	registry, err := rules.NewRegistry(rule)
	if err != nil {
		t.Fatal(err)
	}
	return registry
}

func newCLIPackageStateFixRegistry(t *testing.T) *rules.Registry {
	t.Helper()
	registry, err := rules.NewRegistry(
		cliPackageStateFixRule{
			metadata: rules.Metadata{
				ID: "package-state-fix",
				Summary: "rewrites package state",
				Documentation: "Rewrites calls while the package gate is enabled.",
				DefaultSeverity: rules.SeverityWarn,
				Presets: []rules.Preset{rules.PresetCorrectness},
				MinimumGoVersion: "1.22",
				Requirement: rules.RequireTypes,
				NodeInterests: []rules.NodeKind{
					rules.NodeIdent,
					rules.NodeCallExpr,
				},
				Categories: []rules.Category{rules.CategoryCorrectness},
				Fixes: []rules.FixMetadata{
					{
						Name: "rewrite",
						Description: "rewrite while the package gate is enabled",
						Safety: rules.FixSafe,
					},
				},
				Examples: []rules.Example{
					{
						Incorrect: "const Gate = true",
						Correct: "const Gate = false",
					},
				},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return registry
}

func newCLIPackageEnablingFixRegistry(t *testing.T) *rules.Registry {
	t.Helper()
	registry, err := rules.NewRegistry(
		cliPackageEnablingFixRule{
			metadata: rules.Metadata{
				ID: "package-enabling-fix",
				Summary: "enables package findings",
				Documentation: "Enables a package state that requires another source review.",
				DefaultSeverity: rules.SeverityWarn,
				Presets: []rules.Preset{rules.PresetCorrectness},
				MinimumGoVersion: "1.22",
				Requirement: rules.RequireTypes,
				NodeInterests: []rules.NodeKind{
					rules.NodeIdent,
					rules.NodeCallExpr,
				},
				Categories: []rules.Category{rules.CategoryCorrectness},
				Fixes: []rules.FixMetadata{
					{
						Name: "enable",
						Description: "enable the package gate",
						Safety: rules.FixSafe,
					},
				},
				Examples: []rules.Example{
					{
						Incorrect: "const Gate = false",
						Correct: "const Gate = true",
					},
				},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return registry
}

func newCLITypesRegistryWithRuns(t *testing.T, runs *atomic.Int64) *rules.Registry {
	return newCLITypesRegistryWithHooks(t, runs, nil)
}

func newCLITypesRegistryWithHooks(
	t *testing.T,
	runs *atomic.Int64,
	cancel context.CancelFunc,
) *rules.Registry {
	t.Helper()
	registry, err := rules.NewRegistry(
		cliTypesRule{
			metadata: rules.Metadata{
				ID: "typed-call",
				Summary: "reports typed calls",
				Documentation: "Reports calls that require typed review.",
				DefaultSeverity: rules.SeverityWarn,
				Presets: []rules.Preset{rules.PresetCorrectness},
				MinimumGoVersion: "1.22",
				Requirement: rules.RequireTypes,
				NodeInterests: []rules.NodeKind{rules.NodeCallExpr},
				Categories: []rules.Category{rules.CategoryCorrectness},
				Examples: []rules.Example{
					{Incorrect: "target()", Correct: "reviewed()"},
				},
			},
			runs: runs,
			cancel: cancel,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return registry
}

func newCLIControlFlowRegistry(t *testing.T) *rules.Registry {
	t.Helper()
	registry, err := rules.NewRegistry(
		cliControlFlowRule{
			metadata: rules.Metadata{
				ID: "cfg-function",
				Summary: "reports functions",
				Documentation: "Reports functions that require control-flow review.",
				DefaultSeverity: rules.SeverityWarn,
				Presets: []rules.Preset{rules.PresetCorrectness},
				MinimumGoVersion: "1.22",
				Requirement: rules.RequireControlFlow,
				Categories: []rules.Category{rules.CategoryCorrectness},
				Examples: []rules.Example{
					{Incorrect: "func bad() {}", Correct: "func good() {}"},
				},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return registry
}

func newCLISSARegistry(t *testing.T) *rules.Registry {
	t.Helper()
	registry, err := rules.NewRegistry(
		cliSSARule{
			metadata: rules.Metadata{
				ID: "ssa-function",
				Summary: "reports SSA functions",
				Documentation: "Reports functions that require SSA review.",
				DefaultSeverity: rules.SeverityWarn,
				Presets: []rules.Preset{rules.PresetCorrectness},
				MinimumGoVersion: "1.22",
				Requirement: rules.RequireSSA,
				Categories: []rules.Category{rules.CategoryCorrectness},
				Examples: []rules.Example{
					{Incorrect: "func bad() {}", Correct: "func good() {}"},
				},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return registry
}

func newCLIFixRegistry(t *testing.T, safety rules.FixSafety) *rules.Registry {
	t.Helper()
	registry, err := rules.NewRegistry(newCLIFixRule("fix-rule", "primary", safety))
	if err != nil {
		t.Fatal(err)
	}
	return registry
}

func newCLIFixRule(ruleID, replacement string, safety rules.FixSafety) cliFixRule {
	return newCLIFixRuleFor(ruleID, "target", replacement, safety)
}

func newCLIFixRuleFor(ruleID, target, replacement string, safety rules.FixSafety) cliFixRule {
	return cliFixRule{
		target: target,
		replacement: replacement,
		metadata: rules.Metadata{
			ID: ruleID,
			Summary: "replaces target calls",
			Documentation: "Replaces target calls with an admitted alternative.",
			DefaultSeverity: rules.SeverityWarn,
			Presets: []rules.Preset{rules.PresetCorrectness},
			MinimumGoVersion: "1.22",
			Requirement: rules.RequireSyntax,
			NodeInterests: []rules.NodeKind{rules.NodeCallExpr},
			Categories: []rules.Category{rules.CategoryCorrectness},
			Fixes: []rules.FixMetadata{
				{
					Name: "rewrite",
					Description: "replace the target call",
					Safety: safety,
				},
			},
			Examples: []rules.Example{
				{Incorrect: "target()", Correct: replacement + "()"},
			},
		},
	}
}

func TestRunExposesStandardSelfAssignmentAnalyzer(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/selfassignment\n\ngo 1.26.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "sample.go")
	input := []byte(
		`package sample

func reset(value int) int {
    value = value
    return value
}

func replace(value, replacement int) int {
    value = replacement
    return value
}
`,
	)
	if err := os.WriteFile(path, input, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(root, ".glippy.toml"),
		[]byte("version = 1\n[lint]\npreset = \"correctness\"\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := Run(
		[]string{"lint", "--reporter=short", path},
		strings.NewReader(""),
		&stdout,
		&stderr,
	)
	want := path +
		":4:5: warn[self-assignment]: self-assignment of value\n" +
		"  help: for further information visit https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/assign\n" +
		"  fix[suggestion]: remove-self-assignment (apply with --fix-suggestions)\n" +
		whyLines(t, "self-assignment", false, 0) +
		levelLines(
			"self-assignment",
			"warn",
			"`lint.preset` through group `correctness`",
			filepath.Join(root, ".glippy.toml"),
		)
	if exitCode != ExitFindings || stdout.String() != want || stderr.Len() != 0 {
		t.Fatalf(
			"Run(lint self-assignment) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, input) {
		t.Fatalf("Run(lint self-assignment) mutated source: %q", got)
	}

	stdout.Reset()
	stderr.Reset()
	exitCode = Run(
		[]string{"explain", "self-assignment"},
		strings.NewReader(""),
		&stdout,
		&stderr,
	)
	for _, contract := range
		[]string{
			"self-assignment\n",
			"presets: correctness\n",
			"analysis tier: types\n",
			"generated files: excluded\n",
			"type-error packages: excluded\n",
			"remove-self-assignment [suggestion]",
		} {
		if !strings.Contains(stdout.String(), contract) {
			t.Fatalf(
				"Run(explain self-assignment) output does not contain %q:\n%s",
				contract,
				stdout.String(),
			)
		}
	}
	if exitCode != ExitSuccess || stderr.Len() != 0 {
		t.Fatalf(
			"Run(explain self-assignment) = exit %d, stderr %q",
			exitCode,
			stderr.String(),
		)
	}
}

func TestRunAppliesStandardSelfAssignmentSuggestionOnlyWhenRequested(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/selfassignmentfix\n\ngo 1.26.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "sample.go")
	if err := os.WriteFile(
		path,
		[]byte(
			"package sample\n\nfunc reset(value int) int {\n\tvalue = value\n\treturn value\n}\n",
		),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(root, ".glippy.toml"),
		[]byte("version = 1\n[lint]\npreset = \"correctness\"\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := Run(
		[]string{"lint", "--fix-suggestions", path},
		strings.NewReader(""),
		&stdout,
		&stderr,
	)
	if exitCode != ExitSuccess || stdout.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf(
			"Run(lint --fix-suggestions self-assignment) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	want := "package sample\n\nfunc reset(value int) int {\n\treturn value\n}\n"
	got, err := os.ReadFile(path)
	if err != nil || string(got) != want {
		t.Fatalf("fixed self-assignment source = %q, error = %v", got, err)
	}

	stdout.Reset()
	stderr.Reset()
	exitCode = Run(
		[]string{"lint", "--fix-suggestions", path},
		strings.NewReader(""),
		&stdout,
		&stderr,
	)
	second, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if exitCode != ExitSuccess ||
		stdout.Len() != 0 ||
		stderr.Len() != 0 ||
		!bytes.Equal(second, got) {
		t.Fatalf(
			"second self-assignment fix = exit %d, stdout %q, stderr %q, source %q",
			exitCode,
			stdout.String(),
			stderr.String(),
			second,
		)
	}
}

func TestRunBaselinesStandardSelfAssignmentDeterministically(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/selfassignmentbaseline\n\ngo 1.26.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "sample.go")
	if err := os.WriteFile(
		path,
		[]byte(
			"package sample\nfunc reset(value int) int { value = value; return value }\n",
		),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(root, ".glippy.toml")
	if err := os.WriteFile(
		configPath,
		[]byte("version = 1\n[lint]\npreset = \"correctness\"\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	baselinePath := filepath.Join(root, ".glippy-baseline.json")
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := Run(
		[]string{"lint", "--generate-baseline=.glippy-baseline.json", path},
		strings.NewReader(""),
		&stdout,
		&stderr,
	)
	if exitCode != ExitSuccess ||
		stdout.String() !=
			"glippy lint: wrote baseline " + baselinePath + " (1 diagnostics)\n" ||
		stderr.Len() != 0 {
		t.Fatalf(
			"Run(generate self-assignment baseline) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	baselineBytes, err := os.ReadFile(baselinePath)
	if err != nil || !bytes.Contains(baselineBytes, []byte(`"rule_id": "self-assignment"`)) {
		t.Fatalf("self-assignment baseline = %q, error = %v", baselineBytes, err)
	}
	if err := os.WriteFile(
		configPath,
		[]byte(
			"version = 1\n[lint]\npreset = \"correctness\"\n" +
				"[lint.baseline]\npath = \".glippy-baseline.json\"\n",
		),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}

	stdout.Reset()
	stderr.Reset()
	exitCode = Run([]string{"lint", path}, strings.NewReader(""), &stdout, &stderr)
	if exitCode != ExitSuccess || stdout.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf(
			"Run(lint baselined self-assignment) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
}

func TestRunBaselinesCorrectnessAnalyzerCatalogDeterministically(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/standardcatalogbaseline\n\ngo 1.26.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "sample.go")
	if err := os.WriteFile(
		path,
		[]byte(
			`package sample

import (
	"context"
	"net/http"
	"sync"
	"sync/atomic"
)

type state struct { lock sync.Mutex }
type reader interface { Read() }
type writer interface { Read(int) }

func copied(value *state) state { return *value }
func asserted(value reader) { _ = value.(writer) }
func canceled(parent context.Context) context.Context {
	child, _ := context.WithCancel(parent)
	return child
}
func fetched() error {
	response, err := http.Get("https://example.test")
	defer response.Body.Close()
	if err != nil { return err }
	return nil
}
func incremented(value *uint64) { *value = atomic.AddUint64(value, 1) }
func captured(values []int) {
	var value int
	for _, value = range values { go func() { _ = value }() }
}
`,
		),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(root, ".glippy.toml")
	if err := os.WriteFile(
		configPath,
		[]byte("version = 1\n[lint]\npreset = \"correctness\"\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	baselinePath := filepath.Join(root, ".glippy-baseline.json")
	generate := func() []byte {
		t.Helper()
		var stdout bytes.Buffer
		var stderr bytes.Buffer
		exitCode := Run(
			[]string{"lint", "--generate-baseline=.glippy-baseline.json", path},
			strings.NewReader(""),
			&stdout,
			&stderr,
		)
		if exitCode != ExitSuccess ||
			stdout.String() !=
				"glippy lint: wrote baseline " +
					baselinePath +
					" (6 diagnostics)\n" ||
			stderr.Len() != 0 {
			t.Fatalf(
				"Run(generate correctness catalog baseline) = exit %d, stdout %q, stderr %q",
				exitCode,
				stdout.String(),
				stderr.String(),
			)
		}
		encoded, err := os.ReadFile(baselinePath)
		if err != nil {
			t.Fatal(err)
		}
		return encoded
	}
	first := generate()
	second := generate()
	if !bytes.Equal(first, second) {
		t.Fatal("correctness analyzer baseline generation is not deterministic")
	}
	for _, ruleID := range
		[]string{
			"atomic-update-assignment",
			"context-cancel-leak",
			"copied-lock",
			"http-response-before-error",
			"impossible-type-assertion",
			"loop-capture",
		} {
		if !bytes.Contains(first, []byte(`"rule_id": "` + ruleID + `"`)) {
			t.Fatalf("correctness analyzer baseline omits %s: %q", ruleID, first)
		}
	}
	if err := os.WriteFile(
		configPath,
		[]byte(
			"version = 1\n[lint]\npreset = \"correctness\"\n" +
				"[lint.baseline]\npath = \".glippy-baseline.json\"\n",
		),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := Run([]string{"lint", path}, strings.NewReader(""), &stdout, &stderr)
	if exitCode != ExitSuccess || stdout.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf(
			"Run(lint baselined correctness catalog) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
}

func TestRunExposesCorrectnessAnalyzerCatalog(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		ruleID string
		message string
		needle string
		rangeLength int
		help string
		source string
	}{
		{
			name: "copied lock",
			ruleID: "copied-lock",
			message: "return copies lock value",
			needle: "*value",
			rangeLength: len("*value"),
			help: "https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/copylock",
			source: `package sample

import "sync"

type state struct { lock sync.Mutex }

func copyState(value *state) state {
	return *value
}

func shareState(value *state) *state {
	return value
}
`,
		},
		{
			name: "impossible type assertion",
			ruleID: "impossible-type-assertion",
			message: "impossible type assertion",
			needle: "writer)",
			rangeLength: len("writer"),
			help: "https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/ifaceassert",
			source: `package sample

type reader interface { Read() }
type writer interface { Read(int) }

func cast(value reader) {
	_ = value.(writer)
	_ = value.(reader)
}
`,
		},
		{
			name: "context cancel leak",
			ruleID: "context-cancel-leak",
			message: "should be called, not discarded",
			needle: "_ := context.WithCancel",
			rangeLength: 1,
			help: "https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/lostcancel",
			source: `package sample

import "context"

func derive(parent context.Context) context.Context {
	child, _ := context.WithCancel(parent)
	return child
}

func deriveSafely(parent context.Context) context.Context {
	child, cancel := context.WithCancel(parent)
	defer cancel()
	return child
}
`,
		},
		{
			name: "HTTP response before error",
			ruleID: "http-response-before-error",
			message: "using response before checking for errors",
			needle: "response.Body.Close",
			rangeLength: len("response"),
			help: "https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/httpresponse",
			source: `package sample

import "net/http"

func fetch() error {
	response, err := http.Get("https://example.test")
	defer response.Body.Close()
	if err != nil {
		return err
	}
	return nil
}

func fetchSafely() error {
	response, err := http.Get("https://example.test")
	if err != nil {
		return err
	}
	defer response.Body.Close()
	return nil
}
`,
		},
		{
			name: "atomic update assignment",
			ruleID: "atomic-update-assignment",
			message: "direct assignment to atomic value",
			needle: "*value = atomic.AddUint64",
			rangeLength: len("*value"),
			help: "https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/atomic",
			source: `package sample

import "sync/atomic"

func increment(value *uint64) {
	*value = atomic.AddUint64(value, 1)
}

func incrementSafely(value *uint64) {
	atomic.AddUint64(value, 1)
}
`,
		},
		{
			name: "loop capture",
			ruleID: "loop-capture",
			message: "loop variable value captured by func literal",
			needle: "value }()",
			rangeLength: len("value"),
			help: "declare the iteration variable in the loop or pass it as a closure argument",
			source: `package sample

func capture(values []int) {
	var value int
	for _, value = range values {
		go func() { _ = value }()
	}
}

func safe(values []int) {
	for _, value := range values {
		go func() { _ = value }()
	}
}
`,
		},
	}

	for _, test := range tests {
		test := test
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()

				root := t.TempDir()
				if err := os.WriteFile(
					filepath.Join(root, "go.mod"),
					[]byte("module example.com/standardcatalog\n\ngo 1.26.0\n"),
					0o600,
				);
					err != nil {
					t.Fatal(err)
				}
				path := filepath.Join(root, "sample.go")
				if err := os.WriteFile(path, []byte(test.source), 0o600);
					err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(
					filepath.Join(root, ".glippy.toml"),
					[]byte("version = 1\n[lint]\npreset = \"correctness\"\n"),
					0o600,
				);
					err != nil {
					t.Fatal(err)
				}

				var stdout bytes.Buffer
				var stderr bytes.Buffer
				exitCode := Run(
					[]string{"lint", "--reporter=json", path},
					strings.NewReader(""),
					&stdout,
					&stderr,
				)
				if exitCode != ExitFindings || stderr.Len() != 0 {
					t.Fatalf(
						"Run(lint %s) = exit %d, stdout %q, stderr %q",
						test.ruleID,
						exitCode,
						stdout.String(),
						stderr.String(),
					)
				}
				var result glippyreport.LintResult
				if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
					t.Fatalf(
						"decode %s JSON: %v; output = %q",
						test.ruleID,
						err,
						stdout.String(),
					)
				}
				if len(result.Diagnostics) != 1 {
					t.Fatalf(
						"%s diagnostics = %#v",
						test.ruleID,
						result.Diagnostics,
					)
				}
				diagnostic := result.Diagnostics[0]
				start := strings.Index(test.source, test.needle)
				if diagnostic.RuleID != test.ruleID ||
					diagnostic.Path != path ||
					!strings.Contains(diagnostic.Message, test.message) ||
					diagnostic.Help != test.help ||
					diagnostic.Range.Start != start ||
					diagnostic.Range.End != start + test.rangeLength {
					t.Fatalf("%s diagnostic = %#v", test.ruleID, diagnostic)
				}
			},
		)
	}
}

func TestRunExposesAndBaselinesAlmostSwapped(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	path := filepath.Join(root, "sample.go")
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/almostswappedcli\n\ngo 1.25.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	input := `package sample

func swap(left, right int) {
	left = right
	right = left
}
`
	if err := os.WriteFile(path, []byte(input), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(root, ".glippy.toml"),
		[]byte("version = 1\n[lint.rules]\nalmost-swapped = \"warn\"\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := Run(
		[]string{"lint", "--reporter=json", path},
		strings.NewReader(""),
		&stdout,
		&stderr,
	)
	if exitCode != ExitFindings || stderr.Len() != 0 {
		t.Fatalf(
			"Run(lint almost-swapped) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	var result glippyreport.LintResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Diagnostics) != 1 || result.Diagnostics[0].RuleID != "almost-swapped" {
		t.Fatalf("almost-swapped diagnostics = %#v", result.Diagnostics)
	}

	stdout.Reset()
	baselinePath := filepath.Join(root, ".glippy-baseline.json")
	exitCode = Run(
		[]string{"lint", "--generate-baseline=.glippy-baseline.json", path},
		strings.NewReader(""),
		&stdout,
		&stderr,
	)
	if exitCode != ExitSuccess ||
		stdout.String() !=
			"glippy lint: wrote baseline " + baselinePath + " (1 diagnostics)\n" ||
		stderr.Len() != 0 {
		t.Fatalf(
			"Run(baseline almost-swapped) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	baseline, err := os.ReadFile(baselinePath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(baseline, []byte(`"rule_id": "almost-swapped"`)) {
		t.Fatalf("almost-swapped baseline = %q", baseline)
	}
}

func TestRunExposesAndBaselinesComparisonCatalog(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	path := filepath.Join(root, "sample.go")
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/comparisoncatalogcli\n\ngo 1.25.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	input := `package sample

func checks(value uint8) (bool, bool, bool) {
	return value > 255, value&2 == 1, value == 1 && value == 2
}

func branch(value int) int {
	if value > 0 { return 1 } else if value > 10 { return 2 }
	return 0
}
`
	if err := os.WriteFile(path, []byte(input), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(root, ".glippy.toml"),
		[]byte(
			"version = 1\n[lint.rules]\n" +
				"bad-bit-mask = \"warn\"\n" +
				"contradictory-condition = \"warn\"\n" +
				"impossible-comparison = \"warn\"\n" +
				"subsumed-condition = \"warn\"\n",
		),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := Run(
		[]string{"lint", "--reporter=json", path},
		strings.NewReader(""),
		&stdout,
		&stderr,
	)
	if exitCode != ExitFindings || stderr.Len() != 0 {
		t.Fatalf(
			"Run(lint comparison catalog) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	var result glippyreport.LintResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"impossible-comparison",
		"bad-bit-mask",
		"contradictory-condition",
		"subsumed-condition",
	}
	got := make([]string, len(result.Diagnostics))
	for index, diagnostic := range result.Diagnostics {
		got[index] = diagnostic.RuleID
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("comparison catalog diagnostics = %q, want %q", got, want)
	}

	stdout.Reset()
	baselinePath := filepath.Join(root, ".glippy-baseline.json")
	exitCode = Run(
		[]string{"lint", "--generate-baseline=.glippy-baseline.json", path},
		strings.NewReader(""),
		&stdout,
		&stderr,
	)
	if exitCode != ExitSuccess ||
		stdout.String() !=
			"glippy lint: wrote baseline " + baselinePath + " (4 diagnostics)\n" ||
		stderr.Len() != 0 {
		t.Fatalf(
			"Run(baseline comparison catalog) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	baseline, err := os.ReadFile(baselinePath)
	if err != nil {
		t.Fatal(err)
	}
	for _, ruleID := range want {
		if !bytes.Contains(baseline, []byte(`"rule_id": "` + ruleID + `"`)) {
			t.Fatalf("comparison baseline omits %s: %q", ruleID, baseline)
		}
	}
}

func TestRunExposesAndBaselinesLoopAndErrorCatalog(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	path := filepath.Join(root, "sample.go")
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/looperrorcatalogcli\n\ngo 1.25.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	input := `package sample

type item struct { ready bool }
func fail() error { return nil }
func cleanup() {}

func run(values []item) {
	fail()
	for _, value := range values {
		value.ready = true
		defer cleanup()
	}
}
`
	if err := os.WriteFile(path, []byte(input), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(root, ".glippy.toml"),
		[]byte(
			"version = 1\n[lint.rules]\n" +
				"defer-in-loop = \"warn\"\n" +
				"discarded-error = \"warn\"\n" +
				"suspicious-range = \"warn\"\n",
		),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := Run(
		[]string{"lint", "--reporter=json", path},
		strings.NewReader(""),
		&stdout,
		&stderr,
	)
	if exitCode != ExitFindings || stderr.Len() != 0 {
		t.Fatalf(
			"Run(lint loop and error catalog) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	var result glippyreport.LintResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	want := []string{"discarded-error", "suspicious-range", "defer-in-loop"}
	got := make([]string, len(result.Diagnostics))
	for index, diagnostic := range result.Diagnostics {
		got[index] = diagnostic.RuleID
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("loop and error diagnostics = %q, want %q", got, want)
	}

	stdout.Reset()
	baselinePath := filepath.Join(root, ".glippy-baseline.json")
	exitCode = Run(
		[]string{"lint", "--generate-baseline=.glippy-baseline.json", path},
		strings.NewReader(""),
		&stdout,
		&stderr,
	)
	if exitCode != ExitSuccess ||
		stdout.String() !=
			"glippy lint: wrote baseline " + baselinePath + " (3 diagnostics)\n" ||
		stderr.Len() != 0 {
		t.Fatalf(
			"Run(baseline loop and error catalog) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	baseline, err := os.ReadFile(baselinePath)
	if err != nil {
		t.Fatal(err)
	}
	for _, ruleID := range want {
		if !bytes.Contains(baseline, []byte(`"rule_id": "` + ruleID + `"`)) {
			t.Fatalf("loop and error baseline omits %s: %q", ruleID, baseline)
		}
	}
}

func TestRunExposesAndBaselinesResourceAndLockCatalog(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	path := filepath.Join(root, "sample.go")
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/resourcelockcatalogcli\n\ngo 1.25.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	input := `package sample
import ("os"; "sync"; "time")
func run(mu *sync.Mutex) error {
	file, err := os.Open("input")
	if err != nil { return err }
	_ = file.Name()
	mu.Lock()
	time.Sleep(time.Second)
	mu.Unlock()
	return nil
}
`
	if err := os.WriteFile(path, []byte(input), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(root, ".glippy.toml"),
		[]byte(
			"version = 1\n[lint.rules]\n" +
				"lock-held-across-blocking-call = \"warn\"\n" +
				"resource-not-closed = \"warn\"\n",
		),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := Run(
		[]string{"lint", "--reporter=json", path},
		strings.NewReader(""),
		&stdout,
		&stderr,
	)
	if exitCode != ExitFindings || stderr.Len() != 0 {
		t.Fatalf(
			"Run(lint resource and lock catalog) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	var result glippyreport.LintResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	want := []string{"resource-not-closed", "lock-held-across-blocking-call"}
	got := make([]string, len(result.Diagnostics))
	for index, diagnostic := range result.Diagnostics {
		got[index] = diagnostic.RuleID
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("resource and lock diagnostics = %q, want %q", got, want)
	}

	stdout.Reset()
	baselinePath := filepath.Join(root, ".glippy-baseline.json")
	exitCode = Run(
		[]string{"lint", "--generate-baseline=.glippy-baseline.json", path},
		strings.NewReader(""),
		&stdout,
		&stderr,
	)
	if exitCode != ExitSuccess ||
		stdout.String() !=
			"glippy lint: wrote baseline " + baselinePath + " (2 diagnostics)\n" ||
		stderr.Len() != 0 {
		t.Fatalf(
			"Run(baseline resource and lock catalog) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	baseline, err := os.ReadFile(baselinePath)
	if err != nil {
		t.Fatal(err)
	}
	for _, ruleID := range want {
		if !bytes.Contains(baseline, []byte(`"rule_id": "` + ruleID + `"`)) {
			t.Fatalf("resource and lock baseline omits %s: %q", ruleID, baseline)
		}
	}
}

func TestRunExposesAndBaselinesExpandedStandardLibraryCatalog(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	path := filepath.Join(root, "sample.go")
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/stdlibexpansioncli\n\ngo 1.25.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	input := `package sample

import (
	"context"
	"errors"
	"net/http"
	"time"
)

func accept(context.Context) {}

func run(err error, header http.Header) {
	accept(nil)
	time.Sleep(1)
	time.Parse("2006-02-01", "2026-08-13")
	var target error
	errors.As(err, target)
	_ = header["content-type"]
}
`
	if err := os.WriteFile(path, []byte(input), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(root, ".glippy.toml"),
		[]byte(
			"version = 1\n[lint.rules]\n" +
				"errors-as-target = \"warn\"\n" +
				"http-canonical-header-key = \"warn\"\n" +
				"nil-context = \"warn\"\n" +
				"time-duration-unit = \"warn\"\n" +
				"time-layout = \"warn\"\n",
		),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := Run(
		[]string{"lint", "--reporter=json", path},
		strings.NewReader(""),
		&stdout,
		&stderr,
	)
	if exitCode != ExitFindings || stderr.Len() != 0 {
		t.Fatalf(
			"Run(lint expanded standard-library catalog) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	var result glippyreport.LintResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"nil-context",
		"time-duration-unit",
		"time-layout",
		"errors-as-target",
		"http-canonical-header-key",
	}
	got := make([]string, len(result.Diagnostics))
	for index, diagnostic := range result.Diagnostics {
		got[index] = diagnostic.RuleID
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("expanded standard-library diagnostics = %q, want %q", got, want)
	}

	stdout.Reset()
	baselinePath := filepath.Join(root, ".glippy-baseline.json")
	exitCode = Run(
		[]string{"lint", "--generate-baseline=.glippy-baseline.json", path},
		strings.NewReader(""),
		&stdout,
		&stderr,
	)
	if exitCode != ExitSuccess ||
		stdout.String() !=
			"glippy lint: wrote baseline " + baselinePath + " (5 diagnostics)\n" ||
		stderr.Len() != 0 {
		t.Fatalf(
			"Run(baseline expanded standard-library catalog) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	baseline, err := os.ReadFile(baselinePath)
	if err != nil {
		t.Fatal(err)
	}
	for _, ruleID := range want {
		if !bytes.Contains(baseline, []byte(`"rule_id": "` + ruleID + `"`)) {
			t.Fatalf(
				"expanded standard-library baseline omits %s: %q",
				ruleID,
				baseline,
			)
		}
	}
}

func TestRunAppliesTimeLayoutSuggestionOnlyWhenRequested(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/timelayoutfix\n\ngo 1.25.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "sample.go")
	input := []byte(
		"package sample\n\nimport \"time\"\n\nfunc parse(value string) (time.Time, error) {\n\treturn time.Parse(\"2006-02-01\", value)\n}\n",
	)
	if err := os.WriteFile(path, input, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(root, ".glippy.toml"),
		[]byte("version = 1\n[lint.rules]\ntime-layout = \"warn\"\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := Run([]string{"lint", "--fix", path}, strings.NewReader(""), &stdout, &stderr)
	unchanged, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if exitCode != ExitFindings ||
		!bytes.Contains(
			stdout.Bytes(),
			[]byte("fix[suggestion]: correct-reference-layout"),
		) ||
		stderr.Len() != 0 ||
		!bytes.Equal(unchanged, input) {
		t.Fatalf(
			"Run(lint --fix time-layout) = exit %d, stdout %q, stderr %q, source %q",
			exitCode,
			stdout.String(),
			stderr.String(),
			unchanged,
		)
	}

	stdout.Reset()
	stderr.Reset()
	exitCode = Run(
		[]string{"lint", "--fix-suggestions", path},
		strings.NewReader(""),
		&stdout,
		&stderr,
	)
	if exitCode != ExitSuccess || stdout.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf(
			"Run(lint --fix-suggestions time-layout) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	want := bytes.Replace(input, []byte("2006-02-01"), []byte("2006-01-02"), 1)
	fixed, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(fixed, want) {
		t.Fatalf("fixed time-layout source = %q, error = %v", fixed, err)
	}

	stdout.Reset()
	stderr.Reset()
	exitCode = Run(
		[]string{"lint", "--fix-suggestions", path},
		strings.NewReader(""),
		&stdout,
		&stderr,
	)
	second, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if exitCode != ExitSuccess ||
		stdout.Len() != 0 ||
		stderr.Len() != 0 ||
		!bytes.Equal(second, fixed) {
		t.Fatalf(
			"second time-layout fix = exit %d, stdout %q, stderr %q, source %q",
			exitCode,
			stdout.String(),
			stderr.String(),
			second,
		)
	}
}

func TestRunConfiguresNilContextTestFilePolicy(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/nilcontextcli\n\ngo 1.25.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "sample_test.go")
	input := []byte(
		"package sample\n\nimport (\"context\"; \"testing\")\n\nfunc accept(context.Context) {}\nfunc TestNil(t *testing.T) { accept(nil) }\n",
	)
	if err := os.WriteFile(path, input, 0o600); err != nil {
		t.Fatal(err)
	}
	configurationPath := filepath.Join(root, ".glippy.toml")
	if err := os.WriteFile(
		configurationPath,
		[]byte(
			"version = 1\n" +
				"[lint.rules]\n" +
				"nil-context = \"warn\"\n" +
				"[lint.rule-options.nil-context]\n" +
				"include-tests = true\n",
		),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := Run(
		[]string{"lint", "--reporter=json", path},
		strings.NewReader(""),
		&stdout,
		&stderr,
	)
	if exitCode != ExitFindings || stderr.Len() != 0 {
		t.Fatalf(
			"Run(lint configured nil-context tests) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	var result glippyreport.LintResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Diagnostics) != 1 || result.Diagnostics[0].RuleID != "nil-context" {
		t.Fatalf("configured nil-context diagnostics = %#v", result.Diagnostics)
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, input) {
		t.Fatalf("configured nil-context lint changed source %q, error = %v", got, err)
	}
}

func writeSyntaxOnlyProductConfig(t *testing.T, root string) {
	t.Helper()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/syntaxfixture\n\ngo 1.26.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(root, ".glippy.toml"),
		[]byte("version = 1\n[lint.rules]\n" + syntaxOnlyProductRuleOverrides(t)),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
}

func syntaxOnlyProductRuleOverrides(t *testing.T) string {
	t.Helper()
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	selection, err := registry.ResolveOptions(
		rules.ResolveOptions{
			Presets: []rules.Preset{rules.PresetCorrectness},
			SourceGoVersion: "go1.26",
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	var overrides strings.Builder
	for _, selected := range selection {
		if selected.Requirement <= rules.RequireSyntax {
			continue
		}
		overrides.WriteString(selected.ID)
		overrides.WriteString(" = \"off\"\n")
	}
	return overrides.String()
}

func TestRunLintStatsJSONKeepsDiagnosticsAndStatisticsSeparate(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/stats\n\ngo 1.26.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "sample.go")
	if err := os.WriteFile(
		path,
		[]byte(
			`package sample
func choose(value bool) int {
	if value {
		return 1
	} else {
		return 1
	}
}
`,
		),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := Run(
		[]string{
			"lint",
			"--only=identical-branches",
			"--reporter=json",
			"--stats=json",
			path,
		},
		strings.NewReader(""),
		&stdout,
		&stderr,
	)
	if exitCode != ExitFindings {
		t.Fatalf(
			"Run(lint --stats=json) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	var diagnostics glippyreport.LintResult
	if err := json.Unmarshal(stdout.Bytes(), &diagnostics); err != nil {
		t.Fatalf("decode diagnostic JSON %q: %v", stdout.String(), err)
	}
	if diagnostics.SchemaVersion != 1 ||
		diagnostics.Command != "lint" ||
		len(diagnostics.Diagnostics) != 1 ||
		diagnostics.Diagnostics[0].RuleID != "identical-branches" {
		t.Fatalf("diagnostic JSON = %#v", diagnostics)
	}
	var statistics map[string]any
	if err := json.Unmarshal(stderr.Bytes(), &statistics); err != nil {
		t.Fatalf("decode stats JSON %q: %v", stderr.String(), err)
	}
	if statistics["schema_version"] != float64(1) ||
		statistics["command"] != "lint" ||
		statistics["maximum_tier"] != "syntax" ||
		statistics["files"] != float64(1) {
		t.Fatalf("stats JSON = %#v", statistics)
	}
	rules_, ok := statistics["rules"].([]any)
	if !ok || len(rules_) != 1 {
		t.Fatalf("stats rules = %#v", statistics["rules"])
	}
	rule, ok := rules_[0].(map[string]any)
	if !ok ||
		rule["id"] != "identical-branches" ||
		rule["tier"] != "syntax" ||
		rule["findings"] != float64(1) ||
		rule["calls"].(float64) == 0 {
		t.Fatalf("stats rule = %#v", rules_[0])
	}
	phases, ok := statistics["phases"].([]any)
	if !ok || len(phases) != 2 {
		t.Fatalf("stats phases = %#v", statistics["phases"])
	}
	dependencySyntax, ok := statistics["dependency_syntax"].(map[string]any)
	if !ok {
		t.Fatalf("dependency syntax stats = %#v", statistics["dependency_syntax"])
	}
	reasons, ok := dependencySyntax["reasons"].([]any)
	if !ok || len(reasons) != 0 {
		t.Fatalf("dependency syntax reasons = %#v", dependencySyntax["reasons"])
	}
}

func TestRunLintStatsRejectsMutatingAndAmbiguousModes(t *testing.T) {
	t.Parallel()

	for _, arguments := range
		[][]string{
			{"lint", "--stats", "--fix", "source.go"},
			{"lint", "--stats=json", "--diff", "--fix", "source.go"},
			{"lint", "--stats", "--generate-baseline=baseline.json", "source.go"},
			{"lint", "--stats", "--stats=json", "source.go"},
			{"lint", "--stats=xml", "source.go"},
		} {
		arguments := arguments
		t.Run(
			strings.Join(arguments[1:], "_"),
			func(t *testing.T) {
				t.Parallel()
				var stdout bytes.Buffer
				var stderr bytes.Buffer
				exitCode := Run(arguments, strings.NewReader(""), &stdout, &stderr)
				if exitCode != ExitInvalidInvocation ||
					stdout.Len() != 0 ||
					stderr.String() != lintUsage {
					t.Fatalf(
						"Run(%q) = exit %d, stdout %q, stderr %q",
						arguments,
						exitCode,
						stdout.String(),
						stderr.String(),
					)
				}
			},
		)
	}
}

func TestRunLintUsesConfiguredNoReturnContract(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/project\n\ngo 1.26.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "project.go")
	if err := os.WriteFile(
		path,
		[]byte(
			"package project\n\nfunc stop() {}\nfunc run() {\n\tstop()\n\tprintln(\"unreachable\")\n}\n",
		),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(root, ".glippy-contracts.toml"),
		[]byte(
			"version = 1\n[[functions]]\nsymbol = \"example.com/project.stop\"\nnoreturn = true\n",
		),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(root, config.Filename),
		[]byte(
			"version = 1\n[analysis]\ncontract-files = [\".glippy-contracts.toml\"]\n[lint]\npresets = []\n[lint.rules]\nunreachable-code = \"warn\"\n",
		),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := Run(
		[]string{"lint", "--reporter=short", path},
		strings.NewReader(""),
		&stdout,
		&stderr,
	)
	if exitCode != ExitFindings ||
		stderr.Len() != 0 ||
		!strings.Contains(stdout.String(), "warn[unreachable-code]: unreachable code") {
		t.Fatalf(
			"Run(lint configured noreturn) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
}

func TestRunLintUsesConfiguredMustUseContract(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/project\n\ngo 1.26.0\n",
	)
	path := filepath.Join(root, "project.go")
	input := "package project\n\nfunc required() string { return \"token\" }\nfunc run() { required() }\n"
	writeChangedCLIFile(t, path, input)
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy-contracts.toml"),
		"version = 1\n[[functions]]\nsymbol = \"example.com/project.required\"\nmust-use = [0]\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, config.Filename),
		"version = 1\n[analysis]\ncontract-files = [\".glippy-contracts.toml\"]\n[lint]\npresets = []\n[lint.rules]\nmust-use-result = \"warn\"\n",
	)
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := Run(
		[]string{"lint", "--reporter=short", path},
		strings.NewReader(""),
		&stdout,
		&stderr,
	)
	if exitCode != ExitFindings ||
		stderr.Len() != 0 ||
		!strings.Contains(
			stdout.String(),
			"warn[must-use-result]: project contract requires result 0",
		) {
		t.Fatalf(
			"Run(lint configured must-use) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != input {
		t.Fatalf("configured must-use lint mutated source: %q", got)
	}
}

func TestRunLintKeepsProjectContractsSyntaxOnlyUntilAnEffectConsumerNeedsThem(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/project\n\ngo 1.26.0\n",
	)
	path := filepath.Join(root, "project.go")
	writeChangedCLIFile(
		t,
		path,
		"package project\n\nfunc Open() error { return nil }\nfunc run(ok bool) { if ok {} else if ok {} }\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy-contracts.toml"),
		"version = 1\n[[functions]]\nsymbol = \"example.com/project.Open\"\nmust-use = [1]\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, config.Filename),
		"version = 1\n[analysis]\ncontract-files = [\".glippy-contracts.toml\"]\n[lint]\npresets = []\n[lint.rules]\nduplicate-condition = \"warn\"\n",
	)
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := Run(
		[]string{"lint", "--reporter=short", path},
		strings.NewReader(""),
		&stdout,
		&stderr,
	)
	if exitCode != ExitFindings ||
		stderr.Len() != 0 ||
		!strings.Contains(stdout.String(), "warn[duplicate-condition]") {
		t.Fatalf(
			"Run(lint syntax contract) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
}

func TestRunLintFixReportsAmbiguousSuggestionsWithoutFailing(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/sample\n\ngo 1.26.0\n",
	)
	path := filepath.Join(root, "sample.go")
	input := "package sample\n\nfunc Convert(n int) string { return string(n) }\n"
	writeChangedCLIFile(t, path, input)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	for _, diff := range []bool{false, true} {
		var stdout bytes.Buffer
		var stderr bytes.Buffer
		exitCode := runLintFix(
			context.Background(),
			lintInvocation{
				fixSuggestions: true,
				diff: diff,
				only: []string{"suspicious-string-conversion"},
				paths: []string{filepath.Join(root, "...")},
				reporter: glippyreport.Text,
			},
			&stdout,
			&stderr,
			registry,
		)
		for _, name := range []string{"format-code-point", "format-number-decimal"} {
			want := "rejected fix[suspicious-string-conversion/" +
				name +
				"/ambiguous]: " +
				"the diagnostic offers several enabled fixes (format-code-point, format-number-decimal), " +
				"so none is applied; apply one by hand or through an editor code action"
			if !strings.Contains(stdout.String(), want) {
				t.Errorf("runLintFix(diff %t) lacks %q", diff, want)
			}
		}
		if exitCode != ExitFindings || stderr.Len() != 0 {
			t.Fatalf(
				"runLintFix(diff %t) exit = %d, stdout = %q, stderr = %q",
				diff,
				exitCode,
				stdout.String(),
				stderr.String(),
			)
		}
		if got, err := os.ReadFile(path); err != nil || string(got) != input {
			t.Fatalf("runLintFix(diff %t) source = %q, error = %v", diff, got, err)
		}
	}
}

func TestRunLintFixReportsAmbiguousSuggestionsInJSON(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/sample\n\ngo 1.26.0\n",
	)
	path := filepath.Join(root, "sample.go")
	writeChangedCLIFile(
		t,
		path,
		"package sample\n\nfunc Convert(n int) string { return string(n) }\n",
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := runLintFix(
		context.Background(),
		lintInvocation{
			fixSuggestions: true,
			only: []string{"suspicious-string-conversion"},
			paths: []string{filepath.Join(root, "...")},
			reporter: glippyreport.JSON,
		},
		&stdout,
		&stderr,
		registry,
	)
	var report glippyreport.LintResult
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf(
			"decode report: %v; stdout = %q, stderr = %q",
			err,
			stdout.String(),
			stderr.String(),
		)
	}
	if exitCode != ExitFindings ||
		len(report.RejectedFixes) != 2 ||
		report.Summary.RejectedFixes != 2 ||
		len(report.Files) != 1 ||
		report.Files[0].Status != glippyreport.LintFileUnchanged {
		t.Fatalf("runLintFix(JSON) exit = %d, report = %#v", exitCode, report)
	}
	for index, name := range []string{"format-code-point", "format-number-decimal"} {
		rejected := report.RejectedFixes[index]
		if rejected.FixName != name || rejected.Reason != fixengine.RejectionAmbiguous {
			t.Fatalf("runLintFix(JSON) rejected[%d] = %#v", index, rejected)
		}
	}
}

func TestRunLintFixAppliesOneFixAndReportsAnAmbiguousOneInTheSameFile(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	path := filepath.Join(root, "a.go")
	if err := os.WriteFile(
		path,
		[]byte("package sample\nfunc run(){firstTarget();secondTarget()}\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	firstRule := newCLIFixRuleFor("first-fix", "firstTarget", "primary", rules.FixSafe)
	secondRule := cliAlternativeFixRule{
		cliFixRule: newCLIFixRuleFor(
			"second-fix",
			"secondTarget",
			"secondary",
			rules.FixSafe,
		),
		secondSafety: rules.FixSuggestion,
	}
	secondRule.metadata.Fixes = append(
		secondRule.metadata.Fixes,
		rules.FixMetadata{
			Name: "alternative",
			Description: "replace the target call with an alternative",
			Safety: rules.FixSuggestion,
		},
	)
	registry, err := rules.NewRegistry(firstRule, secondRule)
	if err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := runLintFix(
		context.Background(),
		lintInvocation{
			fix: true,
			fixSuggestions: true,
			paths: []string{path},
			reporter: glippyreport.JSON,
		},
		&stdout,
		&stderr,
		registry,
	)
	var report glippyreport.LintResult
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf(
			"decode report: %v; stdout = %q, stderr = %q",
			err,
			stdout.String(),
			stderr.String(),
		)
	}
	if exitCode != ExitFindings ||
		len(report.AppliedFixes) != 1 ||
		report.AppliedFixes[0].RuleID != "first-fix" ||
		len(report.RejectedFixes) != 2 ||
		len(report.Files) != 1 ||
		report.Files[0].Status != glippyreport.LintFileFixed {
		t.Fatalf("runLintFix(mixed) exit = %d, report = %#v", exitCode, report)
	}
	for _, rejected := range report.RejectedFixes {
		if rejected.RuleID != "second-fix" ||
			rejected.Reason != fixengine.RejectionAmbiguous {
			t.Fatalf("runLintFix(mixed) rejected = %#v", rejected)
		}
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := "package sample\n\nfunc run() {\n\tprimary()\n\tsecondTarget()\n}\n"
	if string(got) != want {
		t.Fatalf("runLintFix(mixed) source = %q, want %q", got, want)
	}
}

func TestRunLintWholeRunCacheFollowsPackageLayoutListings(t *testing.T) {
	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/layout\n\ngo 1.26.0\n",
	)
	configurationPath := filepath.Join(root, ".glippy.toml")
	writeChangedCLIFile(
		t,
		configurationPath,
		"version = 1\n[lint]\npresets = [\"suspicious\"]\n\n[lint.rules]\n" +
			"\"architecture/package-layout\" = \"warn\"\n\"dot-import\" = \"warn\"\n\n" +
			"[[lint.policy.package-layouts]]\npattern = \"example.com/layout/{package}\"\n" +
			"required-subpackages = [\"domain\"]\n\n[cache]\nenabled = true\n",
	)
	if err := os.MkdirAll(filepath.Join(root, "orders"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeChangedCLIFile(
		t,
		filepath.Join(root, "orders", "orders.go"),
		"package orders\n\nimport . \"strings\"\n\n" +
			"func Same(s string) bool { return ToUpper(s) != \"\" && s == s }\n\n" +
			"//glippy:ignore identical-operands -- kept on purpose\n" +
			"func Kept(s string) bool { return s != s }\n",
	)
	old := time.Now().Add(-time.Hour)
	if err := filepath.WalkDir(
		root,
		func(path string, _ os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			return os.Chtimes(path, old, old)
		},
	);
		err != nil {
		t.Fatal(err)
	}
	t.Setenv("GLIPPY_CACHE_DIR", filepath.Join(t.TempDir(), "analysis-cache"))
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	lint := func() (string, glippyreport.LintStatistics) {
		t.Helper()
		var stdout bytes.Buffer
		var stderr bytes.Buffer
		runLintCheck(
			context.Background(),
			lintInvocation{
				configPath: configurationPath,
				paths: []string{filepath.Join(root, "...")},
				reporter: glippyreport.Short,
				statistics: lintStatisticsJSON,
			},
			&stdout,
			&stderr,
			registry,
		)
		var statistics glippyreport.LintStatistics
		if err := json.Unmarshal(stderr.Bytes(), &statistics); err != nil {
			t.Fatalf("decode statistics: %v; stderr %q", err, stderr.String())
		}
		return stdout.String(), statistics
	}
	// A restored run lists the package graph and loads nothing else.
	restored := func(statistics glippyreport.LintStatistics) bool {
		for _, phase := range statistics.Phases {
			if phase.Name == "package-loading" {
				return phase.Metric.Calls == 1
			}
		}
		return false
	}
	missing, _ := lint()
	// The restored run must keep type-checked findings, dot imports and
	// suppressions, not only the layout finding.
	for _, want := range
		[]string{"domain", "[dot-import]", "orders.go:5:", "[identical-operands]"} {
		if !strings.Contains(missing, want) {
			t.Fatalf("cold output = %q, want %q", missing, want)
		}
	}
	if strings.Contains(missing, "orders.go:8:") {
		t.Fatalf("cold output = %q, want the suppressed finding left out", missing)
	}
	if output, statistics := lint(); output != missing || !restored(statistics) {
		t.Fatalf("warm output = %q, cache = %#v", output, statistics.Cache)
	}
	// A new subdirectory changes the listing package-layout read, with no Go
	// source changed: the run reruns instead of restoring the old finding.
	domain := filepath.Join(root, "orders", "domain")
	if err := os.Mkdir(domain, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(root, "orders"), old, old); err != nil {
		t.Fatal(err)
	}
	present, _ := lint()
	if present == missing || strings.Contains(present, "domain") {
		t.Fatalf("output with the subpackage = %q, want the finding gone", present)
	}
	// That result is cached under its own listing.
	if output, statistics := lint(); output != present || !restored(statistics) {
		t.Fatalf(
			"warm output with the subpackage = %q, cache = %#v",
			output,
			statistics.Cache,
		)
	}
	// Removing it again restores the first result from the cache.
	if err := os.Remove(domain); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(root, "orders"), old, old); err != nil {
		t.Fatal(err)
	}
	if output, statistics := lint(); output != missing || !restored(statistics) {
		t.Fatalf("output after removing it = %q, cache = %#v", output, statistics.Cache)
	}
}

func TestRunLintReusedRootsFollowTheirPackageLayoutListings(t *testing.T) {
	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/layout\n\ngo 1.26.0\n",
	)
	configurationPath := filepath.Join(root, ".glippy.toml")
	configuration := "version = 1\n[lint]\npresets = []\n\n[lint.rules]\n" +
		"\"architecture/package-layout\" = \"warn\"\n\n" +
		"[[lint.policy.package-layouts]]\npattern = \"example.com/layout/{package}\"\n" +
		"required-subpackages = [\"domain\"]\n"
	writeChangedCLIFile(t, configurationPath, configuration + "\n[cache]\nenabled = true\n")
	names := []string{"billing", "catalog", "orders", "users"}
	write := func(name, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(root, name), 0o755); err != nil {
			t.Fatal(err)
		}
		writeChangedCLIFile(
			t,
			filepath.Join(root, name, name + ".go"),
			"package " + name + "\n\n" + body,
		)
	}
	for _, name := range names {
		write(name, "const Value = 1\n")
	}
	old := time.Now().Add(-time.Hour)
	backdate := func() {
		t.Helper()
		if err := filepath.WalkDir(
			root,
			func(path string, _ os.DirEntry, err error) error {
				if err != nil {
					return err
				}
				return os.Chtimes(path, old, old)
			},
		);
			err != nil {
			t.Fatal(err)
		}
	}
	backdate()
	t.Setenv("GLIPPY_CACHE_DIR", filepath.Join(t.TempDir(), "analysis-cache"))
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	// The notes name the configuration file, which differs between the
	// cached and uncached runs.
	withoutNotes := func(output string) string {
		var kept []string
		for _, line := range strings.Split(output, "\n") {
			if !strings.Contains(line, ".toml") {
				kept = append(kept, line)
			}
		}
		return strings.Join(kept, "\n")
	}
	lint := func(path string) (string, glippyreport.LintStatistics) {
		t.Helper()
		var stdout bytes.Buffer
		var stderr bytes.Buffer
		runLintCheck(
			context.Background(),
			lintInvocation{
				configPath: path,
				paths: []string{filepath.Join(root, "...")},
				reporter: glippyreport.Short,
				statistics: lintStatisticsJSON,
			},
			&stdout,
			&stderr,
			registry,
		)
		var statistics glippyreport.LintStatistics
		if err := json.Unmarshal(stderr.Bytes(), &statistics); err != nil {
			t.Fatalf("decode statistics: %v; stderr %q", err, stderr.String())
		}
		return withoutNotes(stdout.String()), statistics
	}
	uncachedPath := filepath.Join(t.TempDir(), "uncached.toml")
	writeChangedCLIFile(t, uncachedPath, configuration)
	fresh := func() string {
		t.Helper()
		output, _ := lint(uncachedPath)
		return output
	}
	lint(configurationPath)
	// An edit of orders reuses the other roots, with their findings.
	write("orders", "const Value = 2\n")
	backdate()
	output, statistics := lint(configurationPath)
	// The whole run and orders miss; a run that fell back to analyzing
	// every root would miss the whole run twice.
	if output != fresh() ||
		statistics.Cache.Hits != 3 ||
		statistics.Cache.Misses != 2 ||
		strings.Count(output, "domain") != 4 {
		t.Fatalf("after editing orders: output %q, cache %#v", output, statistics.Cache)
	}
	// A reused root whose directory changed is a miss and runs again.
	if err := os.Mkdir(filepath.Join(root, "users", "domain"), 0o755); err != nil {
		t.Fatal(err)
	}
	write("orders", "const Value = 3\n")
	backdate()
	output, statistics = lint(configurationPath)
	if output != fresh() ||
		statistics.Cache.Hits != 2 ||
		statistics.Cache.Misses != 3 ||
		strings.Count(output, "domain") != 3 {
		t.Fatalf(
			"after adding users/domain: output %q, cache %#v",
			output,
			statistics.Cache,
		)
	}
	// Its new entry is found under the new listing.
	write("orders", "const Value = 4\n")
	backdate()
	output, statistics = lint(configurationPath)
	if output != fresh() || statistics.Cache.Hits != 3 || statistics.Cache.Misses != 2 {
		t.Fatalf(
			"after editing orders again: output %q, cache %#v",
			output,
			statistics.Cache,
		)
	}
}

// TestRunLintReusedRootsFollowANewSetOfPackageLayoutListings covers a
// layout that matches a directory with no Go files: its packages read its
// listing and pass over earlier siblings, so a directory added there
// changes which directories they read. The next edit elsewhere must find
// them again under the new set.
func TestRunLintReusedRootsFollowANewSetOfPackageLayoutListings(t *testing.T) {
	for _, added := range []bool{true, false} {
		t.Run(
			map[bool]string{true: "added", false: "removed"}[added],
			func(t *testing.T) {
				testReusedRootsFollowANewSetOfListings(t, added)
			},
		)
	}
}

func testReusedRootsFollowANewSetOfListings(t *testing.T, added bool) {
	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/tree\n\ngo 1.26.0\n",
	)
	configuration := "version = 1\n[lint]\npresets = []\n\n[lint.rules]\n" +
		"\"architecture/package-layout\" = \"warn\"\n\n" +
		"[[lint.policy.package-layouts]]\npattern = \"example.com/tree/{package}\"\n" +
		"required-subpackages = [\"domain\"]\n"
	configurationPath := filepath.Join(root, ".glippy.toml")
	writeChangedCLIFile(t, configurationPath, configuration + "\n[cache]\nenabled = true\n")
	uncachedPath := filepath.Join(t.TempDir(), "uncached.toml")
	writeChangedCLIFile(t, uncachedPath, configuration)
	write := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, path)), 0o755); err != nil {
			t.Fatal(err)
		}
		writeChangedCLIFile(t, filepath.Join(root, path), body)
	}
	write("svc/billing/billing.go", "package billing\n\nconst Value = 1\n")
	write("svc/orders/orders.go", "package orders\n\nconst Value = 1\n")
	write("other/other.go", "package other\n\nconst Value = 1\n")
	old := time.Now().Add(-time.Hour)
	backdate := func() {
		t.Helper()
		if err := filepath.WalkDir(
			root,
			func(path string, _ os.DirEntry, err error) error {
				if err != nil {
					return err
				}
				return os.Chtimes(path, old, old)
			},
		);
			err != nil {
			t.Fatal(err)
		}
	}
	assets := filepath.Join(root, "svc", "assets")
	if !added {
		if err := os.Mkdir(assets, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	backdate()
	t.Setenv("GLIPPY_CACHE_DIR", filepath.Join(t.TempDir(), "analysis-cache"))
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	lint := func(path string) (string, glippyreport.LintStatistics) {
		t.Helper()
		var stdout bytes.Buffer
		var stderr bytes.Buffer
		runLintCheck(
			context.Background(),
			lintInvocation{
				configPath: path,
				paths: []string{filepath.Join(root, "...")},
				reporter: glippyreport.Short,
				statistics: lintStatisticsJSON,
			},
			&stdout,
			&stderr,
			registry,
		)
		var statistics glippyreport.LintStatistics
		if err := json.Unmarshal(stderr.Bytes(), &statistics); err != nil {
			t.Fatalf("decode statistics: %v; stderr %q", err, stderr.String())
		}
		var kept []string
		for _, line := range strings.Split(stdout.String(), "\n") {
			if !strings.Contains(line, ".toml") {
				kept = append(kept, line)
			}
		}
		return strings.Join(kept, "\n"), statistics
	}
	lint(configurationPath)
	change := os.Remove
	if added {
		change = func(path string) error {
			return os.Mkdir(path, 0o755)
		}
	}
	if err := change(assets); err != nil {
		t.Fatal(err)
	}
	write("other/other.go", "package other\n\nconst Value = 2\n")
	backdate()
	lint(configurationPath)
	write("other/other.go", "package other\n\nconst Value = 3\n")
	backdate()
	output, statistics := lint(configurationPath)
	fresh, _ := lint(uncachedPath)
	if output != fresh || statistics.Cache.Hits != 2 || statistics.Cache.Misses != 2 {
		t.Fatalf(
			"after changing svc/assets: output %q, cache %#v",
			output,
			statistics.Cache,
		)
	}
}

func writeGenerateBaselineTree(t *testing.T, root string, files map[string]string) {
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

func TestRunLintGenerateBaselineRefusesIncompletePackageAnalysis(t *testing.T) {
	t.Parallel()

	for _, existing := range []bool{false, true} {
		t.Run(
			fmt.Sprintf("existing=%t", existing),
			func(t *testing.T) {
				t.Parallel()

				root := t.TempDir()
				writeGenerateBaselineTree(
					t,
					root,
					map[string]string{
						"go.mod": "module example.com/project\n\ngo 1.26.0\n",
						".glippy.toml": "version = 1\n",
						"ok/source.go": "package ok\nfunc reset(value int) int { value = value; return value }\n",
						"broken/source.go": "package broken\nfunc run() { _ = missing }\n",
					},
				)
				baselinePath := filepath.Join(root, ".glippy-baseline.json")
				previous := []byte("previous baseline\n")
				if existing {
					if err := os.WriteFile(baselinePath, previous, 0o600);
						err != nil {
						t.Fatal(err)
					}
				}
				var stdout bytes.Buffer
				var stderr bytes.Buffer

				exitCode := Run(
					[]string{
						"lint",
						"--generate-baseline=.glippy-baseline.json",
						filepath.Join(root, "..."),
					},
					strings.NewReader(""),
					&stdout,
					&stderr,
				)

				if exitCode != ExitSourceError ||
					stdout.Len() != 0 ||
					!strings.Contains(
						stderr.String(),
						"glippy lint: generate baseline: incomplete analysis, baseline not written (load, type or source errors: ",
					) ||
					!strings.Contains(stderr.String(), "undefined: missing") {
					t.Fatalf(
						"Run(generate incomplete baseline) = exit %d, stdout %q, stderr %q",
						exitCode,
						stdout.String(),
						stderr.String(),
					)
				}
				got, err := os.ReadFile(baselinePath)
				switch {
				case existing && (err != nil || !bytes.Equal(got, previous)):
					t.Fatalf(
						"existing baseline = %q, error = %v; want it unchanged",
						got,
						err,
					)
				case !existing && !errors.Is(err, os.ErrNotExist):
					t.Fatalf(
						"baseline = %q, error = %v; want no file",
						got,
						err,
					)
				}
			},
		)
	}
}

func TestRunLintGenerateBaselineRefusesIncompleteTargetMatrix(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeGenerateBaselineTree(
		t,
		root,
		map[string]string{
			"go.mod": "module example.com/project\n\ngo 1.26.0\n",
			".glippy.toml": "version = 1\n\n" +
				"[[analysis.targets]]\ngoos = \"linux\"\ngoarch = \"amd64\"\n\n" +
				"[[analysis.targets]]\ngoos = \"darwin\"\ngoarch = \"arm64\"\n",
			"common.go": "package project\n\nfunc common() { target() }\nfunc target() {}\n",
			"broken_linux.go": "package project\n\nfunc broken() { _ = missing }\n",
		},
	)
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := runLintGenerateBaseline(
		context.Background(),
		lintInvocation{
			configPath: filepath.Join(root, ".glippy.toml"),
			generateBaseline: "baseline.json",
			paths: []string{filepath.Join(root, "...")},
			reporter: glippyreport.Text,
		},
		&stdout,
		&stderr,
		newCLITypesRegistry(t),
	)

	_, err := os.Stat(filepath.Join(root, "baseline.json"))
	if exitCode != ExitSourceError ||
		stdout.Len() != 0 ||
		!strings.Contains(stderr.String(), "undefined: missing") ||
		!errors.Is(err, os.ErrNotExist) {
		t.Fatalf(
			"runLintGenerateBaseline(incomplete target) = exit %d, stdout %q, stderr %q, stat error %v",
			exitCode,
			stdout.String(),
			stderr.String(),
			err,
		)
	}
}

func TestRunLintGenerateBaselineAcceptsCgoPackageBoundary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows is not a supported Glippy runtime")
	}
	t.Parallel()

	root := t.TempDir()
	writeGenerateBaselineTree(
		t,
		root,
		map[string]string{
			"go.mod": "module example.com/project\n\ngo 1.26.0\n",
			".glippy.toml": "version = 1\n\n[analysis]\ncgo-enabled = true\n",
			"native/native.go": "package native\n\n/* int answer(void) { return 42; } */\nimport \"C\"\n",
			"regular/source.go": "package regular\n\nfunc run() { target() }\nfunc target() {}\n",
		},
	)
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := runLintGenerateBaseline(
		context.Background(),
		lintInvocation{
			generateBaseline: "baseline.json",
			paths: []string{filepath.Join(root, "...")},
			reporter: glippyreport.Text,
		},
		&stdout,
		&stderr,
		newCLITypesRegistry(t),
	)

	encoded, err := os.ReadFile(filepath.Join(root, "baseline.json"))
	if exitCode != ExitSuccess ||
		stderr.Len() != 0 ||
		err != nil ||
		!bytes.Contains(encoded, []byte(`"path": "regular/source.go"`)) {
		t.Fatalf(
			"runLintGenerateBaseline(cgo boundary) = exit %d, stdout %q, stderr %q, baseline %q, error %v",
			exitCode,
			stdout.String(),
			stderr.String(),
			encoded,
			err,
		)
	}
}
