package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/cli"
	"github.com/faustbrian/glippy/internal/memlimit"
	"github.com/faustbrian/glippy/internal/rulecatalog"
)

func main() {
	// Inside a memory-limited Linux container, collect garbage before the
	// container's limit kills the process.
	if _, _, err := memlimit.Apply(); err != nil {
		_, _ = fmt.Fprintf(
			os.Stderr,
			"glippy: set memory limit: %v (set GOMEMLIMIT, or GOMEMLIMIT=off, to skip cgroup detection)\n",
			err,
		)
		os.Exit(cli.ExitInternalError)
	}
	handled, err := analysis.RunUnitcheckerMode(
		os.Getenv(analysis.UnitcheckerModeEnvironment),
		os.Args[1:],
		rulecatalog.NewRegistry,
	)
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "glippy: run vet analyzers: %v\n", err)
		os.Exit(cli.ExitInternalError)
	}
	if handled {
		return
	}
	executable, err := os.Executable()
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "glippy: identify executable: %v\n", err)
		os.Exit(cli.ExitInternalError)
	}
	runner, err := analysis.NewUnitcheckerFactAnalyzerRunner(
		analysis.UnitcheckerFactAnalyzerRunnerOptions{Executable: executable},
	)
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "glippy: configure analyzer runner: %v\n", err)
		os.Exit(cli.ExitInternalError)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	ctx = analysis.WithPackageFactAnalyzerRunner(ctx, runner)
	exitCode := cli.RunContext(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	stop()
	os.Exit(exitCode)
}
