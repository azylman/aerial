package vm

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCheckLinuxKVMPrereqs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		arch           string
		existingFiles  map[string]bool
		kvmStatErr     error
		kvmOpenErr     error
		availableBins  map[string]bool
		wantErrContain string
	}{
		{
			name:          "amd64 all prerequisites satisfied",
			arch:          "amd64",
			existingFiles: map[string]bool{"/dev/kvm": true},
			availableBins: map[string]bool{
				"qemu-system-x86_64": true,
				"qemu-img":           true,
				"ssh":                true,
			},
		},
		{
			name: "arm64 all prerequisites satisfied with AAVMF",
			arch: "arm64",
			existingFiles: map[string]bool{
				"/dev/kvm":                       true,
				"/usr/share/AAVMF/AAVMF_CODE.fd": true,
			},
			availableBins: map[string]bool{
				"qemu-system-aarch64": true,
				"qemu-img":            true,
				"ssh":                 true,
			},
		},
		{
			name: "aarch64 all prerequisites satisfied with edk2",
			arch: "aarch64",
			existingFiles: map[string]bool{
				"/dev/kvm":                            true,
				"/usr/share/edk2/aarch64/QEMU_EFI.fd": true,
			},
			availableBins: map[string]bool{
				"qemu-system-aarch64": true,
				"qemu-img":            true,
				"ssh":                 true,
			},
		},
		{
			name:           "unsupported architecture",
			arch:           "riscv64",
			wantErrContain: "unsupported Linux architecture",
		},
		{
			name:           "missing /dev/kvm",
			arch:           "amd64",
			kvmStatErr:     os.ErrNotExist,
			wantErrContain: "/dev/kvm not found",
		},
		{
			name:           "stat /dev/kvm unexpected error",
			arch:           "amd64",
			kvmStatErr:     errors.New("i/o error"),
			wantErrContain: "check /dev/kvm",
		},
		{
			name:           "permission denied on /dev/kvm",
			arch:           "amd64",
			existingFiles:  map[string]bool{"/dev/kvm": true},
			kvmOpenErr:     os.ErrPermission,
			wantErrContain: "usermod -aG kvm",
		},
		{
			name:           "open /dev/kvm unexpected error",
			arch:           "amd64",
			existingFiles:  map[string]bool{"/dev/kvm": true},
			kvmOpenErr:     errors.New("device busy"),
			wantErrContain: "open /dev/kvm",
		},
		{
			name:          "missing qemu-system-x86_64",
			arch:          "amd64",
			existingFiles: map[string]bool{"/dev/kvm": true},
			availableBins: map[string]bool{
				"qemu-img": true,
				"ssh":      true,
			},
			wantErrContain: "qemu-system-x86_64",
		},
		{
			name:          "missing qemu-img",
			arch:          "amd64",
			existingFiles: map[string]bool{"/dev/kvm": true},
			availableBins: map[string]bool{
				"qemu-system-x86_64": true,
				"ssh":                true,
			},
			wantErrContain: "qemu-img",
		},
		{
			name:          "missing ssh",
			arch:          "amd64",
			existingFiles: map[string]bool{"/dev/kvm": true},
			availableBins: map[string]bool{
				"qemu-system-x86_64": true,
				"qemu-img":           true,
			},
			wantErrContain: "ssh",
		},
		{
			name:          "arm64 missing UEFI firmware",
			arch:          "arm64",
			existingFiles: map[string]bool{"/dev/kvm": true},
			availableBins: map[string]bool{
				"qemu-system-aarch64": true,
				"qemu-img":            true,
				"ssh":                 true,
			},
			wantErrContain: "ARM64 UEFI firmware not found",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			dummyFile := filepath.Join(t.TempDir(), "file")
			require.NoError(t, os.WriteFile(dummyFile, []byte("ok"), 0o600))
			realFileInfo, err := os.Stat(dummyFile)
			require.NoError(t, err)

			opts := LinuxPreflightOptions{
				Arch: tc.arch,
				Stat: func(path string) (os.FileInfo, error) {
					if path == "/dev/kvm" && tc.kvmStatErr != nil {
						return nil, tc.kvmStatErr
					}
					if tc.existingFiles[path] {
						return realFileInfo, nil
					}
					return nil, os.ErrNotExist
				},
				OpenRW: func(path string) error {
					assert.Equal(t, "/dev/kvm", path)
					return tc.kvmOpenErr
				},
				LookPath: func(bin string) (string, error) {
					if tc.availableBins[bin] {
						return "/usr/bin/" + bin, nil
					}
					return "", errors.New("not found")
				},
			}

			err = CheckLinuxKVMPrereqs(opts)
			if tc.wantErrContain != "" {
				require.ErrorContains(t, err, tc.wantErrContain)
				return
			}
			require.NoError(t, err)
		})
	}
}
