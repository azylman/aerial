package main

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

func resolveCovdataBin() string {
	if envBin := os.Getenv("COVDATA_BIN"); envBin != "" {
		return envBin
	}
	const defaultBin = "/usr/local/bin/covdata"
	if _, err := os.Stat(defaultBin); err == nil {
		return defaultBin
	}
	if selfExe, err := os.Executable(); err == nil {
		sibling := filepath.Join(filepath.Dir(selfExe), "covdata")
		if _, statErr := os.Stat(sibling); statErr == nil {
			return sibling
		}
	}
	return defaultBin
}

func main() {
	args := os.Args[1:]
	if len(args) > 0 && args[0] == "tool" {
		args = args[1:]
	}
	if len(args) > 0 && args[0] == "covdata" {
		args = args[1:]
	}

	covdataBin := resolveCovdataBin()
	execArgs := append([]string{covdataBin}, args...)
	//nolint:gosec // G702: covdataBin is resolved from trusted container paths or COVDATA_BIN.
	if err := syscall.Exec(covdataBin, execArgs, os.Environ()); err != nil {
		fmt.Fprintf(os.Stderr, "failed to exec %s: %v\n", covdataBin, err)
		os.Exit(1)
	}
}
