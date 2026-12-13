//go:build darwin

package vm

import (
	"runtime"

	"golang.org/x/sys/unix"
)

// DetectHostResources returns the host's logical CPU count and physical RAM in GiB on macOS.
func DetectHostResources() HostResources {
	var memGiB int
	if memBytes, err := unix.SysctlUint64("hw.memsize"); err == nil {
		memGiB = int(memBytes / bytesPerGiB)
	}
	return HostResources{
		CPUs:      runtime.NumCPU(),
		MemoryGiB: memGiB,
	}
}
