//go:build !windows

package runner

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRunnerPosix_ProcessGroupAndSignalHelpers(t *testing.T) {
	origGetEuid := getEuid
	defer func() { getEuid = origGetEuid }()

	getEuid = func() int { return 1000 }
	cmdPgid := &exec.Cmd{}
	configureSysProcAttr(cmdPgid)
	if assert.NotNil(t, cmdPgid.SysProcAttr) {
		assert.True(t, cmdPgid.SysProcAttr.Setpgid, "expected SysProcAttr.Setpgid=true for non-root")
		assert.Nil(t, cmdPgid.SysProcAttr.Credential, "expected nil Credential for non-root")
	}

	getEuid = func() int { return 0 }
	cmdRoot := &exec.Cmd{}
	configureSysProcAttr(cmdRoot)
	require.NotNil(t, cmdRoot.SysProcAttr)
	assert.True(t, cmdRoot.SysProcAttr.Setpgid, "expected SysProcAttr.Setpgid=true")
	if assert.NotNil(t, cmdRoot.SysProcAttr.Credential, "expected Credential for root") {
		assert.Equal(t, uint32(agyUnprivilegedUID), cmdRoot.SysProcAttr.Credential.Uid, "Credential UID for root")
		assert.Equal(t, uint32(agyUnprivilegedGID), cmdRoot.SysProcAttr.Credential.Gid, "Credential GID for root")
	}

	assert.False(t, isIgnorableKillError(nil), "isIgnorableKillError(nil)")
	assert.True(t, isIgnorableKillError(os.ErrProcessDone), "isIgnorableKillError(os.ErrProcessDone)")
	assert.True(t, isIgnorableKillError(syscall.ESRCH), "isIgnorableKillError(syscall.ESRCH)")
	assert.False(t, isIgnorableKillError(errors.New("other error")), "isIgnorableKillError(other)")

	for _, c := range []*exec.Cmd{nil, {}, {Process: &os.Process{Pid: -1}}, {Process: &os.Process{Pid: 0}}} {
		killProcessGroup(c)
	}

	var mockKills int
	mockCmd := &exec.Cmd{Process: &os.Process{Pid: 98765}}
	killProcessGroupWith(mockCmd, func(pid int, sig syscall.Signal) error {
		assert.Equal(t, -98765, pid, "unexpected sigkill pid")
		assert.Equal(t, syscall.SIGKILL, sig, "unexpected sigkill signal")
		mockKills++
		return errors.New("sigkill")
	}, func(*os.Process) error {
		mockKills++
		return errors.New("prockill")
	})
	assert.Equal(t, 2, mockKills, "expected 2 mock kills")
}
