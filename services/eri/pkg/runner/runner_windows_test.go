//go:build windows

package runner

import (
	"errors"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestConfigureSysProcAttr_Windows(t *testing.T) {
	t.Parallel()
	cmd := exec.Command("cmd.exe")
	configureSysProcAttr(cmd)
	assert.Equal(t, 3*time.Second, cmd.WaitDelay, "expected WaitDelay=3s")

	killProcessGroup(nil)
	killProcessGroup(&exec.Cmd{})

	var customKillCalled bool
	mockCmd := &exec.Cmd{Process: &os.Process{Pid: 12345}}
	killProcessGroupWith(mockCmd, func(p *os.Process) error {
		customKillCalled = true
		return errors.New("simulated kill error")
	})
	assert.True(t, customKillCalled, "expected custom kill func called")
}
