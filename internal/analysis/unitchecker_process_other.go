//go:build !unix

package analysis

import "os/exec"

// stopProcessGroupOnCancel keeps the default cancellation, which kills the
// go process.
func stopProcessGroupOnCancel(*exec.Cmd) {}
