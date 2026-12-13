package vm

import "github.com/samber/oops"

const bytesPerGiB uint64 = 1024 * 1024 * 1024

// HostResources reports the detected physical CPU and memory capacity of the host machine.
type HostResources struct {
	CPUs      int `json:"cpus"`
	MemoryGiB int `json:"memory_gib"`
}

// ResourceLimits defines the host-capped inclusive CPU and memory bounds for the local VM.
type ResourceLimits struct {
	MinCPUs       int `json:"min_cpus"`
	MaxCPUs       int `json:"max_cpus"`
	MinMemoryGiB  int `json:"min_memory_gib"`
	MaxMemoryGiB  int `json:"max_memory_gib"`
	HostCPUs      int `json:"host_cpus"`
	HostMemoryGiB int `json:"host_memory_gib"`
}

// VMResources represents a configured CPU core count and memory allocation in GiB.
type VMResources struct {
	CPUs      int `json:"cpus"`
	MemoryGiB int `json:"memory_gib"`
}

// ComputeResourceLimits derives monotonic, host-capped VM resource bounds from host capacity.
func ComputeResourceLimits(host HostResources) ResourceLimits {
	hostCPUs := host.CPUs
	if hostCPUs <= 0 {
		hostCPUs = DefaultCPUs
	}
	hostMem := host.MemoryGiB
	if hostMem <= 0 {
		hostMem = DefaultMemoryGiB
	}

	maxCPUs := max(1, hostCPUs)
	minCPUs := min(CompactCPUs, maxCPUs)

	reserve := 0
	if hostMem >= 4 {
		reserve = min(4, max(2, hostMem/6))
	}
	maxMem := max(1, hostMem-reserve)
	if maxMem > hostMem {
		maxMem = hostMem
	}
	minMem := min(4, maxMem)

	return ResourceLimits{
		MinCPUs:       minCPUs,
		MaxCPUs:       maxCPUs,
		MinMemoryGiB:  minMem,
		MaxMemoryGiB:  maxMem,
		HostCPUs:      hostCPUs,
		HostMemoryGiB: hostMem,
	}
}

// ValidateVMResources checks that res falls within limits.
func ValidateVMResources(res VMResources, limits ResourceLimits) error {
	if res.CPUs < limits.MinCPUs || res.CPUs > limits.MaxCPUs {
		return oops.In(errDomain).
			With("cpus", res.CPUs).
			With("min_cpus", limits.MinCPUs).
			With("max_cpus", limits.MaxCPUs).
			Errorf("VM CPUs %d must be between %d and %d", res.CPUs, limits.MinCPUs, limits.MaxCPUs)
	}
	if res.MemoryGiB < limits.MinMemoryGiB || res.MemoryGiB > limits.MaxMemoryGiB {
		return oops.In(errDomain).
			With("memory_gib", res.MemoryGiB).
			With("min_memory_gib", limits.MinMemoryGiB).
			With("max_memory_gib", limits.MaxMemoryGiB).
			Errorf("VM memory %d GiB must be between %d and %d GiB", res.MemoryGiB, limits.MinMemoryGiB, limits.MaxMemoryGiB)
	}
	return nil
}

// ClampVMResources clamps res into limits and reports whether any field was adjusted.
func ClampVMResources(res VMResources, limits ResourceLimits) (VMResources, bool) {
	clamped := res
	if clamped.CPUs < limits.MinCPUs {
		clamped.CPUs = limits.MinCPUs
	} else if clamped.CPUs > limits.MaxCPUs {
		clamped.CPUs = limits.MaxCPUs
	}
	if clamped.MemoryGiB < limits.MinMemoryGiB {
		clamped.MemoryGiB = limits.MinMemoryGiB
	} else if clamped.MemoryGiB > limits.MaxMemoryGiB {
		clamped.MemoryGiB = limits.MaxMemoryGiB
	}
	return clamped, clamped != res
}
