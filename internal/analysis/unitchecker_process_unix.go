//go:build unix

package analysis

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// stopProcessGroupOnCancel runs go vet in its own process group and, on
// cancellation, kills the whole group. go vet has no interrupt handler of
// its own, so stopping only the go process would leave the vet tool and
// compiler processes it started running; killing the group stops them
// together, and the caller removes go vet's temporary directory.
func stopProcessGroupOnCancel(command *exec.Cmd) {
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.Cancel = func() error {
		// A process already reaped may have a reused ID by now.
		if err := command.Process.Signal(syscall.Signal(0));
			errors.Is(err, os.ErrProcessDone) {
			return err
		}
		return syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
	}
}
