package cli

import (
	"os"
	"testing"
)

// TestMain clears the colour environment so exact-output tests see the plain
// text reporters whatever the shell running them exports.
func TestMain(m *testing.M) {
	for _, name := range []string{"NO_COLOR", "CLICOLOR_FORCE", "FORCE_COLOR"} {
		if err := os.Unsetenv(name); err != nil {
			panic(err)
		}
	}
	os.Exit(m.Run())
}
