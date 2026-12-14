package vm

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"

	"github.com/samber/oops"
)

var arm64UEFIFirmwarePaths = []string{
	"/usr/share/AAVMF/AAVMF_CODE.fd",
	"/usr/share/qemu-efi-aarch64/QEMU_EFI.fd",
	"/usr/share/edk2/aarch64/QEMU_EFI.fd",
}

// LinuxPreflightOptions configures hermetic host dependency checks for Linux QEMU/KVM hosts.
type LinuxPreflightOptions struct {
	Arch     string
	Stat     func(string) (os.FileInfo, error)
	OpenRW   func(string) error
	LookPath func(string) (string, error)
}

func defaultOpenRW(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	return f.Close()
}

// CheckLinuxKVMPrereqs verifies that a Linux host has KVM access, QEMU binaries, SSH,
// and (on arm64) UEFI firmware required to run the Aerial Lima QEMU VM.
func CheckLinuxKVMPrereqs(opts LinuxPreflightOptions) error {
	arch := strings.ToLower(strings.TrimSpace(opts.Arch))
	if arch == "" {
		arch = runtime.GOARCH
	}
	statFn := opts.Stat
	if statFn == nil {
		statFn = os.Stat
	}
	openRWFn := opts.OpenRW
	if openRWFn == nil {
		openRWFn = defaultOpenRW
	}
	lookPathFn := opts.LookPath
	if lookPathFn == nil {
		lookPathFn = exec.LookPath
	}

	var (
		qemuBin  string
		qemuHint string
		isARM64  bool
	)
	switch arch {
	case "amd64", "x86_64":
		qemuBin = "qemu-system-x86_64"
		qemuHint = "sudo apt install qemu-system-x86 (Debian/Ubuntu) or sudo dnf install qemu-system-x86-core (Fedora/RHEL)"
	case "arm64", "aarch64":
		qemuBin = "qemu-system-aarch64"
		qemuHint = "sudo apt install qemu-system-arm (Debian/Ubuntu) or sudo dnf install qemu-system-aarch64-core (Fedora/RHEL)"
		isARM64 = true
	default:
		return oops.In(errDomain).With("arch", opts.Arch).Errorf("unsupported Linux architecture %q (expected amd64 or arm64)", opts.Arch)
	}

	if _, err := statFn("/dev/kvm"); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return oops.In(errDomain).
				With("device", "/dev/kvm").
				Wrapf(err, "/dev/kvm not found: KVM hardware virtualization (or nested virtualization) is not enabled on this host; on non-KVM VPSes, use the native Linux installer instead")
		}
		return oops.In(errDomain).With("device", "/dev/kvm").Wrapf(err, "check /dev/kvm")
	}

	if err := openRWFn("/dev/kvm"); err != nil {
		if errors.Is(err, os.ErrPermission) {
			return oops.In(errDomain).
				With("device", "/dev/kvm").
				Wrapf(err, "permission denied opening /dev/kvm: run 'sudo usermod -aG kvm $USER' and log out and back in")
		}
		return oops.In(errDomain).With("device", "/dev/kvm").Wrapf(err, "open /dev/kvm for read/write")
	}

	requiredBins := []struct {
		bin  string
		hint string
	}{
		{bin: qemuBin, hint: qemuHint},
		{bin: "qemu-img", hint: "sudo apt install qemu-utils (Debian/Ubuntu) or sudo dnf install qemu-img (Fedora/RHEL)"},
		{bin: "ssh", hint: "sudo apt install openssh-client (Debian/Ubuntu) or sudo dnf install openssh-clients (Fedora/RHEL)"},
	}
	for _, req := range requiredBins {
		if _, err := lookPathFn(req.bin); err != nil {
			return oops.In(errDomain).
				With("binary", req.bin).
				Wrapf(err, "required binary %q not found in PATH; install it with: %s", req.bin, req.hint)
		}
	}

	if isARM64 {
		foundFirmware := false
		for _, fwPath := range arm64UEFIFirmwarePaths {
			if info, err := statFn(fwPath); err == nil && (info == nil || !info.IsDir()) {
				foundFirmware = true
				break
			}
		}
		if !foundFirmware {
			return oops.In(errDomain).
				With("firmware_paths", arm64UEFIFirmwarePaths).
				New("ARM64 UEFI firmware not found (checked AAVMF/QEMU_EFI); install it with: sudo apt install qemu-efi-aarch64 (Debian/Ubuntu) or sudo dnf install edk2-aarch64 (Fedora/RHEL)")
		}
	}

	return nil
}
