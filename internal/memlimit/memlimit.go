// Package memlimit sets the Go runtime's soft memory limit from the memory
// limit of the container the process runs in, so the garbage collector works
// harder as the heap nears that limit instead of letting a burst of large
// allocations take the process past it. Without a limit the runtime only
// collects when the heap has doubled since the last collection, which under a
// container limit ends in an OOM kill.
package memlimit

import (
	"bufio"
	"bytes"
	"io/fs"
	"path"
	"runtime/debug"
	"strconv"
	"strings"
)

// unlimitedFrom is the smallest cgroup value read as no limit: cgroup v1
// reports "no limit" as a page-aligned value just under 2^63.
const unlimitedFrom = 1 << 62

// Decision is what Apply did.
type Decision struct {
	// Limit is the runtime's soft memory limit afterwards, 0 when Apply left
	// none.
	Limit int64
	// Cgroup is the container's memory limit, 0 when none was found.
	Cgroup int64
	// Reason says why Apply set no limit; empty when it set one.
	Reason string
}

// Apply sets the runtime's soft memory limit to ratio of the container's
// memory limit, read from the cgroup files under fsys (the root of the file
// system). An explicit GOMEMLIMIT, which the runtime has already applied,
// always wins; a ratio of 0 or no container limit sets nothing.
func Apply(fsys fs.FS, getenv func(string) string, ratio float64) Decision {
	return apply(fsys, getenv, ratio, debug.SetMemoryLimit)
}

func apply(fsys fs.FS, getenv func(string) string, ratio float64, set func(int64) int64) Decision {
	if getenv("GOMEMLIMIT") != "" {
		return Decision{Limit: set(-1), Reason: "GOMEMLIMIT is set"}
	}
	if ratio <= 0 {
		return Decision{Reason: "disabled by KURRA_MEMORY_LIMIT_RATIO=0"}
	}
	limit, ok := CgroupLimit(fsys)
	if !ok {
		return Decision{Reason: "no container memory limit found"}
	}
	soft := int64(float64(limit) * min(ratio, 1))
	set(soft)
	return Decision{Limit: soft, Cgroup: limit}
}

// CgroupLimit returns the memory limit of the process's cgroup, the lowest
// one set on it or on any ancestor visible under fsys. cgroup v2 is read
// first, then v1. ok is false when there is no limit.
func CgroupLimit(fsys fs.FS) (limit int64, ok bool) {
	v2, v1 := cgroupPaths(fsys)
	if limit, ok := lowestLimit(fsys, "sys/fs/cgroup", v2, "memory.max"); ok {
		return limit, true
	}
	return lowestLimit(fsys, "sys/fs/cgroup/memory", v1, "memory.limit_in_bytes")
}

// cgroupPaths reads the process's cgroup v2 path and the path of its v1
// memory controller from /proc/self/cgroup; "/" for one it does not list.
func cgroupPaths(fsys fs.FS) (v2, v1 string) {
	v2, v1 = "/", "/"
	data, err := fs.ReadFile(fsys, "proc/self/cgroup")
	if err != nil {
		return v2, v1
	}
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		// hierarchy-id:controllers:path
		parts := strings.SplitN(sc.Text(), ":", 3)
		if len(parts) != 3 {
			continue
		}
		switch {
		case parts[0] == "0" && parts[1] == "":
			v2 = parts[2]
		case containsController(parts[1], "memory"):
			v1 = parts[2]
		}
	}
	return v2, v1
}

func containsController(list, name string) bool {
	for c := range strings.SplitSeq(list, ",") {
		if c == name {
			return true
		}
	}
	return false
}

// lowestLimit reads file in the cgroup at p under mount and in each of its
// ancestors up to the mount itself, and returns the lowest limit set. Inside
// a cgroup namespace, or a container that mounts its own cgroup at the root,
// only the mount itself exists, and it is the container's.
func lowestLimit(fsys fs.FS, mount, p, file string) (int64, bool) {
	var (
		lowest int64
		found  bool
	)
	for dir := path.Clean("/" + p); ; dir = path.Dir(dir) {
		if v, ok := readLimit(fsys, path.Join(mount, dir, file)); ok && (!found || v < lowest) {
			lowest, found = v, true
		}
		if dir == "/" {
			return lowest, found
		}
	}
}

// readLimit reads one limit file; "max", unlimited and unreadable values are
// not a limit.
func readLimit(fsys fs.FS, name string) (int64, bool) {
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		return 0, false
	}
	s := strings.TrimSpace(string(data))
	if s == "max" {
		return 0, false
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil || v <= 0 || v >= unlimitedFrom {
		return 0, false
	}
	return v, true
}
