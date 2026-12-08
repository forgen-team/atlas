package main

import (
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
)

// memLimitShare is the part of the container's memory limit the Go heap is
// held to: the rest is the wasm parser memory outside its accounting, the
// runtime's own and the page cache of the workspace database.
const memLimitShare = 0.8

// setMemoryLimit holds the Go heap under the container's memory limit (cgroup
// v2 memory.max, else v1 memory.limit_in_bytes) unless GOMEMLIMIT says
// otherwise. Without it the GC lets the heap reach twice the live data and
// a job that fits the limit was killed (the policy job: 220MB live, killed
// at 512MB).
func setMemoryLimit() {
	if os.Getenv("GOMEMLIMIT") != "" {
		return
	}
	if limit := cgroupMemoryLimit("/sys/fs/cgroup"); limit > 0 {
		debug.SetMemoryLimit(int64(float64(limit) * memLimitShare))
	}
}

// cgroupMemoryLimit is the memory limit under root in bytes, 0 when there is
// none (no cgroup files, "max", or v1's "unlimited" page-counter value).
func cgroupMemoryLimit(root string) int64 {
	for _, name := range []string{"memory.max", filepath.Join("memory", "memory.limit_in_bytes")} {
		b, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			continue
		}
		v, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
		if err != nil || v <= 0 || v >= 1<<60 {
			return 0
		}
		return v
	}
	return 0
}
