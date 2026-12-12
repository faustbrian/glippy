//go:build unix

package analysis

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/faustbrian/glippy/internal/source"
)

// TestUnitcheckerPrefetchStopsAnUnclaimedGoVet covers a run whose analyzer
// never asks for the prefetched output: releasing the run stops go vet
// together with the processes it started, removes its temporary directory,
// and returns once all of that is done; releasing again does nothing.
func TestUnitcheckerPrefetchStopsAnUnclaimedGoVet(t *testing.T) {
	root := t.TempDir()
	marks := filepath.Join(root, "marks")
	goBinary := filepath.Join(root, "go")
	// Like go vet, the fake has no interrupt handler and starts a child
	// that outlives it unless the child is stopped too.
	script := "#!/bin/sh\n" +
		"sleep 30 &\n" +
		"echo \"$! $GOTMPDIR\" >> \"$GLIPPY_TEST_MARKS\"\n" +
		"wait\n"
	if err := os.WriteFile(goBinary, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	runner, err := NewUnitcheckerFactAnalyzerRunner(
		UnitcheckerFactAnalyzerRunnerOptions{Executable: "/opt/glippy", GoBinary: goBinary},
	)
	if err != nil {
		t.Fatal(err)
	}
	options := PackageLoadOptions{
		Dir: root,
		Patterns: []string{"./..."},
		Tests: true,
		ModuleMode: ModuleReadonly,
		Env: append(os.Environ(), "GLIPPY_TEST_MARKS=" + marks),
	}
	unitchecker := runner.(*unitcheckerFactAnalyzerRunner)
	_, release, _ := unitchecker.prefetchPackageFactAnalyzer(context.Background(), options)
	t.Cleanup(release)
	var child int
	var temporary string
	for deadline := time.Now().Add(10 * time.Second); child == 0; {
		contents, err := os.ReadFile(marks)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if _, err := fmt.Sscan(string(contents), &child, &temporary); err != nil {
			if time.Now().After(deadline) {
				t.Fatal("prefetched go vet never started")
			}
			child = 0
			time.Sleep(10 * time.Millisecond)
		}
	}
	started := time.Now()
	release()
	// The child holds go vet's output open until it exits, so a release
	// before the kill fallback shows the child was stopped too.
	if elapsed := time.Since(started); elapsed >= unitcheckerStopDelay {
		t.Fatalf("release took %s, so go vet's child kept running", elapsed)
	}
	if _, err := os.Stat(temporary); !os.IsNotExist(err) {
		t.Fatalf(
			"go vet's temporary directory %s remains after release: %v",
			temporary,
			err,
		)
	}
	release()
}

// TestUnitcheckerKeepsOutputWhenAChildHoldsItOpen covers a go vet that
// exits successfully while a process it started keeps its output open past
// the stop delay: the run still succeeds with go vet's output.
func TestUnitcheckerKeepsOutputWhenAChildHoldsItOpen(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "sample.go")
	file, err := source.Load(path, []byte("package sample\n"))
	if err != nil {
		t.Fatal(err)
	}
	goBinary := filepath.Join(root, "go")
	script := fmt.Sprintf(
		"#!/bin/sh\nsleep %d &\nprintf '{}'\n",
		int(unitcheckerStopDelay / time.Second) + 2,
	)
	if err := os.WriteFile(goBinary, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	runner, err := NewUnitcheckerFactAnalyzerRunner(
		UnitcheckerFactAnalyzerRunnerOptions{Executable: "/opt/glippy", GoBinary: goBinary},
	)
	if err != nil {
		t.Fatal(err)
	}
	diagnostics, err := runner.RunPackageFactAnalyzer(
		context.Background(),
		PackageFactAnalyzerRequest{
			Identity: UnitcheckerPrintfIdentity,
			Analyzer: "printf",
			LoadOptions: PackageLoadOptions{
				Dir: root,
				Patterns: []string{"./..."},
				Tests: true,
				ModuleMode: ModuleReadonly,
				Env: os.Environ(),
			},
			Sources: PackageSourceSet{
				paths: []string{path},
				files: map[string]*source.File{path: file},
			},
		},
	)
	if err != nil || len(diagnostics) != 0 {
		t.Fatalf(
			"RunPackageFactAnalyzer() = %#v, %v, want no diagnostics",
			diagnostics,
			err,
		)
	}
}
