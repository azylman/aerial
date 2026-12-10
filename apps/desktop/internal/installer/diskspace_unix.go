//go:build !windows

package installer

import (
	"syscall"

	"github.com/samber/oops"
)

func defaultDiskSpaceChecker(dir string) (uint64, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(dir, &stat); err != nil {
		return 0, oops.In(errDomain).With("dir", dir).Wrapf(err, "statfs failed")
	}
	return stat.Bavail * uint64(stat.Bsize), nil
}
