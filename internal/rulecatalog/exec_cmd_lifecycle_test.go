package rulecatalog_test

import (
	"testing"

	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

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
	result := runOnePedanticRule(t, "exec-cmd-reused", input)
	assertRuleRanges(
		t,
		input,
		result,
		"exec-cmd-reused",
		"cmd-reused",
		[]string{
			"command.Run()",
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
