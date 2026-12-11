package main

import (
	"os"
	"slices"
	"syscall"
	"testing"
)

// TestCancelSignalsKeepAnIgnoredHangupIgnored covers runs under nohup: a
// hangup glippy started with ignored stays ignored, so closing the terminal
// does not cancel the run, while otherwise a hangup cancels it.
func TestCancelSignalsKeepAnIgnoredHangupIgnored(t *testing.T) {
	t.Parallel()

	hangup := os.Signal(syscall.SIGHUP)
	if !slices.Contains(
		cancelSignals(
			func(os.Signal) bool {
				return false
			},
		),
		hangup,
	) {
		t.Fatal("a hangup does not cancel a run that did not ignore it")
	}
	ignored := func(signal os.Signal) bool {
		return signal == hangup
	}
	if slices.Contains(cancelSignals(ignored), hangup) {
		t.Fatal("a hangup ignored at start would cancel the run")
	}
}
