package rulecatalog_test

import (
	"strings"
	"testing"
)

func TestExecOutputAfterRedirectReportsRedirectedCommands(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"bytes"
	"context"
	"os"
	"os/exec"
)

func stdoutSet() ([]byte, error) {
	a := exec.Command("git", "status")
	a.Stdout = os.Stdout
	return a.Output()
}

func stderrCombined() ([]byte, error) {
	b := exec.Command("git", "status")
	var buffer bytes.Buffer
	b.Stderr = &buffer
	return b.CombinedOutput()
}

func stdoutCombined() ([]byte, error) {
	c := exec.Command("git", "status")
	c.Stdout = new(bytes.Buffer)
	return c.CombinedOutput()
}

func literal() ([]byte, error) {
	d := &exec.Cmd{Path: "/bin/true", Stdout: os.Stderr}
	return d.Output()
}

func declared() ([]byte, error) {
	var e = exec.Cmd{Path: "/bin/true", Stderr: os.Stderr}
	return e.CombinedOutput()
}

func piped() ([]byte, error) {
	f := exec.Command("git", "status")
	if _, err := f.StdoutPipe(); err != nil {
		return nil, err
	}
	return f.Output()
}

func stderrPiped() ([]byte, error) {
	g := exec.Command("git", "status")
	g.StderrPipe()
	return g.CombinedOutput()
}

func nested(verbose bool) ([]byte, error) {
	h := exec.Command("git", "status")
	h.Stdout = os.Stdout
	if verbose {
		for {
			return h.Output()
		}
	}
	return nil, nil
}

func typedNil() ([]byte, error) {
	i := exec.Command("git", "status")
	var file *os.File
	i.Stdout = file
	return i.Output()
}

func parameter(j *exec.Cmd) ([]byte, error) {
	j.Stdout = os.Stdout
	switch {
	default:
		return j.Output()
	}
}

func both() ([]byte, error) {
	k := exec.Command("git", "status")
	k.Stdout = os.Stdout
	k.Stderr = os.Stderr
	_ = k.Path
	return k.CombinedOutput()
}

func labeled() ([]byte, error) {
	l := exec.Command("git", "status")
	l.Stdout = os.Stdout
outer:
	for {
		if l.Path == "" {
			break outer
		}
		return l.Output()
	}
	return nil, nil
}

func inLiteral() {
	_ = func() ([]byte, error) {
		m := exec.Command("git", "status")
		m.Stdout = os.Stdout
		return m.Output()
	}
}

func typeSwitched(value any) ([]byte, error) {
	o := exec.Command("git", "status")
	o.Stdout = os.Stdout
	switch value.(type) {
	case string:
		return o.Output()
	}
	return nil, nil
}

func contextual(ctx context.Context) ([]byte, error) {
	p := exec.CommandContext(ctx, "git", "status")
	p.Stdout = os.Stdout
	return p.Output()
}

func declaredLater() ([]byte, error) {
	var q *exec.Cmd
	q = exec.Command("git", "status")
	q.Stdout = os.Stdout
	return q.Output()
}

func selected(ch chan int) ([]byte, error) {
	n := exec.Command("git", "status")
	n.Stdout = os.Stdout
	select {
	case <-ch:
		return n.Output()
	}
}

func build() *exec.Cmd { return exec.Command("git") }

func built() ([]byte, error) {
	r := build()
	r.Stdout = os.Stdout
	return r.Output()
}

func declaredBuilt() ([]byte, error) {
	var s = build()
	s.StderrPipe()
	return s.CombinedOutput()
}

func freshBeside(t *exec.Cmd, values []exec.Cmd) ([]byte, error) {
	t.Stdout = os.Stdout
	local := exec.Command("git")
	local.Stdout = nil
	var copied exec.Cmd
	copied.Stdout = nil
	_ = len(values)
	_ = []byte(t.Path)
	t.Stderr = os.Stderr
	_ = exec.Command("git").Path
	var index int
	for index = range values {
	}
	later := func() { os.Exit(1) }
	_, _ = index, later
	index++
	_, _ = exec.LookPath("git")
	_, _ = t.String(), t.Environ()
	if index > 0 {
		index = 0
	}
	for key := range map[string]int{} {
		_ = key
	}
	var note = len(values) // a comment inside the statement
	switch note {
	case 0, len(values):
	default:
	}
	return t.Output()
}
`
	result := runOnePedanticRule(t, "exec-output-after-redirect", input)
	assertRuleRanges(
		t,
		input,
		result,
		"exec-output-after-redirect",
		"output-after-redirect",
		[]string{
			"a.Output()",
			"b.CombinedOutput()",
			"c.CombinedOutput()",
			"d.Output()",
			"e.CombinedOutput()",
			"f.Output()",
			"g.CombinedOutput()",
			"h.Output()",
			"i.Output()",
			"j.Output()",
			"k.CombinedOutput()",
			"l.Output()",
			"m.Output()",
			"o.Output()",
			"p.Output()",
			"q.Output()",
			"n.Output()",
			"r.Output()",
			"s.CombinedOutput()",
			"t.Output()",
		},
	)
	diagnostics := result.Files[0].Diagnostics
	if !strings.Contains(diagnostics[0].Message, "Stdout already set") ||
		!strings.Contains(diagnostics[1].Message, "Stderr already set") ||
		!strings.Contains(diagnostics[10].Message, "Stdout already set") {
		t.Fatalf(
			"messages = %q, %q, %q",
			diagnostics[0].Message,
			diagnostics[1].Message,
			diagnostics[10].Message,
		)
	}
}

func TestExecOutputAfterRedirectIgnoresUnprovenRedirects(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"io"
	"os"
	"os/exec"
)

var shared = exec.Command("git", "status")

type runner struct{ command *exec.Cmd }

func discarded() ([]byte, error) {
	command := exec.Command("git", "status")
	command.Stdout = io.Discard
	return command.Output()
}

func retryLoop() ([]byte, error) {
	command := exec.Command("git", "status")
	command.Stdout = os.Stdout
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			return command.Output()
		}
		_ = command.Run()
		command = exec.Command("git", "status")
	}
	return nil, nil
}

func rangeReset(names []string) ([]byte, error) {
	command := exec.Command("git", "status")
	command.Stdout = os.Stdout
	for range names {
		if output, err := command.Output(); err == nil {
			return output, nil
		}
		command.Stdout = nil
	}
	return nil, nil
}

func conditionReset() bool {
	command := exec.Command("git", "status")
	command.Stdout = os.Stdout
	for !done(command.Output()) {
		command.Stdout = nil
	}
	return true
}

func done(output []byte, err error) bool { return err == nil && len(output) > 0 }

func closureBefore() ([]byte, error) {
	command := exec.Command("git", "status")
	quiet := func() { command.Stdout = nil }
	command.Stdout = os.Stdout
	quiet()
	return command.Output()
}

func aliasBefore() ([]byte, error) {
	command := exec.Command("git", "status")
	alias := command
	command.Stdout = os.Stdout
	alias.Stdout = nil
	return command.Output()
}

func forward(quiet bool) ([]byte, error) {
	command := exec.Command("git", "status")
	if quiet {
		goto capture
	}
	command.Stdout = os.Stdout
	return nil, command.Run()
capture:
	return command.Output()
}

func siblings() func() ([]byte, error) {
	command := exec.Command("git", "status")
	reset := func() { command.Stdout = nil }
	return func() ([]byte, error) {
		command.Stdout = os.Stdout
		reset()
		return command.Output()
	}
}

func fieldAlias(r runner) ([]byte, error) {
	command := r.command
	command.Stdout = os.Stdout
	r.command.Stdout = nil
	return command.Output()
}

func declaredAlias(r runner) ([]byte, error) {
	var command *exec.Cmd = r.command
	command.Stdout = os.Stdout
	r.command.Stdout = nil
	return command.Output()
}

func builtTwo() ([]byte, error) {
	command, err := buildTwo()
	if err != nil {
		return nil, err
	}
	command.Stdout = os.Stdout
	return command.Output()
}

func buildTwo() (*exec.Cmd, error) { return exec.Command("git"), nil }

func pointerBefore() ([]byte, error) {
	command := exec.Command("git", "status")
	writer := &command.Stdout
	command.Stdout = os.Stdout
	*writer = nil
	return command.Output()
}

func parenPointer() ([]byte, error) {
	command := exec.Command("git", "status")
	writer := &(command.Stdout)
	command.Stdout = os.Stdout
	*writer = nil
	return command.Output()
}

func stackedLabels(quiet bool) ([]byte, error) {
	command := exec.Command("git", "status")
	command.Stdout = os.Stdout
	if quiet {
		command.Stdout = nil
		goto inner
	}
	_ = command.Run()
outer:
inner:
	for {
		return command.Output()
	}
	goto outer
}

func backward(first bool) ([]byte, error) {
	command := exec.Command("git", "status")
again:
	if !first {
		return command.Output()
	}
	command.Stdout = os.Stdout
	command.Stdout = nil
	first = false
	goto again
}

func plain() ([]byte, error) {
	command := exec.Command("git", "status")
	return command.Output()
}

func stderrOnly() ([]byte, error) {
	command := exec.Command("git", "status")
	command.Stderr = os.Stderr
	return command.Output()
}

func reset() ([]byte, error) {
	command := exec.Command("git", "status")
	command.Stdout = os.Stdout
	command.Stdout = nil
	return command.Output()
}

func maybeNil(writer io.Writer) ([]byte, error) {
	command := exec.Command("git", "status")
	command.Stdout = writer
	return command.Output()
}

func conditional(verbose bool) ([]byte, error) {
	command := exec.Command("git", "status")
	if verbose {
		command.Stdout = os.Stdout
	}
	return command.Output()
}

func resetInBranch(quiet bool) ([]byte, error) {
	command := exec.Command("git", "status")
	command.Stdout = os.Stdout
	if quiet {
		command.Stdout = nil
	} else {
		command.Stdout = nil
	}
	return command.Output()
}

func reassigned() ([]byte, error) {
	command := exec.Command("git", "status")
	command.Stdout = os.Stdout
	command = exec.Command("git", "log")
	return command.Output()
}

func passed() ([]byte, error) {
	command := exec.Command("git", "status")
	command.Stdout = os.Stdout
	quiet(command)
	return command.Output()
}

func quiet(command *exec.Cmd) { command.Stdout = nil }

func captured() ([]byte, error) {
	command := exec.Command("git", "status")
	command.Stdout = os.Stdout
	defer func() { command.Stdout = nil }()
	go func() { _ = command.Path }()
	return command.Output()
}

func addressed() ([]byte, error) {
	command := exec.Command("git", "status")
	command.Stdout = os.Stdout
	writer := &command.Stdout
	*writer = nil
	return command.Output()
}

func field(r runner) ([]byte, error) {
	r.command.Stdout = os.Stdout
	return r.command.Output()
}

func global() ([]byte, error) {
	shared.Stdout = os.Stdout
	return shared.Output()
}

func inLoop(names []string) error {
	for _, name := range names {
		command := exec.Command("git", name)
		if _, err := command.Output(); err != nil {
			return err
		}
		command.Stdout = os.Stdout
	}
	return nil
}

func later() error {
	command := exec.Command("git", "status")
	command.Stdout = os.Stdout
	defer command.Output()
	go command.Output()
	return command.Run()
}

func closure() func() ([]byte, error) {
	command := exec.Command("git", "status")
	command.Stdout = os.Stdout
	return func() ([]byte, error) { return command.Output() }
}

func other() ([]byte, error) {
	first := exec.Command("git", "status")
	second := exec.Command("git", "log")
	first.Stdout = os.Stdout
	return second.Output()
}

func nilLiteral() ([]byte, error) {
	command := &exec.Cmd{Path: "/bin/true", Stdout: nil, Dir: "/"}
	return command.Output()
}

func multiple() ([]byte, error) {
	command, path := exec.Command("git", "status"), "x"
	_ = path
	return command.Output()
}

func pipeCall() ([]byte, error) {
	command := exec.Command("git", "status")
	_, _ = command.StdinPipe()
	return command.Output()
}

type fake struct{ Stdout io.Writer }

func (fake) Output() ([]byte, error) { return nil, nil }

func notCommand() ([]byte, error) {
	value := fake{}
	value.Stdout = os.Stdout
	return value.Output()
}

func otherParameter(command, other *exec.Cmd) ([]byte, error) {
	command.Stdout = os.Stdout
	other.Stdout = nil
	return command.Output()
}

func receiverField(r *runner, command *exec.Cmd) ([]byte, error) {
	command.Stdout = os.Stdout
	r.command.Stdout = nil
	return command.Output()
}

func packageVariable(command *exec.Cmd) ([]byte, error) {
	command.StdoutPipe()
	*shared = exec.Cmd{}
	return command.Output()
}

func calledBetween(command *exec.Cmd) ([]byte, error) {
	command.Stdout = os.Stdout
	quiet(shared)
	return command.Output()
}

func silence(command *exec.Cmd) bool { command.Stdout = nil; return true }

func first[T any](value T, _ error) T { return value }

func calledInCondition(command *exec.Cmd) ([]byte, error) {
	command.Stdout = os.Stdout
	if silence(shared) {
		return command.Output()
	}
	return nil, nil
}

func calledInTag(command *exec.Cmd) ([]byte, error) {
	command.Stdout = os.Stdout
	switch silence(shared) {
	default:
		return command.Output()
	}
}

func calledInTypeSwitch(command *exec.Cmd, value func(bool) any) ([]byte, error) {
	command.Stdout = os.Stdout
	switch value(silence(shared)).(type) {
	default:
		return command.Output()
	}
}

func calledInStatement(command *exec.Cmd) bool {
	command.Stdout = os.Stdout
	return silence(shared) && first(command.Output()) != nil
}

func calledInLoop(command *exec.Cmd, values []exec.Cmd) ([]byte, error) {
	command.Stderr = os.Stderr
	for range 2 {
		clear(values)
	}
	return command.CombinedOutput()
}

func rangedValue(command *exec.Cmd, values []exec.Cmd, r *struct{ value exec.Cmd }) ([]byte, error) {
	command.Stdout = os.Stdout
	for _, r.value = range values {
	}
	return command.Output()
}

func addressedOther(command *exec.Cmd, other *exec.Cmd) ([]byte, error) {
	command.Stdout = os.Stdout
	writer := &other.Stdout
	*writer = nil
	return command.Output()
}

type holder struct{ exec.Cmd }

func holderWrite(command *exec.Cmd, h *holder) ([]byte, error) {
	command.Stdout = os.Stdout
	*h = holder{}
	return command.Output()
}

func arrayWrite(command *exec.Cmd, commands *[2]exec.Cmd) ([]byte, error) {
	command.Stdout = os.Stdout
	*commands = [2]exec.Cmd{}
	return command.Output()
}

func iterated(command *exec.Cmd, seq func(func() bool)) ([]byte, error) {
	command.Stdout = os.Stdout
	for range seq {
	}
	return command.Output()
}

func sent(command *exec.Cmd, ch chan int) ([]byte, error) {
	command.Stdout = os.Stdout
	ch <- 1
	return command.Output()
}

func received(command *exec.Cmd, ch chan int) ([]byte, error) {
	command.Stdout = os.Stdout
	<-ch
	return command.Output()
}

func selectedChannel(command *exec.Cmd, ch chan int) ([]byte, error) {
	command.Stdout = os.Stdout
	select {
	case <-ch:
	default:
	}
	return command.Output()
}

func rangedChannel(command *exec.Cmd, ch chan int) ([]byte, error) {
	command.Stdout = os.Stdout
	for range ch {
	}
	return command.Output()
}

func ranOther(command, other *exec.Cmd) ([]byte, error) {
	command.Stdout = os.Stdout
	_ = other.Run()
	return command.Output()
}

func waitedOther(command, other *exec.Cmd) ([]byte, error) {
	command.Stdout = os.Stdout
	_, _ = command.Output, other.Wait()
	return command.Output()
}

func deferred(command *exec.Cmd) ([]byte, error) {
	command.Stdout = os.Stdout
	defer func() {}()
	return command.Output()
}

func appended(command *exec.Cmd, commands []exec.Cmd) ([]byte, error) {
	command.Stdout = os.Stdout
	_ = append(commands[:0], exec.Cmd{})
	return command.Output()
}

func closed(command *exec.Cmd, done chan struct{}) ([]byte, error) {
	command.Stdout = os.Stdout
	close(done)
	return command.Output()
}

func earlierCase(command *exec.Cmd) ([]byte, error) {
	command.Stdout = os.Stdout
	switch {
	case silence(shared):
	case true:
		return command.Output()
	}
	return nil, nil
}

func defaultFirst(command *exec.Cmd) ([]byte, error) {
	command.Stdout = os.Stdout
	switch {
	default:
		return command.Output()
	case silence(shared):
	}
	return nil, nil
}

func pipedThenUsed(command *exec.Cmd, use func(io.ReadCloser, error)) ([]byte, error) {
	use(command.StdoutPipe())
	return command.Output()
}

func pairedReset(command, other *exec.Cmd) ([]byte, error) {
	command.Stdout, other.Stdout = os.Stdout, nil
	return command.Output()
}

func fellThrough(first bool) ([]byte, error) {
	command := exec.Command("git", "status")
	command.Stdout = os.Stdout
	switch {
	case first:
		command.Stdout = nil
		fallthrough
	case true:
		return command.Output()
	}
	return nil, nil
}

func escapedLocal(command *exec.Cmd, r runner) ([]byte, error) {
	command.Stdout = os.Stdout
	local := r.command
	local.Stdout = nil
	return command.Output()
}
`
	result := runOnePedanticRule(t, "exec-output-after-redirect", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("exec-output-after-redirect result = %#v", result.Files)
	}
}
