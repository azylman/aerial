//go:build linux

package vm

import (
	"runtime"

	"golang.org/x/sys/unix"
)

// DetectHostResources returns the host's logical CPU count and physical RAM in GiB on Linux.
func DetectHostResources() HostResources {
	var memGiB int
	var info unix.Sysinfo_t
	if err := unix.Sysinfo(&info); err == nil {
		totalBytes := uint64(info.Totalram) * uint64(info.Unit)
		memGiB = int(totalBytes / bytesPerGiB)
	}
	return HostResources{
		CPUs:      runtime.NumCPU(),
		MemoryGiB: memGiB,
	}
}
