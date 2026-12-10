package main

import (
	"errors"
	"os"
	"strings"

	"github.com/samber/oops"
)

const (
	windowsRunKeyPath   = `Software\Microsoft\Windows\CurrentVersion\Run`
	windowsRunValueName = "Aerial"
)

// RegistryStore abstracts Windows HKCU Run registry operations for hermetic testing.
type RegistryStore interface {
	SetStringValue(name, value string) error
	DeleteValue(name string) error
}

// WindowsStartupManager manages the HKCU\Software\Microsoft\Windows\CurrentVersion\Run
// login item for Aerial Desktop on Windows.
type WindowsStartupManager struct {
	store     RegistryStore
	valueName string
	execPath  string
	exeFn     func() (string, error)
}

// NewWindowsStartupManager creates a WindowsStartupManager backed by the given RegistryStore.
func NewWindowsStartupManager(store RegistryStore, execPath string) *WindowsStartupManager {
	return &WindowsStartupManager{
		store:     store,
		valueName: windowsRunValueName,
		execPath:  strings.TrimSpace(execPath),
		exeFn:     os.Executable,
	}
}

// SetEnabled registers or removes the Aerial login-item value in HKCU Run.
func (m *WindowsStartupManager) SetEnabled(enabled bool) error {
	if m.store == nil {
		return oops.In(errDomain).New("windows registry store is required")
	}
	if !enabled {
		if err := m.store.DeleteValue(m.valueName); err != nil && !errors.Is(err, os.ErrNotExist) {
			return oops.In(errDomain).With("value_name", m.valueName).Wrapf(err, "delete windows startup registry value")
		}
		return nil
	}

	execPath := m.execPath
	if execPath == "" {
		exeFn := m.exeFn
		if exeFn == nil {
			exeFn = os.Executable
		}
		resolved, err := exeFn()
		if err != nil {
			return oops.In(errDomain).Wrapf(err, "resolve executable path for windows startup")
		}
		execPath = strings.TrimSpace(resolved)
	}
	if execPath == "" {
		return oops.In(errDomain).New("executable path for windows startup is empty")
	}

	value := execPath
	if !strings.HasPrefix(value, `"`) && !strings.HasSuffix(value, `"`) {
		value = `"` + value + `"`
	}
	if err := m.store.SetStringValue(m.valueName, value); err != nil {
		return oops.In(errDomain).With("value_name", m.valueName).Wrapf(err, "set windows startup registry value")
	}
	return nil
}
