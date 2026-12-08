package memlimit

import (
	"io/fs"
	"os"
	"runtime"
	"runtime/debug"
)

// Apply sets the soft limit from Limit when the process runs on Linux and
// GOMEMLIMIT is unset, and returns the limit it set. An explicit GOMEMLIMIT,
// including off, always wins.
func Apply() (int64, bool, error) {
	return apply(runtime.GOOS, os.Getenv("GOMEMLIMIT"), os.DirFS("/"), debug.SetMemoryLimit)
}

func apply(goos string, configured string, root fs.FS, set func(int64) int64) (int64, bool, error) {
	if goos != "linux" || configured != "" {
		return 0, false, nil
	}
	limit, found, err := Limit(root)
	if err != nil || !found {
		return 0, false, err
	}
	set(limit)
	return limit, true, nil
}
