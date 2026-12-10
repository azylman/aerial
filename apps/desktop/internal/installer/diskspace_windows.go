//go:build windows

package installer

import (
	"github.com/samber/oops"
	"golang.org/x/sys/windows"
)

func defaultDiskSpaceChecker(dir string) (uint64, error) {
	pathPtr, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return 0, oops.In(errDomain).With("dir", dir).Wrapf(err, "encode path for GetDiskFreeSpaceEx")
	}
	var freeBytesAvailable, totalNumberOfBytes, totalNumberOfFreeBytes uint64
	if err := windows.GetDiskFreeSpaceEx(pathPtr, &freeBytesAvailable, &totalNumberOfBytes, &totalNumberOfFreeBytes); err != nil {
		return 0, oops.In(errDomain).With("dir", dir).Wrapf(err, "GetDiskFreeSpaceEx failed")
	}
	return freeBytesAvailable, nil
}
