//go:build !unix

package analysis

import "os"

// fileInode returns zero: this platform reports no inode number, so a
// file is identified by its path, size and modification time alone.
func fileInode(os.FileInfo) uint64 {
	return 0
}
