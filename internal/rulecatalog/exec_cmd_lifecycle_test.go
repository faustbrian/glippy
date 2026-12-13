package rulecatalog_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

// runExecRule runs one rule over input as a Go goVersion module.
func runExecRule(t *testing.T, ruleID, goVersion, input string) analysis.PackageResult {
	t.Helper()
	return runExecRules(t, []string{ruleID}, goVersion, input)
}

// runExecRules runs the rules over input as a Go goVersion module, with
// the module's go directive and the source Go version both set to
// goVersion.
func runExecRules(t *testing.T, ruleIDs []string, goVersion, input string) analysis.PackageResult {
	t.Helper()
	overrides := make(map[string]rules.Severity, len(ruleIDs))
	for _, ruleID := range ruleIDs {
		overrides[ruleID] = rules.SeverityWarn
	}
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/execlifecycle\n\ngo " + goVersion + ".0\n",
	)
	writeFixture(t, filepath.Join(root, "sample.go"), input)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := runFixturePackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: overrides,
			SourceGoVersion: "go" + goVersion,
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
	if len(result.LoadDiagnostics) != 0 || len(result.SourceProblems) != 0 {
		t.Fatalf(
			"%v package load = %#v, %#v",
			ruleIDs,
			result.LoadDiagnostics,
			result.SourceProblems,
		)
	}
	return result
}

func TestExecStartNotWaitedReportsUnwaitedStarts(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"errors"
	"os/exec"
)

func notify(int) error { return nil }

func earlyReturn() error {
	command := exec.Command("worker")
	if err := command.Start(); err != nil {
		return err
	}
	_ = command.Args
	if err := notify(command.Process.Pid); err != nil {
		return err
	}
	return command.Wait()
}

func neverWaited(ctx context.Context) error {
	var command *exec.Cmd
	command = exec.CommandContext(ctx, "worker")
	return command.Start()
}

func discarded() {
	command := &exec.Cmd{Path: "/bin/true"}
	_ = command.Start()
}

func assignedError() error {
	var command = exec.Command("worker")
	err := command.Start()
	if err != nil {
		return err
	}
	if command == nil || command.Process == nil {
		return errors.New("no process")
	}
	return nil
}

func replaced() error {
	command := exec.Command("first")
	if err := command.Start(); err != nil {
		return err
	}
	command = exec.Command("second")
	return command.Run()
}

func waited() error {
	command := exec.Command("worker")
	if err := command.Start(); err != nil {
		return err
	}
	return command.Wait()
}

func deferredWait() error {
	command := exec.Command("worker")
	if err := command.Start(); err != nil {
		return err
	}
	defer command.Wait()
	return notify(command.Process.Pid)
}

func deferredBeforeStart() error {
	command := exec.Command("worker")
	defer command.Wait()
	return command.Start()
}

func processWait() error {
	command := exec.Command("worker")
	if command.Start() != nil {
		return errors.New("start")
	}
	_, err := command.Process.Wait()
	return err
}

func released() error {
	command := exec.Command("daemon")
	if err := command.Start(); err == nil {
		return command.Process.Release()
	}
	return nil
}

func waitedInGoroutine() error {
	command := exec.Command("worker")
	if err := command.Start(); err != nil {
		return err
	}
	go command.Wait()
	return nil
}

func returned() (*exec.Cmd, error) {
	command := exec.Command("worker")
	if err := command.Start(); err != nil {
		return nil, err
	}
	return command, nil
}

var running []*exec.Cmd

func stored() error {
	command := exec.Command("worker")
	running = append(running, command)
	return command.Start()
}

func captured() error {
	command := exec.Command("worker")
	if err := command.Start(); err != nil {
		return err
	}
	go func() { _ = command.Wait() }()
	return nil
}

func processHandedOff(wait func(any)) error {
	command := exec.Command("worker")
	if err := command.Start(); err != nil {
		return err
	}
	wait(command.Process)
	return nil
}

func methodValue(run func(func() error)) error {
	command := exec.Command("worker")
	if err := command.Start(); err != nil {
		return err
	}
	run(command.Wait)
	return nil
}

func parameter(command *exec.Cmd) error {
	return command.Start()
}

func aliased(other *exec.Cmd) error {
	command := other
	return command.Start()
}

func indexed(builders []func() *exec.Cmd) error {
	command := builders[0]()
	return command.Start()
}

var kept *exec.Cmd

func copied() error {
	command := exec.Command("worker")
	if err := command.Start(); err != nil {
		return err
	}
	kept = command
	return nil
}

func startAll(commands []*exec.Cmd) error {
	for _, command := range commands {
		if err := command.Start(); err != nil {
			return err
		}
	}
	for _, command := range commands {
		if err := command.Wait(); err != nil {
			return err
		}
	}
	return nil
}

func startAssigned(commands []*exec.Cmd) error {
	var command *exec.Cmd
	for _, command = range commands {
		if err := command.Start(); err != nil {
			return err
		}
	}
	return nil
}

func built(build func() *exec.Cmd) error {
	command := build()
	return command.Start()
}

func exits(fail func()) {
	command := exec.Command("worker")
	if err := command.Start(); err != nil {
		panic(err)
	}
	panic("stop")
}

func errorReassigned() error {
	late := exec.Command("worker")
	err := late.Start()
	err = notify(0)
	if err != nil {
		return err
	}
	return late.Wait()
}
`
	result := runOnePedanticRule(t, "exec-start-not-waited", input)
	assertRuleRanges(
		t,
		input,
		result,
		"exec-start-not-waited",
		"start-not-waited",
		[]string{
			"command.Start()",
			"command.Start()",
			"command.Start()",
			"command.Start()",
			"command.Start()",
			"late.Start()",
		},
	)
}

func TestExecStartNotWaitedSkipsMain(t *testing.T) {
	t.Parallel()

	input := `package main

import "os/exec"

func main() {
	command := exec.Command("daemon")
	_ = command.Start()
}
`
	result := runOnePedanticRule(t, "exec-start-not-waited", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("exec-start-not-waited main result = %#v", result)
	}
}

func TestExecStartNotWaitedFollowsCommandHelpers(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"os"
	"os/exec"
)

func build(name string) *exec.Cmd { return exec.Command(name) }

func buildContext(ctx context.Context) *exec.Cmd {
	command := exec.CommandContext(ctx, "worker")
	return command
}

func either(fast bool) *exec.Cmd {
	command := exec.Command("slow")
	if fast {
		command = exec.Command("fast")
		return command
	}
	return exec.Command("other")
}

type builder struct{}

func (builder) command() *exec.Cmd { return exec.Command("worker") }

func generic[T any](T) *exec.Cmd { return exec.Command("worker") }

func direct() error {
	a := build("worker")
	return a.Start()
}

func contextual(ctx context.Context) error {
	b := buildContext(ctx)
	return b.Start()
}

func branched(fast bool) error {
	c := either(fast)
	return c.Start()
}

func method() error {
	d := builder{}.command()
	return d.Start()
}

func instantiated() error {
	e := generic(1)
	return e.Start()
}

var cached = exec.Command("cached")

func mixed(fresh bool) *exec.Cmd {
	if fresh { return exec.Command("worker") }
	return cached
}

func nilPath(fresh bool) *exec.Cmd {
	if fresh { return exec.Command("worker") }
	return nil
}

func mutated() *exec.Cmd {
	command := exec.Command("worker")
	command.Stdout = os.Stdout
	return command
}

func recursive(depth int) *exec.Cmd {
	if depth == 0 { return exec.Command("worker") }
	return recursive(depth - 1)
}

func chained() *exec.Cmd { return build("worker") }

func withError() (*exec.Cmd, error) { return exec.Command("worker"), nil }

func named() (command *exec.Cmd) {
	command = exec.Command("worker")
	return command
}

func literal() *exec.Cmd { return &exec.Cmd{Path: "/bin/true"} }

func passedThrough(command *exec.Cmd) *exec.Cmd { return command }

func declaredLater() *exec.Cmd {
	var command *exec.Cmd
	command = exec.Command("worker")
	return command
}

var later func() *exec.Cmd

func captured() *exec.Cmd {
	command := exec.Command("worker")
	later = func() *exec.Cmd { return command }
	return command
}

func inLiteral() *exec.Cmd {
	factory := func() *exec.Cmd { return exec.Command("worker") }
	return factory()
}

func handedOn(keep func(*exec.Cmd)) *exec.Cmd {
	command := exec.Command("worker")
	keep(command)
	return command
}

func pair() *exec.Cmd { command, _ := withError(); return command }

func reset() *exec.Cmd {
	command := exec.Command("worker")
	command = cached
	return command
}

type box struct{ command *exec.Cmd }

func earlyField(b box, first bool) *exec.Cmd {
	command := exec.Command("worker")
	if first { return b.command }
	return command
}

func earlyGlobal(first bool) *exec.Cmd {
	command := exec.Command("worker")
	if first { return cached }
	return command
}

func earlyParameter(other *exec.Cmd, first bool) *exec.Cmd {
	command := exec.Command("worker")
	if first { return other }
	return command
}

func earlyNil(first bool) *exec.Cmd {
	command := exec.Command("worker")
	if first { return nil }
	return command
}

func switched(value any) *exec.Cmd {
	switch command := value.(type) {
	case *exec.Cmd:
		return command
	}
	return exec.Command("worker")
}

func usesEarly(b box, first bool) error {
	n1, n2, n3, n4 := earlyField(b, first), earlyGlobal(first), earlyParameter(cached, first), earlyNil(first)
	_, _, _ = n1.Start(), n2.Start(), n3.Start()
	return n4.Start()
}
func usesSwitched(value any) error { n := switched(value); return n.Start() }
func usesMixed(fresh bool) error { n := mixed(fresh); return n.Start() }
func usesNil(fresh bool) error { n := nilPath(fresh); return n.Start() }
func usesMutated() error { n := mutated(); return n.Start() }
func usesRecursive() error { n := recursive(2); return n.Start() }
func usesChained() error { n := chained(); return n.Start() }
func usesWithError() error { n, _ := withError(); return n.Start() }
func usesNamed() error { n := named(); return n.Start() }
func usesLiteral() error { n := literal(); return n.Start() }
func usesPassed() error { n := passedThrough(cached); return n.Start() }
func usesDeclared() error { n := declaredLater(); return n.Start() }
func usesCaptured() error { n := captured(); return n.Start() }
func usesInLiteral() error { n := inLiteral(); return n.Start() }
func usesHandedOn(keep func(*exec.Cmd)) error { n := handedOn(keep); return n.Start() }
func usesPair() error { n := pair(); return n.Start() }
func usesReset() error { n := reset(); return n.Start() }
`
	result := runOnePedanticRule(t, "exec-start-not-waited", input)
	assertRuleRanges(
		t,
		input,
		result,
		"exec-start-not-waited",
		"start-not-waited",
		[]string{"a.Start()", "b.Start()", "c.Start()", "d.Start()", "e.Start()"},
	)
}

func TestExecHelpersInOtherPackagesAreNotFollowed(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/exechelpers\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "helper", "helper.go"),
		"package helper\n\nimport \"os/exec\"\n\nfunc Build() *exec.Cmd { return exec.Command(\"worker\") }\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "sample.go"),
		`package sample

import (
	"os"

	"example.com/exechelpers/helper"
)

func started() error { command := helper.Build(); return command.Start() }

func redirected() ([]byte, error) {
	command := helper.Build()
	command.Stdout = os.Stdout
	return command.Output()
}
`,
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := runFixturePackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"exec-start-not-waited": rules.SeverityWarn,
				"exec-output-after-redirect": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil ||
		len(result.LoadDiagnostics) != 0 ||
		len(result.Files) != 2 ||
		len(result.Files[0].Diagnostics) + len(result.Files[1].Diagnostics) != 0 {
		t.Fatalf("cross-package helper result = %v, %#v", err, result)
	}
}

func TestExecCmdReusedReportsSecondStarts(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"errors"
	"os/exec"
)

func retry() error {
	command := exec.Command("deploy")
	for attempt := 0; attempt < 3; attempt++ {
		if err := command.Run(); err == nil {
			return nil
		}
	}
	return errors.New("failed")
}

func varRetry() error {
	var declared = exec.Command("deploy")
	for attempt := 0; attempt < 3; attempt++ {
		if err := declared.Run(); err == nil {
			return nil
		}
	}
	return errors.New("failed")
}

func twice(command *exec.Cmd) ([]byte, error) {
	if err := command.Start(); err != nil {
		return nil, err
	}
	return command.Output()
}

func afterFailure() error {
	command := exec.Command("deploy")
	if _, err := command.CombinedOutput(); err != nil {
		return command.Run()
	}
	return nil
}

func envChanged() error {
	wrapper := exec.Command("deploy")
	if err := wrapper.Run(); err != nil {
		return err
	}
	wrapper.Env = append(wrapper.Env, "FAIL=1")
	if _, err := wrapper.CombinedOutput(); err == nil {
		return errors.New("expected failure")
	}
	return nil
}

func freshVar(names []string) error {
	for _, name := range names {
		var command = exec.Command(name)
		if err := command.Run(); err != nil {
			return err
		}
	}
	return nil
}

func zeroVar(paths []string) error {
	for _, path := range paths {
		var command exec.Cmd
		command.Path = path
		if err := command.Run(); err != nil {
			return err
		}
	}
	return nil
}

func fresh() error {
	for attempt := 0; attempt < 3; attempt++ {
		command := exec.Command("deploy")
		if err := command.Run(); err == nil {
			return nil
		}
	}
	return errors.New("failed")
}

func reassigned() error {
	command := exec.Command("first")
	if err := command.Run(); err != nil {
		return err
	}
	command = exec.Command("second")
	return command.Run()
}

func exclusive(fast bool) error {
	command := exec.Command("deploy")
	if fast {
		return command.Start()
	}
	return command.Run()
}

func startWait() error {
	command := exec.Command("deploy")
	if err := command.Start(); err != nil {
		return err
	}
	go func() {}()
	return command.Wait()
}

func ranged(commands []*exec.Cmd) error {
	for _, command := range commands {
		if err := command.Run(); err != nil {
			return err
		}
	}
	return nil
}

func addressTaken(reset func(**exec.Cmd)) error {
	command := exec.Command("deploy")
	if err := command.Run(); err != nil {
		return err
	}
	reset(&command)
	return command.Run()
}

func literalAssigns() error {
	command := exec.Command("deploy")
	refresh := func() { command = exec.Command("deploy") }
	if err := command.Run(); err != nil {
		return err
	}
	refresh()
	return command.Run()
}

func dereferenced(next exec.Cmd) error {
	command := exec.Command("deploy")
	if err := command.Run(); err != nil {
		return err
	}
	*command = next
	return command.Run()
}

func insideLiteral() func() error {
	return func() error {
		inner := exec.Command("deploy")
		_, _ = inner.Output()
		return inner.Run()
	}
}

type holder struct{ command *exec.Cmd }

func field(h holder) error {
	_ = h.command.Run()
	return h.command.Run()
}

var shared = exec.Command("deploy")

func packageVariable() error {
	_ = shared.Run()
	return shared.Run()
}
`
	result := runExecRule(t, "exec-cmd-reused", "1.26", input)
	assertRuleRanges(
		t,
		input,
		result,
		"exec-cmd-reused",
		"cmd-reused",
		[]string{
			"command.Run()",
			"declared.Run()",
			"command.Output()",
			"command.Run()",
			"wrapper.CombinedOutput()",
			"inner.Run()",
		},
	)
}

func TestExecCmdLifecycleMetadataAndNilContext(t *testing.T) {
	t.Parallel()

	for _, rule := range
		[]rules.Rule{rules.NewExecStartNotWaitedRule(), rules.NewExecCmdReusedRule()} {
		metadata := rule.Metadata()
		if metadata.Requirement != rules.RequireControlFlow || len(metadata.Examples) != 1 {
			t.Fatalf("%s metadata = %#v", metadata.ID, metadata)
		}
		findings, err := rule.(rules.ControlFlowRule).RunControlFlow(nil)
		if err == nil || findings != nil {
			t.Fatalf("%s RunControlFlow(nil) = %#v, %v", metadata.ID, findings, err)
		}
	}
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"exec-start-not-waited", "exec-cmd-reused"} {
		if _, found := registry.Lookup(id); !found {
			t.Fatalf("registry is missing %s", id)
		}
	}
}

func TestExecCmdReusedNeedsGo126(t *testing.T) {
	t.Parallel()

	input := `package sample

import "os/exec"

func retry() error {
	command := exec.Command("deploy")
	_ = command.Run()
	return command.Run()
}
`
	result := runExecRule(t, "exec-cmd-reused", "1.26", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 1 {
		t.Fatalf("exec-cmd-reused on Go 1.26 = %#v", result)
	}
	diagnostic := result.Files[0].Diagnostics[0]
	if diagnostic.Message !=
		"Run on command \"command\" fails because the earlier Run on this path already used the Cmd" ||
		diagnostic.Help != "create a new Cmd with exec.Command for each run" {
		t.Fatalf(
			"exec-cmd-reused message = %q, help = %q",
			diagnostic.Message,
			diagnostic.Help,
		)
	}
	// exec-start-not-waited applies to Go 1.25, so the run has a rule to
	// execute while exec-cmd-reused is filtered out by its version gate.
	gated := runExecRules(
		t,
		[]string{"exec-cmd-reused", "exec-start-not-waited"},
		"1.25",
		input,
	)
	for _, file := range gated.Files {
		for _, diagnostic := range file.Diagnostics {
			if diagnostic.RuleID == "exec-cmd-reused" {
				t.Fatalf("exec-cmd-reused on Go 1.25 = %#v", diagnostic)
			}
		}
	}
	if version := rules.NewExecCmdReusedRule().Metadata().MinimumGoVersion; version != "1.26" {
		t.Fatalf("exec-cmd-reused minimum Go version = %q", version)
	}
}

func TestExecCmdReusedSkipsOverwrittenCommands(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"errors"
	"os/exec"
)

func reset(command *exec.Cmd) { *command = *exec.Command("deploy") }

func resetting(command *exec.Cmd) error {
	reset(command)
	return nil
}

func alias() error {
	command := exec.Command("deploy")
	copied := command
	_ = command.Run()
	*copied = *exec.Command("deploy")
	return command.Run()
}

func addressOfCopy() error {
	command := exec.Command("deploy")
	copied := command
	pointer := &copied
	_ = command.Run()
	**pointer = *exec.Command("deploy")
	return command.Run()
}

func pointerParameter(command, other *exec.Cmd) error {
	_ = command.Run()
	*other = *exec.Command("deploy")
	return command.Run()
}

func helperParameter(command *exec.Cmd) error {
	_ = command.Run()
	reset(command)
	return command.Run()
}

func helperLocal() error {
	command := exec.Command("deploy")
	_ = command.Run()
	reset(command)
	return command.Run()
}

type pair struct {
	name string
	command exec.Cmd
}

func structOverwrite(command *exec.Cmd, holder *pair) error {
	_ = command.Run()
	*holder = pair{}
	return command.Run()
}

func arrayOverwrite(command *exec.Cmd, commands *[1]exec.Cmd) error {
	_ = command.Run()
	*commands = [1]exec.Cmd{}
	return command.Run()
}

func genericOverwrite[T any](command *exec.Cmd, target *T, value T) error {
	_ = command.Run()
	*target = value
	return command.Run()
}

func rangeOverwrite(command *exec.Cmd, holder *pair) error {
	_ = command.Run()
	for _, *holder = range []pair{{}} {
	}
	return command.Run()
}

func channelRange(command *exec.Cmd, done chan struct{}) error {
	_ = command.Run()
	for range done {
	}
	return command.Run()
}

func selected(command *exec.Cmd, done chan struct{}) error {
	_ = command.Run()
	select {
	case <-done:
	}
	return command.Run()
}

func firstNodeResets(command *exec.Cmd) error {
	_ = []error{command.Run(), resetting(command)}
	return command.Run()
}

func secondNodeResets(command *exec.Cmd) error {
	_ = command.Run()
	return errors.Join(resetting(command), command.Run())
}

func typeSwitch(command *exec.Cmd, value any) error {
	_ = command.Run()
	switch typed := value.(type) {
	case string:
		_ = typed
		reset(command)
	default:
		reset(command)
	}
	return command.Run()
}

func closures() error {
	var command exec.Cmd
	refresh := func() { command = *exec.Command("deploy") }
	run := func() error {
		_ = command.Run()
		refresh()
		return command.Run()
	}
	return run()
}

func firstNodeAssigns() error {
	command := exec.Command("first")
	var err error
	command, err = exec.Command("second"), command.Run()
	if err != nil {
		return err
	}
	return command.Run()
}
`
	result := runExecRule(t, "exec-cmd-reused", "1.26", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("exec-cmd-reused on overwritten commands = %#v", result)
	}
}

func TestExecCmdReusedKeepsHarmlessForms(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"fmt"
	"os/exec"
	"time"
)

func retryParameter(command *exec.Cmd) error {
	for attempt := 0; attempt < 3; attempt++ {
		if command.Run() == nil {
			return nil
		}
	}
	return nil
}

func harmlessBetween(command *exec.Cmd, names []string) error {
	_, _ = command.Output()
	command.Dir = names[0]
	count := 0
	for _, name := range names {
		count += len(name)
	}
	var label string
	for _, label = range names {
	}
	var point struct{ x int }
	point = struct{ x int }{count + len(label)}
	other := exec.Command("other")
	_, _ = other, point
	return command.Run()
}

func aliasUnchanged() error {
	command := exec.Command("deploy")
	copied := command
	_, _ = command.Output()
	copied.Dir = "/"
	return command.Run()
}

func loggedRetry() error {
	command := exec.Command("deploy")
	_, _ = command.Output()
	fmt.Println("retrying")
	return command.Run()
}

func typeSwitchKept(command *exec.Cmd, value any) error {
	_, _ = command.Output()
	switch typed := value.(type) {
	case string:
		_ = typed
	}
	copied := *command
	_ = copied
	return command.Run()
}

func sleepingRetry(command *exec.Cmd) error {
	for attempt := 0; attempt < 3; attempt++ {
		if command.Start() == nil {
			return nil
		}
		time.Sleep(time.Second)
	}
	return nil
}

func closureKept() error {
	var command exec.Cmd
	run := func() error {
		_, _ = command.Output()
		return command.Run()
	}
	return run()
}

func valueCommand(command exec.Cmd) error {
	_, _ = command.Output()
	fmt.Println("retrying")
	return command.Run()
}
`
	result := runExecRule(t, "exec-cmd-reused", "1.26", input)
	assertRuleRanges(
		t,
		input,
		result,
		"exec-cmd-reused",
		"cmd-reused",
		[]string{
			"command.Run()",
			"command.Run()",
			"command.Run()",
			"command.Run()",
			"command.Run()",
			"command.Start()",
			"command.Run()",
			"command.Run()",
		},
	)
}
