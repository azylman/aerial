//go:build !windows

package vm

import "os/exec"

func configureCmdSysProcAttr(*exec.Cmd) {}
