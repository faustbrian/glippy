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
	if analysis.RunUnitcheckerMode(os.Getenv(analysis.UnitcheckerModeEnvironment)) {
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
	ctx, stop := signal.NotifyContext(context.Background(), cancelSignals(signal.Ignored)...)
	ctx = analysis.WithPackageFactAnalyzerRunner(ctx, runner)
	exitCode := cli.RunContext(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	stop()
	os.Exit(exitCode)
}

// cancelSignals returns the signals that cancel a run. go vet runs in its
// own process group, which a hangup of the terminal does not reach, so a
// hangup cancels the run, and cancelling stops go vet. A hangup is left out
// when glippy started with it ignored, as under nohup, since handling it
// would end such a run when the terminal closes.
func cancelSignals(ignored func(os.Signal) bool) []os.Signal {
	result := []os.Signal{os.Interrupt, syscall.SIGTERM}
	if !ignored(syscall.SIGHUP) {
		result = append(result, syscall.SIGHUP)
	}
	return result
}
