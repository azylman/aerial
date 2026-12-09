//go:build linux

package clilogin

import (
	"os"
	"os/exec"
	"strconv"
	"syscall"

	"github.com/samber/oops"
	"golang.org/x/sys/unix"
)

const (
	ptyCols = 2048
	ptyRows = 40
)

// openPTY allocates a Linux pseudo-terminal pair (/dev/ptmx master and /dev/pts/N slave)
// with a wide column width so long OAuth authorization URLs never wrap across lines.
func openPTY() (*os.File, *os.File, error) {
	return openPTYAt("/dev/ptmx", "/dev/pts")
}

func openPTYAt(ptmxPath, ptsDir string) (*os.File, *os.File, error) {
	master, err := os.OpenFile(ptmxPath, os.O_RDWR|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, oops.In(errDomain).With("path", ptmxPath).Wrapf(err, "open pty master")
	}

	if unlockErr := unix.IoctlSetPointerInt(int(master.Fd()), unix.TIOCSPTLCK, 0); unlockErr != nil {
		closeFile(master)
		return nil, nil, oops.In(errDomain).Wrapf(unlockErr, "unlock pty slave")
	}

	ptsNum, err := unix.IoctlGetInt(int(master.Fd()), unix.TIOCGPTN)
	if err != nil {
		closeFile(master)
		return nil, nil, oops.In(errDomain).Wrapf(err, "resolve pty slave index")
	}

	slavePath := ptsDir + "/" + strconv.Itoa(ptsNum)
	slave, err := os.OpenFile(slavePath, os.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
	if err != nil {
		closeFile(master)
		return nil, nil, oops.In(errDomain).With("slave_path", slavePath).Wrapf(err, "open pty slave")
	}

	ws := &unix.Winsize{Row: ptyRows, Col: ptyCols}
	if wsErr := unix.IoctlSetWinsize(int(slave.Fd()), unix.TIOCSWINSZ, ws); wsErr != nil {
		closeFile(slave)
		closeFile(master)
		return nil, nil, oops.In(errDomain).Wrapf(wsErr, "set pty window size")
	}

	return master, slave, nil
}

func setPTYSysProcAttr(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setsid:  true,
		Setctty: true,
		Ctty:    0,
	}
}
