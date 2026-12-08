// Package memlimit gives the Go runtime a soft memory limit inside a
// memory-limited Linux container, so garbage collection runs before the
// container's limit kills the process.
package memlimit

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strconv"
	"strings"
)

// The soft limit is this share of the cgroup limit. The soft limit already
// covers all memory the Go runtime of this process manages; the rest leaves
// room for the binary, kernel memory and the other processes charged to the
// same cgroup, such as go list, which the soft limit does not count.
const (
	shareNumerator = 8
	shareDenominator = 10
)

// unlimitedV1 is a threshold below every cgroup v1 memory.limit_in_bytes
// value that means no limit: the kernel reports the maximum int64 rounded
// down to its page size.
const unlimitedV1 = int64(1) << 62

// Limit returns the soft limit to set for the cgroup limit read from root,
// the root of the Linux file system, and whether one applies. It returns no
// limit when the process is in no memory-limited cgroup.
func Limit(root fs.FS) (int64, bool, error) {
	membership, err := fs.ReadFile(root, "proc/self/cgroup")
	if errors.Is(err, fs.ErrNotExist) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("read /proc/self/cgroup: %w", err)
	}
	limit, found, err := cgroupLimit(root, membership)
	if err != nil || !found {
		return 0, false, err
	}
	return limit / shareDenominator * shareNumerator, true, nil
}

// cgroupLimit returns the tightest memory limit on the process's cgroup and
// its ancestors, for cgroup v2 or, without it, the v1 memory controller.
func cgroupLimit(root fs.FS, membership []byte) (int64, bool, error) {
	var unified, memory string
	var hasUnified, hasMemory bool
	scanner := bufio.NewScanner(bytes.NewReader(membership))
	for scanner.Scan() {
		fields := strings.SplitN(scanner.Text(), ":", 3)
		if len(fields) != 3 {
			return 0, false, fmt.Errorf(
				"malformed line %q in /proc/self/cgroup",
				scanner.Text(),
			)
		}
		if fields[0] == "0" && fields[1] == "" {
			unified, hasUnified = fields[2], true
		}
		for _, controller := range strings.Split(fields[1], ",") {
			if controller == "memory" {
				memory, hasMemory = fields[2], true
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return 0, false, fmt.Errorf("read /proc/self/cgroup: %w", err)
	}
	if hasUnified {
		limit, found, err := tightestLimit(root, "sys/fs/cgroup", unified, "memory.max")
		if err != nil || found {
			return limit, found, err
		}
	}
	if hasMemory {
		return tightestLimit(root, "sys/fs/cgroup/memory", memory, "memory.limit_in_bytes")
	}
	return 0, false, nil
}

// tightestLimit reads file in the cgroup directory for group under mount and
// in each ancestor up to the mount, and returns the smallest limit found.
//
// It assumes the mount shows the hierarchy from the group path's root, which
// holds for a private cgroup namespace and for a container whose cgroup is
// mounted as the root, where only the mount root's own file exists. Without
// reading /proc/self/mountinfo it can misread a same-named directory under a
// mount whose root is a deeper cgroup, such as docker-in-docker on cgroup v1;
// taking the smallest limit then only makes garbage collection run sooner. A
// group outside the cgroup namespace root, shown as a path starting with "..",
// has no visible ancestors, so it reports no limit.
func tightestLimit(root fs.FS, mount, group, file string) (int64, bool, error) {
	if group == ".." ||
		group == "/.." ||
		strings.HasPrefix(group, "../") ||
		strings.HasPrefix(group, "/../") {
		return 0, false, nil
	}
	var limit int64
	found := false
	directory := path.Clean("/" + group)
	for {
		value, present, err := readLimit(root, path.Join(mount, directory, file))
		if err != nil {
			return 0, false, err
		}
		if present && (!found || value < limit) {
			limit, found = value, true
		}
		if directory == "/" {
			return limit, found, nil
		}
		directory = path.Dir(directory)
	}
}

// readLimit reads one limit file. "max" and the v1 unlimited value are no
// limit, and so is a missing file.
func readLimit(root fs.FS, name string) (int64, bool, error) {
	content, err := fs.ReadFile(root, name)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("read /%s: %w", name, err)
	}
	text := strings.TrimSpace(string(content))
	if text == "max" {
		return 0, false, nil
	}
	value, err := strconv.ParseInt(text, 10, 64)
	if err != nil || value <= 0 {
		return 0, false, fmt.Errorf("malformed memory limit %q in /%s", text, name)
	}
	if value >= unlimitedV1 {
		return 0, false, nil
	}
	return value, true, nil
}
