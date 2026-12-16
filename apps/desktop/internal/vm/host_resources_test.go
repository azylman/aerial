package vm

import (
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestComputeResourceLimits(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		host HostResources
		want ResourceLimits
	}{
		{
			name: "zero-value fallback host",
			host: HostResources{},
			want: ResourceLimits{
				MinCPUs:       CompactCPUs,
				MaxCPUs:       DefaultCPUs,
				MinMemoryGiB:  4,
				MaxMemoryGiB:  14,
				HostCPUs:      DefaultCPUs,
				HostMemoryGiB: DefaultMemoryGiB,
			},
		},
		{
			name: "1-core 2 GiB host",
			host: HostResources{CPUs: 1, MemoryGiB: 2},
			want: ResourceLimits{
				MinCPUs:       1,
				MaxCPUs:       1,
				MinMemoryGiB:  2,
				MaxMemoryGiB:  2,
				HostCPUs:      1,
				HostMemoryGiB: 2,
			},
		},
		{
			name: "8 GiB host",
			host: HostResources{CPUs: 4, MemoryGiB: 8},
			want: ResourceLimits{
				MinCPUs:       2,
				MaxCPUs:       4,
				MinMemoryGiB:  4,
				MaxMemoryGiB:  6,
				HostCPUs:      4,
				HostMemoryGiB: 8,
			},
		},
		{
			name: "16 GiB host",
			host: HostResources{CPUs: 8, MemoryGiB: 16},
			want: ResourceLimits{
				MinCPUs:       2,
				MaxCPUs:       8,
				MinMemoryGiB:  4,
				MaxMemoryGiB:  14,
				HostCPUs:      8,
				HostMemoryGiB: 16,
			},
		},
		{
			name: "23 GiB host",
			host: HostResources{CPUs: 10, MemoryGiB: 23},
			want: ResourceLimits{
				MinCPUs:       2,
				MaxCPUs:       10,
				MinMemoryGiB:  4,
				MaxMemoryGiB:  20,
				HostCPUs:      10,
				HostMemoryGiB: 23,
			},
		},
		{
			name: "64 GiB host",
			host: HostResources{CPUs: 16, MemoryGiB: 64},
			want: ResourceLimits{
				MinCPUs:       2,
				MaxCPUs:       16,
				MinMemoryGiB:  4,
				MaxMemoryGiB:  60,
				HostCPUs:      16,
				HostMemoryGiB: 64,
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := ComputeResourceLimits(tc.host)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestComputeResourceLimits_MonotonicMemory(t *testing.T) {
	t.Parallel()

	prev := 0
	for mem := 4; mem <= 128; mem++ {
		lim := ComputeResourceLimits(HostResources{CPUs: 8, MemoryGiB: mem})
		assert.GreaterOrEqual(t, lim.MaxMemoryGiB, prev, "max memory regressed at %d GiB", mem)
		assert.LessOrEqual(t, lim.MaxMemoryGiB, mem, "max memory exceeded host at %d GiB", mem)
		prev = lim.MaxMemoryGiB
	}
}

func TestValidateAndClampVMResources(t *testing.T) {
	t.Parallel()

	limits := ComputeResourceLimits(HostResources{CPUs: 8, MemoryGiB: 16})

	require.NoError(t, ValidateVMResources(VMResources{CPUs: 4, MemoryGiB: 10}, limits))
	require.ErrorContains(t, ValidateVMResources(VMResources{CPUs: 1, MemoryGiB: 10}, limits), "VM CPUs")
	require.ErrorContains(t, ValidateVMResources(VMResources{CPUs: 9, MemoryGiB: 10}, limits), "VM CPUs")
	require.ErrorContains(t, ValidateVMResources(VMResources{CPUs: 4, MemoryGiB: 3}, limits), "VM memory")
	require.ErrorContains(t, ValidateVMResources(VMResources{CPUs: 4, MemoryGiB: 15}, limits), "VM memory")

	clamped, changed := ClampVMResources(VMResources{CPUs: 4, MemoryGiB: 10}, limits)
	assert.False(t, changed)
	assert.Equal(t, VMResources{CPUs: 4, MemoryGiB: 10}, clamped)

	clamped, changed = ClampVMResources(VMResources{CPUs: 1, MemoryGiB: 20}, limits)
	assert.True(t, changed)
	assert.Equal(t, VMResources{CPUs: 2, MemoryGiB: 14}, clamped)

	clamped, changed = ClampVMResources(VMResources{CPUs: 12, MemoryGiB: 2}, limits)
	assert.True(t, changed)
	assert.Equal(t, VMResources{CPUs: 8, MemoryGiB: 4}, clamped)

	// Default 4 CPU / 16 GiB degrades to 4 CPU / 14 GiB on a 16 GiB host.
	clamped, changed = ClampVMResources(VMResources{CPUs: DefaultCPUs, MemoryGiB: DefaultMemoryGiB}, limits)
	assert.True(t, changed)
	assert.Equal(t, VMResources{CPUs: 4, MemoryGiB: 14}, clamped)

	// Default 4 CPU / 16 GiB degrades to 2 CPU / 6 GiB on an 8 GiB / 2-core host.
	smallLimits := ComputeResourceLimits(HostResources{CPUs: 2, MemoryGiB: 8})
	clamped, changed = ClampVMResources(VMResources{CPUs: DefaultCPUs, MemoryGiB: DefaultMemoryGiB}, smallLimits)
	assert.True(t, changed)
	assert.Equal(t, VMResources{CPUs: 2, MemoryGiB: 6}, clamped)
}

func TestDetectHostResources(t *testing.T) {
	t.Parallel()

	got := DetectHostResources()
	assert.GreaterOrEqual(t, got.CPUs, 1)
	if runtime.GOOS == "linux" || runtime.GOOS == "darwin" {
		assert.Greater(t, got.MemoryGiB, 0)
	}
}
