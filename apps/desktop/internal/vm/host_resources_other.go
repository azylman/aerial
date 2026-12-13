//go:build !darwin && !linux && !windows

package vm

import "runtime"

// DetectHostResources returns a best-effort CPU count with zero memory (triggering fallback defaults).
func DetectHostResources() HostResources {
	return HostResources{
		CPUs:      runtime.NumCPU(),
		MemoryGiB: 0,
	}
}
