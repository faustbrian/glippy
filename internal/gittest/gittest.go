// Package gittest runs git in test fixture repositories without the
// machine's own git configuration.
//
// A developer's global or system config can carry hooks, signing or a
// commit-message policy that has nothing to do with a fixture. Fixture
// commits must behave the same on every machine, so Run drops inherited
// GIT_* variables, reads no global or system config, uses an empty hooks
// directory, starts no automatic housekeeping and commits under a fixed
// identity. Production code that runs git keeps honouring the user's
// config and must not use this package.
package gittest

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// limits bounds one git call. command is how long git may run; wait is
// how long Run then waits for git's output pipes to close, which a child
// that git started, such as a credential helper, can hold open after git
// itself was killed.
type limits struct {
	command time.Duration
	wait time.Duration
}

// defaultLimits gives one git call two minutes. Fixture git calls finish
// in seconds, so a call past this budget is hung, and failing it names
// the command instead of letting the go test deadline panic later.
var defaultLimits = limits{command: 2 * time.Minute, wait: 10 * time.Second}

// Run runs git with arguments in root and returns its standard output.
// It fails the test with git's standard error when git fails, and names
// the command when git runs past its two-minute budget.
func Run(t testing.TB, root string, arguments ...string) string {
	t.Helper()
	return run(t, defaultLimits, root, arguments...)
}

func run(t testing.TB, bounds limits, root string, arguments ...string) string {
	t.Helper()
	hooks := t.TempDir()
	prefix := []string{
		"-C",
		root,
		"-c",
		"core.hooksPath=" + hooks,
		"-c",
		"user.name=Glippy Test",
		"-c",
		"user.email=glippy@example.invalid",
		"-c",
		"core.excludesFile=" + os.DevNull,
		"-c",
		"core.attributesFile=" + os.DevNull,
		// Automatic housekeeping runs detached and keeps writing into the
		// fixture after git returns, racing the test's directory cleanup.
		"-c",
		"maintenance.auto=false",
		// Git 2.28 and older run gc --auto from commit directly, without
		// consulting maintenance.auto.
		"-c",
		"gc.auto=0",
	}
	ctx, cancel := context.WithTimeout(context.Background(), bounds.command)
	defer cancel()
	command := exec.CommandContext(ctx, "git", append(prefix, arguments...)...)
	command.WaitDelay = bounds.wait
	command.Env = append(
		environmentWithoutGit(),
		"GIT_ATTR_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_CONFIG_NOSYSTEM=1",
	)
	var standardError bytes.Buffer
	command.Stderr = &standardError
	output, err := command.Output()
	if err != nil && ctx.Err() != nil {
		t.Fatalf(
			"git %s: timed out after %s: %s",
			strings.Join(arguments, " "),
			bounds.command,
			standardError.String(),
		)
	}
	if err != nil {
		t.Fatalf(
			"git %s: %v: %s",
			strings.Join(arguments, " "),
			err,
			standardError.String(),
		)
	}
	return string(output)
}

// environmentWithoutGit drops inherited GIT_* variables. They can point
// git at another repository or inject config, such as GIT_CONFIG_COUNT
// entries, that the -c options and the empty global file would not undo.
func environmentWithoutGit() []string {
	result := []string{}
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "GIT_") {
			result = append(result, entry)
		}
	}
	return result
}
