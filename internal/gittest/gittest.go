// Package gittest runs git in test fixture repositories without the
// machine's own git configuration.
//
// A developer's global or system config can carry hooks, signing or a
// commit-message policy that has nothing to do with a fixture. Fixture
// commits must behave the same on every machine, so Run drops inherited
// GIT_* variables, reads no global or system config, uses an empty hooks
// directory and commits under a fixed identity. Production code that
// runs git keeps honouring the user's config and must not use this
// package.
package gittest

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// Run runs git with arguments in root and returns its standard output.
// It fails the test with git's standard error when git fails.
func Run(t testing.TB, root string, arguments ...string) string {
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
	}
	command := exec.CommandContext(context.Background(), "git", append(prefix, arguments...)...)
	command.Env = append(
		environmentWithoutGit(),
		"GIT_ATTR_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_CONFIG_NOSYSTEM=1",
	)
	var standardError bytes.Buffer
	command.Stderr = &standardError
	output, err := command.Output()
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
