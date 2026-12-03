//go:build !windows

package metrics

import (
	"os/exec"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUsageSysProcAttr(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		euid           int
		wantSetpgid    bool
		wantCredential bool
		wantUID        uint32
		wantGID        uint32
	}{
		{name: "non-root euid keeps setpgid without credential", euid: 1000, wantSetpgid: true, wantCredential: false},
		{
			name:           "root euid sets setpgid and unprivileged credential",
			euid:           0,
			wantSetpgid:    true,
			wantCredential: true,
			wantUID:        usageUnprivilegedUID,
			wantGID:        usageUnprivilegedGID,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			attr := usageSysProcAttr(tc.euid)
			require.NotNil(t, attr, "expected non-nil SysProcAttr")
			assert.Equal(t, tc.wantSetpgid, attr.Setpgid, "Setpgid")
			if tc.wantCredential {
				require.NotNil(t, attr.Credential, "expected non-nil Credential")
				assert.Equal(t, tc.wantUID, attr.Credential.Uid, "Credential UID")
				assert.Equal(t, tc.wantGID, attr.Credential.Gid, "Credential GID")
			} else {
				assert.Nil(t, attr.Credential, "expected nil Credential")
			}
		})
	}
}

func TestConfigureUsageCmd(t *testing.T) {
	t.Parallel()
	cmd := &exec.Cmd{}
	configureUsageCmd(cmd)
	require.NotNil(t, cmd.SysProcAttr, "configureUsageCmd() resulted in nil SysProcAttr")
	assert.True(t, cmd.SysProcAttr.Setpgid, "configureUsageCmd() Setpgid")
}
