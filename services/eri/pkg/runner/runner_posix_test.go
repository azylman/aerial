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
	t.Parallel()
	cmdPgid := &exec.Cmd{}
	configureSysProcAttr(cmdPgid)
	require.NotNil(t, cmdPgid.SysProcAttr)
	assert.True(t, cmdPgid.SysProcAttr.Setpgid, "expected SysProcAttr.Setpgid=true")
	assert.Nil(t, cmdPgid.SysProcAttr.Credential, "expected nil Credential")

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
