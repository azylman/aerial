//go:build darwin

package main

import (
	"context"
	"os/exec"
	"time"
)

const batteryDetectTimeout = 2 * time.Second

// DetectMacHasBattery reports whether this Mac has an internal battery.
// Command failures or timeouts conservatively return true (laptop default).
func DetectMacHasBattery() bool {
	ctx, cancel := context.WithTimeout(context.Background(), batteryDetectTimeout)
	defer cancel()

	out, err := exec.CommandContext(ctx, "ioreg", "-c", "AppleSmartBattery", "-r").Output()
	if err != nil {
		return true
	}
	return parseHasInternalBattery(string(out))
}
