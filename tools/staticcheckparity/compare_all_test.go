package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runCompareAll(t *testing.T, apps, golib string) (int, string) {
	t.Helper()
	command := exec.Command(
		"sh",
		"compare-all.sh",
		apps,
		golib,
		filepath.Join(t.TempDir(), "out"),
	)
	output, err := command.CombinedOutput()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatal(err)
	}
	return command.ProcessState.ExitCode(), string(output)
}

func TestCompareAllRejectsAppRootOutsideGit(t *testing.T) {
	t.Parallel()

	apps := t.TempDir()
	if err := os.WriteFile(filepath.Join(apps, "go.mod"), []byte("module m\n"), 0o600);
		err != nil {
		t.Fatal(err)
	}
	code, output := runCompareAll(t, apps, t.TempDir())
	if code != 64 || !strings.Contains(output, "cannot list the modules git tracks") {
		t.Fatalf("compare-all outside Git = %d, %q", code, output)
	}
}

func TestCompareAllRejectsMissingRoot(t *testing.T) {
	t.Parallel()

	code, output := runCompareAll(t, filepath.Join(t.TempDir(), "missing"), t.TempDir())
	if code != 64 || !strings.Contains(output, "is not a directory") {
		t.Fatalf("compare-all missing root = %d, %q", code, output)
	}
}

func TestCompareAllRejectsEmptyRoots(t *testing.T) {
	t.Parallel()

	apps := t.TempDir()
	command := exec.Command("git", "-C", apps, "init", "-q")
	// Keep the machine's git config and GIT_* variables out of the fixture.
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "GIT_") {
			command.Env = append(command.Env, entry)
		}
	}
	command.Env = append(
		command.Env,
		"GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_CONFIG_NOSYSTEM=1",
	)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, output)
	}
	code, output := runCompareAll(t, apps, t.TempDir())
	if code != 1 || !strings.Contains(output, "no modules found") {
		t.Fatalf("compare-all without modules = %d, %q", code, output)
	}
}
