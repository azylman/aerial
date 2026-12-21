//go:build windows

package installer

import "github.com/samber/oops"

// SpawnDetachedUpdater is unsupported on Windows.
func SpawnDetachedUpdater(_ MacUpdaterArgs) error {
	return oops.In(errDomain).New("macOS self-update is not supported on Windows")
}
