package vm

import (
	"bytes"
	"context"
	"os/exec"
	"runtime"

	"github.com/samber/oops"
)

const (
	errDomain = "desktop.vm"

	DefaultInstanceName     = "aerial"
	DefaultCPUs             = 4
	DefaultMemoryGiB        = 10
	DefaultDiskGiB          = 30
	CompactCPUs             = 2
	CompactMemoryGiB        = 8
	DefaultWizardPort       = 30090
	DefaultGatewayGuestPort = 80
	DefaultGatewayHostPort  = 30080
)

// VMState represents the lifecycle state of the local Aerial VM.
type VMState string

const (
	VMStateNotInstalled VMState = "not_installed"
	VMStateStopped      VMState = "stopped"
	VMStateStarting     VMState = "starting"
	VMStateRunning      VMState = "running"
	VMStateError        VMState = "error"
)

// VMStatus describes the current state and metadata of the local VM.
type VMStatus struct {
	State     VMState `json:"state"`
	Message   string  `json:"message,omitempty"`
	WizardURL string  `json:"wizard_url,omitempty"`
	CPUs      int     `json:"cpus,omitempty"`
	MemoryGiB int     `json:"memory_gib,omitempty"`
	DiskGiB   int     `json:"disk_gib,omitempty"`
	Arch      string  `json:"arch,omitempty"`
}

// VMConfig holds resource and image configuration for the local VM.
type VMConfig struct {
	Name        string `json:"name"`
	CPUs        int    `json:"cpus"`
	MemoryGiB   int    `json:"memory_gib"`
	DiskGiB     int    `json:"disk_gib"`
	ImagePath   string `json:"image_path"`
	Arch        string `json:"arch"`
	WizardPort  int    `json:"wizard_port"`
	GatewayPort int    `json:"gateway_port"`
}

// DefaultVMConfig returns the standard VM resource profile (4 CPUs, 10 GiB RAM, 30 GiB sparse disk).
func DefaultVMConfig() VMConfig {
	return VMConfig{
		Name:        DefaultInstanceName,
		CPUs:        DefaultCPUs,
		MemoryGiB:   DefaultMemoryGiB,
		DiskGiB:     DefaultDiskGiB,
		Arch:        runtime.GOARCH,
		WizardPort:  DefaultWizardPort,
		GatewayPort: DefaultGatewayHostPort,
	}
}

// CompactVMConfig returns the compact VM resource profile (2 CPUs, 8 GiB RAM, 30 GiB sparse disk).
func CompactVMConfig() VMConfig {
	return VMConfig{
		Name:        DefaultInstanceName,
		CPUs:        CompactCPUs,
		MemoryGiB:   CompactMemoryGiB,
		DiskGiB:     DefaultDiskGiB,
		Arch:        runtime.GOARCH,
		WizardPort:  DefaultWizardPort,
		GatewayPort: DefaultGatewayHostPort,
	}
}

// WithDefaults returns a copy of VMConfig with zero-value fields populated from DefaultVMConfig.
func (c VMConfig) WithDefaults() VMConfig {
	def := DefaultVMConfig()
	if c.Name == "" {
		c.Name = def.Name
	}
	if c.CPUs <= 0 {
		c.CPUs = def.CPUs
	}
	if c.MemoryGiB <= 0 {
		c.MemoryGiB = def.MemoryGiB
	}
	if c.DiskGiB <= 0 {
		c.DiskGiB = def.DiskGiB
	}
	if c.Arch == "" {
		c.Arch = def.Arch
	}
	if c.WizardPort <= 0 {
		c.WizardPort = def.WizardPort
	}
	if c.GatewayPort <= 0 {
		c.GatewayPort = def.GatewayPort
	}
	return c
}

// VMDriver defines the OS-agnostic boundary for managing the local Aerial VM.
type VMDriver interface {
	Status(ctx context.Context) (VMStatus, error)
	EnsureImage(ctx context.Context, cfg VMConfig) (string, error)
	Start(ctx context.Context, cfg VMConfig) error
	Stop(ctx context.Context) error
	Restart(ctx context.Context, cfg VMConfig) error
	Reset(ctx context.Context) error
	ReadWizardURL(ctx context.Context) (string, error)
	TailLogs(ctx context.Context, lines int) ([]string, error)
}

// ExecRunner abstracts command execution so VMDriver implementations can be tested hermetically.
type ExecRunner interface {
	Run(ctx context.Context, name string, args []string, env []string) (stdout []byte, stderr []byte, err error)
}

// OSExecRunner executes commands via os/exec.
type OSExecRunner struct{}

// Run executes the named binary with args and optional extra environment variables.
func (OSExecRunner) Run(ctx context.Context, name string, args []string, env []string) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	if len(env) > 0 {
		cmd.Env = append(cmd.Environ(), env...)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return stdout.Bytes(), stderr.Bytes(), oops.In(errDomain).With("binary", name).Wrapf(err, "exec %s failed", name)
	}
	return stdout.Bytes(), stderr.Bytes(), nil
}
