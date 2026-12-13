package gittest

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The machine's own git setup must not reach a fixture repository. A
// global or home config whose hooks reject every commit message and whose
// signing always fails, config and a repository injected through GIT_*
// variables, and a git wrapper on PATH that forces its own hooks
// directory, as some developer setups do, must still leave fixture commits
// working under the fixture identity.
func TestRunIgnoresMachineGitConfiguration(t *testing.T) {
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	hooks := t.TempDir()
	hook := "#!/bin/sh\necho 'rejected by machine hook' >&2\nexit 1\n"
	if err := os.WriteFile(filepath.Join(hooks, "commit-msg"), []byte(hook), 0o700);
		err != nil {
		t.Fatal(err)
	}
	// Signing through a program that always fails breaks any commit that
	// reads this config, and the hooks reject every commit message.
	hostileConfig := "[core]\n\thooksPath = " +
		hooks +
		"\n[commit]\n\tgpgsign = true\n[gpg]\n\tprogram = false\n[user]\n\tname = Machine User\n\temail = machine@example.invalid\n"
	global := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(global, []byte(hostileConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte(hostileConfig), 0o600);
		err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	wrappers := t.TempDir()
	wrapper := "#!/bin/sh\nexec '" + realGit + "' -c core.hooksPath='" + hooks + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(wrappers, "git"), []byte(wrapper), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", wrappers + string(os.PathListSeparator) + os.Getenv("PATH"))
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "commit.gpgsign")
	t.Setenv("GIT_CONFIG_VALUE_0", "true")
	t.Setenv("GIT_DIR", filepath.Join(t.TempDir(), "wrong.git"))

	control := t.TempDir()
	plainGit(t, control, "init", "--quiet")
	output, err := plainGitResult(control, "config", "--global", "--get", "core.hooksPath")
	if err != nil || strings.TrimSpace(output) != hooks {
		t.Fatalf("control global hooksPath = %q, %v", output, err)
	}
	output, err = plainGitResult(control, "commit", "--allow-empty", "-m", "baseline")
	if err == nil || !strings.Contains(output, "rejected by machine hook") {
		t.Fatalf("control commit = %v: %s", err, output)
	}

	root := t.TempDir()
	Run(t, root, "init", "--quiet")
	Run(t, root, "commit", "--allow-empty", "--quiet", "-m", "baseline")
	author := strings.TrimSpace(Run(t, root, "log", "-1", "--format=%an <%ae>"))
	if author != "Glippy Test <glippy@example.invalid>" {
		t.Fatalf("fixture author = %q", author)
	}
}

func TestRunFailsTheTestWithGitStandardError(t *testing.T) {
	recorder := &fatalRecorder{TB: t}
	done := make(chan struct{})
	go func() {
		defer close(done)
		Run(recorder, t.TempDir(), "rev-parse", "--verify", "missing-revision")
		recorder.returned = true
	}()
	<-done
	if recorder.returned {
		t.Fatal("Run returned after a failed git command")
	}
	if !strings.Contains(recorder.message, "git rev-parse --verify missing-revision") ||
		!strings.Contains(recorder.message, "exit status") ||
		!strings.Contains(recorder.message, "fatal:") {
		t.Fatalf("failure message = %q", recorder.message)
	}
}

type fatalRecorder struct {
	testing.TB
	message string
	returned bool
}

func (*fatalRecorder) Helper() {}

func (recorder *fatalRecorder) Fatalf(format string, arguments ...any) {
	recorder.message = strings.TrimSpace(fmt.Sprintf(format, arguments...))
	runtime.Goexit()
}

func plainGit(t *testing.T, root string, arguments ...string) {
	t.Helper()
	if output, err := plainGitResult(root, arguments...); err != nil {
		t.Fatalf("git %s: %v: %s", strings.Join(arguments, " "), err, output)
	}
}

// plainGitResult runs git with the caller's environment minus GIT_DIR,
// so the control commit sees the hostile machine setup unchanged.
func plainGitResult(root string, arguments ...string) (string, error) {
	command := exec.CommandContext(
		context.Background(),
		"git",
		append([]string{"-C", root}, arguments...)...,
	)
	environment := []string{}
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "GIT_DIR=") {
			environment = append(environment, entry)
		}
	}
	command.Env = environment
	output, err := command.CombinedOutput()
	return string(output), err
}
