//go:build unix

package analysis

import (
	"os"
	"syscall"
)

// fileInode returns a file's inode number, or zero when the platform does
// not report one.
func fileInode(info os.FileInfo) uint64 {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0
	}
	return uint64(stat.Ino)
}
