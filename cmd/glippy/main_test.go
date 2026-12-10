package main

import (
	"os"
	"os/signal"
	"slices"
	"syscall"
	"testing"
)

// TestCancelSignalsKeepAnIgnoredHangupIgnored covers runs under nohup: a
// hangup glippy started with ignored stays ignored, so closing the terminal
// does not cancel the run, while otherwise a hangup cancels it.
func TestCancelSignalsKeepAnIgnoredHangupIgnored(t *testing.T) {
	if !slices.Contains(cancelSignals(), os.Signal(syscall.SIGHUP)) {
		t.Fatal("a hangup does not cancel a run that did not ignore it")
	}
	signal.Ignore(syscall.SIGHUP)
	t.Cleanup(
		func() {
			signal.Reset(syscall.SIGHUP)
		},
	)
	if slices.Contains(cancelSignals(), os.Signal(syscall.SIGHUP)) {
		t.Fatal("a hangup ignored at start would cancel the run")
	}
}
