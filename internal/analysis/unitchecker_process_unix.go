//go:build unix

package analysis

import (
	"os/exec"
	"syscall"
	"time"
)

// unitcheckerStopDelay bounds how long a stopped go vet may take to exit
// before it is killed.
const unitcheckerStopDelay = 5 * time.Second

// stopProcessGroupOnCancel runs a command in its own process group and, on
// cancellation, interrupts the whole group: go vet and the vet tool and
// compiler processes it started stop together, and go removes its work
// directory as it exits. A group that has not exited after
// unitcheckerStopDelay has its go process killed.
func stopProcessGroupOnCancel(command *exec.Cmd) {
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.Cancel = func() error {
		return syscall.Kill(-command.Process.Pid, syscall.SIGINT)
	}
	command.WaitDelay = unitcheckerStopDelay
}
