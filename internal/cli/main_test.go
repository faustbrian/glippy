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
	// The analysis cache is on by default; tests keep it out of the user's
	// cache directory.
	cacheRoot, err := os.MkdirTemp("", "glippy-cli-test-cache-*")
	if err != nil {
		panic(err)
	}
	if err := os.Setenv("GLIPPY_CACHE_DIR", cacheRoot); err != nil {
		panic(err)
	}
	code := m.Run()
	_ = os.RemoveAll(cacheRoot)
	os.Exit(code)
}
