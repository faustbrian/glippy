//go:build !darwin && !linux

package cli

import "io"

// isTerminal reports no terminal where Glippy cannot detect one, so output
// stays plain unless colour is forced.
func isTerminal(io.Writer) bool {
	return false
}
