package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"github.com/samber/oops"

	"github.com/azylman/aerial/apps/desktop/internal/vm"
)

const errDomain = "desktop.cli"

var (
	releaseVersion   = "dev"
	vmReleaseVersion = "latest"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := runMain(ctx, os.Args[1:], os.Getenv, os.Executable, os.UserHomeDir, os.Stdin, os.Stdout, os.Stderr); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "Error:", vm.RedactWizardURL(err.Error()))
		os.Exit(1)
	}
}

func resolveExecutablePath(execPath string) string {
	trimmed := strings.TrimSpace(execPath)
	if trimmed == "" {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(trimmed); err == nil && strings.TrimSpace(resolved) != "" {
		return resolved
	}
	return trimmed
}

func resolveXDGPaths(homeDir string, getenv func(string) string) (dataDir, configDir, imageDir, limaHome string) {
	var xdgDataHome, xdgConfigHome string
	if getenv != nil {
		xdgDataHome = strings.TrimSpace(getenv("XDG_DATA_HOME"))
		xdgConfigHome = strings.TrimSpace(getenv("XDG_CONFIG_HOME"))
	}
	if xdgDataHome != "" {
		dataDir = filepath.Join(xdgDataHome, "aerial")
	} else {
		dataDir = filepath.Join(homeDir, ".local", "share", "aerial")
	}
	if xdgConfigHome != "" {
		configDir = filepath.Join(xdgConfigHome, "aerial")
	} else {
		configDir = filepath.Join(homeDir, ".config", "aerial")
	}
	imageDir = filepath.Join(dataDir, "images")
	limaHome = vm.DefaultLimaHomeForOS("linux", homeDir, xdgDataHome)
	return dataDir, configDir, imageDir, limaHome
}

func currentUsername(getenv func(string) string) string {
	if u, err := user.Current(); err == nil && strings.TrimSpace(u.Username) != "" {
		return u.Username
	}
	if getenv != nil {
		if envUser := strings.TrimSpace(getenv("USER")); envUser != "" {
			return envUser
		}
	}
	return "user"
}

func currentHostname() string {
	if h, err := os.Hostname(); err == nil && strings.TrimSpace(h) != "" {
		return h
	}
	return "localhost"
}

func runMain(
	ctx context.Context,
	args []string,
	getenv func(string) string,
	executable func() (string, error),
	userHomeDir func() (string, error),
	stdin io.Reader,
	stdout io.Writer,
	stderr io.Writer,
) error {
	homeDir, err := userHomeDir()
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "resolve user home directory")
	}
	execPath, err := executable()
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "resolve executable path")
	}
	resolvedExec := resolveExecutablePath(execPath)
	dataDir, configDir, imageDir, limaHome := resolveXDGPaths(homeDir, getenv)

	cli := NewCLI(CLIConfig{
		ReleaseVersion:   releaseVersion,
		VMReleaseVersion: vmReleaseVersion,
		ExecPath:         resolvedExec,
		DataDir:          dataDir,
		ConfigDir:        configDir,
		ImageDir:         imageDir,
		LimaHome:         limaHome,
		Arch:             runtime.GOARCH,
		Username:         currentUsername(getenv),
		Hostname:         currentHostname(),
		HomeDir:          homeDir,
		Getenv:           getenv,
		Stdin:            stdin,
		Stdout:           stdout,
		Stderr:           stderr,
	})
	return cli.Run(ctx, args)
}
