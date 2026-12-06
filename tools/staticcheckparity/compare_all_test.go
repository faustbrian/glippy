package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runCompareAll(t *testing.T, mono, golib string) (int, string) {
	t.Helper()
	command := exec.Command(
		"sh",
		"compare-all.sh",
		mono,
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

func TestCompareAllRejectsMonoOutsideGit(t *testing.T) {
	t.Parallel()

	mono := t.TempDir()
	if err := os.WriteFile(filepath.Join(mono, "go.mod"), []byte("module m\n"), 0o600);
		err != nil {
		t.Fatal(err)
	}
	code, output := runCompareAll(t, mono, t.TempDir())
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

	mono := t.TempDir()
	if output, err := exec.Command("git", "-C", mono, "init", "-q").CombinedOutput();
		err != nil {
		t.Fatalf("git init: %v: %s", err, output)
	}
	code, output := runCompareAll(t, mono, t.TempDir())
	if code != 1 || !strings.Contains(output, "no modules found") {
		t.Fatalf("compare-all without modules = %d, %q", code, output)
	}
}
