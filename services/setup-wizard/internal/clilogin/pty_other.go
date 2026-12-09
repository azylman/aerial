//go:build !linux

package clilogin

import (
	"os"
	"os/exec"

	"github.com/samber/oops"
)

func openPTY() (*os.File, *os.File, error) {
	return nil, nil, oops.In(errDomain).New("pty allocation is only supported on linux")
}

func setPTYSysProcAttr(_ *exec.Cmd) {}
