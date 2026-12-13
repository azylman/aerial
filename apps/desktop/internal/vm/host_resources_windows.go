//go:build windows

package vm

import (
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

type memoryStatusEx struct {
	dwLength                uint32
	dwMemoryLoad            uint32
	ullTotalPhys            uint64
	ullAvailPhys            uint64
	ullTotalPageFile        uint64
	ullAvailPageFile        uint64
	ullTotalVirtual         uint64
	ullAvailVirtual         uint64
	ullAvailExtendedVirtual uint64
}

var procGlobalMemoryStatusEx = windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalMemoryStatusEx")

// DetectHostResources returns the host's logical CPU count and physical RAM in GiB on Windows.
func DetectHostResources() HostResources {
	var memGiB int
	var ms memoryStatusEx
	ms.dwLength = uint32(unsafe.Sizeof(ms))
	ret, _, _ := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&ms)))
	if ret != 0 {
		memGiB = int(ms.ullTotalPhys / bytesPerGiB)
	}
	return HostResources{
		CPUs:      runtime.NumCPU(),
		MemoryGiB: memGiB,
	}
}
